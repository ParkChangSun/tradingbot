package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/park/tradingbot/internal/alpaca"
	"github.com/park/tradingbot/internal/analysis"
	"github.com/park/tradingbot/internal/recommendation"
)

func main() {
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
			&http.Client{Timeout: 60 * time.Second}, recommendation.FileRecommendationJournal{Directory: config.RecommendationDirectory})
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := runContinuously(ctx, 24*time.Hour, func(ctx context.Context) error {
		return run(ctx, os.Stdout, broker, policy, marketData, config.TradingSymbol, config.PlannerLimits)
	}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
