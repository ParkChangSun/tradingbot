package analysis

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

type CycleOutcome string

const (
	OutcomeTradingBlocked CycleOutcome = "trading_blocked"
	OutcomeNoAction       CycleOutcome = "no_action"
	OutcomeDecisionReady  CycleOutcome = "decision_ready"
)

type CycleResult struct {
	Outcome  CycleOutcome
	Snapshot DailySnapshot
	Decision Decision
	DryRun   bool
}

type DailyCycle struct {
	broker     Broker
	policy     DecisionPolicy
	marketData MarketData
	symbol     string
}

func NewDailyCycle(broker Broker, policy DecisionPolicy, marketData MarketData, symbol string) (*DailyCycle, error) {
	if broker == nil {
		return nil, fmt.Errorf("broker is required")
	}
	if policy == nil {
		return nil, fmt.Errorf("decision policy is required")
	}

	if marketData == nil {
		return nil, fmt.Errorf("market data is required")
	}
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	if symbol == "" {
		return nil, fmt.Errorf("symbol is required")
	}
	return &DailyCycle{broker: broker, policy: policy, marketData: marketData, symbol: symbol}, nil
}

// Symbol returns the normalized symbol used by the cycle.
func (c *DailyCycle) Symbol() string { return c.symbol }

func (c *DailyCycle) Run(ctx context.Context) (CycleResult, error) {
	slog.InfoContext(ctx, "analysis stage", "stage", "account_snapshot", "symbol", c.symbol)
	clock, err := c.broker.Clock(ctx)
	if err != nil {
		return CycleResult{}, fmt.Errorf("get market clock: %w", err)
	}

	result := CycleResult{
		Snapshot: DailySnapshot{
			Clock: clock,
		},
		DryRun: true,
	}

	account, err := c.broker.Account(ctx)
	if err != nil {
		return CycleResult{}, fmt.Errorf("get account snapshot: %w", err)
	}
	result.Snapshot.Account = account

	positions, err := c.broker.Positions(ctx)
	if err != nil {
		return CycleResult{}, fmt.Errorf("get positions snapshot: %w", err)
	}
	result.Snapshot.Positions = positions

	openOrders, err := c.broker.OpenOrders(ctx)
	if err != nil {
		return CycleResult{}, fmt.Errorf("get open orders snapshot: %w", err)
	}
	result.Snapshot.OpenOrders = openOrders

	if account.TradingBlocked {
		result.Outcome = OutcomeTradingBlocked
		return result, nil
	}

	// Open orders remain visible to read-only policies. Execution is disabled;
	// a future execution gate must independently handle pending exposure.

	slog.InfoContext(ctx, "analysis stage", "stage", "market_history", "symbol", c.symbol)
	req, err := newHistoryRequest(c.symbol, clock.Timestamp)
	if err != nil {
		return CycleResult{}, err
	}
	bars, err := c.marketData.DailyBars(ctx, req)
	if err != nil {
		return CycleResult{}, fmt.Errorf("get daily history: %w", err)
	}
	bars, err = validateDailyBars(req, bars)
	if err != nil {
		return CycleResult{}, fmt.Errorf("validate daily history: %w", err)
	}
	result.Snapshot.History = DailyHistory{Symbol: c.symbol, Feed: DailyHistoryFeed, Adjustment: DailyHistoryAdjustment, Bars: bars}

	slog.InfoContext(ctx, "market history ready", "symbol", c.symbol, "bars", len(bars))
	slog.InfoContext(ctx, "analysis stage", "stage", "news", "symbol", c.symbol)
	newsReq := NewsRequest{Symbol: c.symbol, Start: clock.Timestamp.Truncate(time.Second).Add(-24 * time.Hour), End: clock.Timestamp.Truncate(time.Second)}
	news, err := c.marketData.News(ctx, newsReq)
	if err != nil {
		return CycleResult{}, fmt.Errorf("get news: %w", err)
	}
	result.Snapshot.News, err = validateNews(newsReq, news)
	if err != nil {
		return CycleResult{}, fmt.Errorf("validate news: %w", err)
	}
	slog.InfoContext(ctx, "news ready", "symbol", c.symbol, "articles", len(result.Snapshot.News.Articles), "limited", result.Snapshot.News.Limited)
	slog.InfoContext(ctx, "analysis stage", "stage", "decision", "symbol", c.symbol)
	decision, err := c.policy.Decide(ctx, result.Snapshot)
	if err != nil {
		return CycleResult{}, fmt.Errorf("make trading decision: %w", err)
	}
	if err := ValidateDecision(decision); err != nil {
		return CycleResult{}, fmt.Errorf("invalid trading decision: %w", err)
	}
	result.Decision = decision

	if decision.Action == DecisionHold {
		result.Outcome = OutcomeNoAction
		return result, nil
	}

	// A buy or sell decision is observable but never submitted. Broker has no
	// write method, so this safety boundary cannot be bypassed accidentally.
	result.Outcome = OutcomeDecisionReady
	return result, nil
}

// ValidateDecision checks the action and the symbol required for directional intent.
func ValidateDecision(decision Decision) error {
	switch decision.Action {
	case DecisionHold:
		return nil
	case DecisionBuy, DecisionSell:
		if strings.TrimSpace(decision.Symbol) == "" {
			return fmt.Errorf("symbol is required for %s", decision.Action)
		}
		return nil
	default:
		return fmt.Errorf("unsupported action %q", decision.Action)
	}
}
