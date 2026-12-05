package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/park/tradingbot/internal/alpaca"
	"github.com/park/tradingbot/internal/analysis"
	"github.com/park/tradingbot/internal/recommendation"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	if err := loadEnvironmentFile(defaultEnvFile); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	config, err := loadConfig()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	broker, err := alpaca.NewBroker(config.APIKey, config.APISecret, &http.Client{
		Timeout: 15 * time.Second,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	marketData, err := alpaca.NewMarketData(config.APIKey, config.APISecret, &http.Client{Timeout: 15 * time.Second})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	var policy analysis.DecisionPolicy = analysis.HoldPolicy{}
	if config.DecisionPolicy == "openai" {
		policy, err = recommendation.NewOpenAIPolicy(config.OpenAIKey, config.OpenAIModel, config.CycleBudgetNanodollars,
			&http.Client{Timeout: 60 * time.Second}, recommendation.MonthlyJournal{FileRecommendationJournal: recommendation.FileRecommendationJournal{Directory: config.RecommendationDirectory}, Limit: config.MonthlyBudget})
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := serveBot(ctx, config, broker, marketData, policy); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func serveBot(ctx context.Context, c Config, broker analysis.Broker, m marketFeed, p analysis.DecisionPolicy) error {
	if err := os.MkdirAll(c.RecommendationDirectory, 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(c.RecommendationDirectory, "writer.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("acquire journal writer lock: %w", err)
	}
	cycle, err := analysis.NewCollector(broker, m, c.TradingSymbol)
	if err != nil {
		return err
	}
	b := botService{config: c, cycle: cycle, broker: broker, market: m, policy: p}
	s, err := readState(filepath.Join(c.RecommendationDirectory, "cycle-state.json"), c.TradingSymbol)
	if err != nil {
		return err
	}
	b.metrics.update(s, c)
	listener, err := net.Listen("tcp", ":9090")
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.Handle("/metrics", &b.metrics)
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() { err := server.Serve(listener); done <- err; cancel() }()
	err = runContinuously(ctx, c.CollectionInterval, b.attempt)
	server.Close()
	serverErr := <-done
	if !errors.Is(serverErr, http.ErrServerClosed) {
		return errors.Join(err, serverErr)
	}
	return err
}
