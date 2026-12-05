package analysis

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
)

type CycleOutcome string

const (
	OutcomeTradingBlocked CycleOutcome = "trading_blocked"
	OutcomeObserved       CycleOutcome = "observed"
	OutcomeDecisionReady  CycleOutcome = "decision_ready"
)

type CycleResult struct {
	Outcome  CycleOutcome
	Snapshot DailySnapshot
	Decision Decision
	DryRun   bool
}

type Collector struct {
	broker     Broker
	marketData MarketData
	symbol     string
}

func NewCollector(broker Broker, marketData MarketData, symbol string) (*Collector, error) {
	if broker == nil {
		return nil, fmt.Errorf("broker is required")
	}

	if marketData == nil {
		return nil, fmt.Errorf("market data is required")
	}
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	if symbol == "" {
		return nil, fmt.Errorf("symbol is required")
	}
	return &Collector{broker: broker, marketData: marketData, symbol: symbol}, nil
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

func (c *Collector) CollectMarket(ctx context.Context) (CycleResult, error) {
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
	return result, nil
}
