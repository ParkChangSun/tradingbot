package main

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/park/tradingbot/internal/analysis"
)

func TestNewDailyCycleValidatesDependencies(t *testing.T) {
	broker := &fakeBroker{}
	policy := &fakePolicy{}

	tests := []struct {
		name   string
		broker analysis.Broker
		policy analysis.DecisionPolicy
		want   string
	}{
		{name: "missing broker", policy: policy, want: "broker is required"},
		{name: "missing policy", broker: broker, want: "decision policy is required"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := analysis.NewDailyCycle(tt.broker, tt.policy, &fakeMarketData{}, "AAPL")
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("NewDailyCycle error = %v, want containing %q", err, tt.want)
			}
		})
	}
}

func TestDailyCycleAnalyzesWhenMarketIsClosed(t *testing.T) {
	now := time.Date(2026, time.September, 6, 12, 0, 0, 0, time.UTC)
	broker := &fakeBroker{clock: analysis.MarketClock{Timestamp: now, IsOpen: false}}
	policy := &fakePolicy{decision: analysis.Decision{Action: analysis.DecisionHold}}
	cycle := mustDailyCycle(t, broker, policy)

	result, err := cycle.Run(context.Background())
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if result.Outcome != analysis.OutcomeNoAction {
		t.Errorf("Outcome = %q, want %q", result.Outcome, analysis.OutcomeNoAction)
	}
	if !result.DryRun {
		t.Error("DryRun = false, want true")
	}
	if !reflect.DeepEqual(broker.calls, []string{"clock", "account", "positions", "open_orders"}) {
		t.Errorf("broker calls = %v, want full snapshot retrieval", broker.calls)
	}
	if policy.calls != 1 || len(policy.snapshot.History.Bars) != 20 || policy.snapshot.Clock.IsOpen {
		t.Errorf("closed-market analysis missing: calls=%d snapshot=%#v", policy.calls, policy.snapshot)
	}
}

func TestDailyCycleBuildsSnapshotAndHolds(t *testing.T) {
	broker := &fakeBroker{
		clock:     analysis.MarketClock{IsOpen: true},
		account:   analysis.AccountSnapshot{ID: "account-1", BuyingPower: "10000"},
		positions: []analysis.Position{{Symbol: "AAPL", Quantity: "2"}},
	}
	policy := &fakePolicy{decision: analysis.Decision{Action: analysis.DecisionHold, Rationale: "wait"}}
	cycle := mustDailyCycle(t, broker, policy)

	result, err := cycle.Run(context.Background())
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if result.Outcome != analysis.OutcomeNoAction {
		t.Errorf("Outcome = %q, want %q", result.Outcome, analysis.OutcomeNoAction)
	}
	if !reflect.DeepEqual(broker.calls, []string{"clock", "account", "positions", "open_orders"}) {
		t.Errorf("broker calls = %v", broker.calls)
	}
	if policy.calls != 1 {
		t.Fatalf("policy calls = %d, want 1", policy.calls)
	}
	if !reflect.DeepEqual(policy.snapshot, result.Snapshot) {
		t.Errorf("policy snapshot = %#v, want %#v", policy.snapshot, result.Snapshot)
	}
}

func TestDailyCycleStopsWhenAccountIsTradingBlocked(t *testing.T) {
	broker := &fakeBroker{
		clock:   analysis.MarketClock{IsOpen: true},
		account: analysis.AccountSnapshot{TradingBlocked: true},
	}
	policy := &fakePolicy{}
	cycle := mustDailyCycle(t, broker, policy)

	result, err := cycle.Run(context.Background())
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if result.Outcome != analysis.OutcomeTradingBlocked {
		t.Errorf("Outcome = %q, want %q", result.Outcome, analysis.OutcomeTradingBlocked)
	}
	if policy.calls != 0 {
		t.Errorf("policy calls = %d, want 0", policy.calls)
	}
}

func TestDailyCycleAnalyzesWithOpenOrders(t *testing.T) {
	broker := &fakeBroker{
		clock:      analysis.MarketClock{IsOpen: true},
		openOrders: []analysis.OpenOrder{{ID: "order-1", Symbol: "AAPL"}},
	}
	policy := &fakePolicy{decision: analysis.Decision{Action: analysis.DecisionBuy, Symbol: "AAPL"}}
	cycle := mustDailyCycle(t, broker, policy)

	result, err := cycle.Run(context.Background())
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if result.Outcome != analysis.OutcomeDecisionReady {
		t.Errorf("Outcome = %q, want %q", result.Outcome, analysis.OutcomeDecisionReady)
	}
	if policy.calls != 1 || len(policy.snapshot.OpenOrders) != 1 {
		t.Errorf("policy calls = %d, want 1 with open orders", policy.calls)
	}
}

func TestDailyCycleReportsTradeIntentWithoutSubmitting(t *testing.T) {
	broker := &fakeBroker{clock: analysis.MarketClock{IsOpen: true}}
	policy := &fakePolicy{decision: analysis.Decision{
		Action:    analysis.DecisionBuy,
		Symbol:    "AAPL",
		Rationale: "test signal",
	}}
	cycle := mustDailyCycle(t, broker, policy)

	result, err := cycle.Run(context.Background())
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if result.Outcome != analysis.OutcomeDecisionReady {
		t.Errorf("Outcome = %q, want %q", result.Outcome, analysis.OutcomeDecisionReady)
	}
	if !result.DryRun {
		t.Error("DryRun = false, want true")
	}
	if !reflect.DeepEqual(result.Decision, policy.decision) {
		t.Errorf("Decision = %#v, want %#v", result.Decision, policy.decision)
	}
}

func TestDailyCyclePropagatesBrokerErrorsWithContext(t *testing.T) {
	tests := []struct {
		name     string
		failCall string
		want     string
	}{
		{name: "clock", failCall: "clock", want: "get market clock"},
		{name: "account", failCall: "account", want: "get account snapshot"},
		{name: "positions", failCall: "positions", want: "get positions snapshot"},
		{name: "open orders", failCall: "open_orders", want: "get open orders snapshot"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			broker := &fakeBroker{
				clock:    analysis.MarketClock{IsOpen: true},
				failCall: tt.failCall,
				failure:  errors.New("broker unavailable"),
			}
			cycle := mustDailyCycle(t, broker, &fakePolicy{})

			_, err := cycle.Run(context.Background())
			if err == nil {
				t.Fatal("Run returned nil error")
			}
			if !strings.Contains(err.Error(), tt.want) || !strings.Contains(err.Error(), "broker unavailable") {
				t.Errorf("error = %q, want operation and cause", err)
			}
		})
	}
}

func TestDailyCycleReportsPolicyAndValidationErrors(t *testing.T) {
	tests := []struct {
		name   string
		policy *fakePolicy
		want   string
	}{
		{
			name:   "policy failure",
			policy: &fakePolicy{failure: errors.New("model unavailable")},
			want:   "make trading decision: model unavailable",
		},
		{
			name:   "missing symbol",
			policy: &fakePolicy{decision: analysis.Decision{Action: analysis.DecisionSell}},
			want:   "invalid trading decision: symbol is required for sell",
		},
		{
			name:   "unknown action",
			policy: &fakePolicy{decision: analysis.Decision{Action: "wait"}},
			want:   `invalid trading decision: unsupported action "wait"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cycle := mustDailyCycle(t, &fakeBroker{clock: analysis.MarketClock{IsOpen: true}}, tt.policy)
			_, err := cycle.Run(context.Background())
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Run error = %v, want containing %q", err, tt.want)
			}
		})
	}
}

func TestHoldPolicyAlwaysHolds(t *testing.T) {
	decision, err := (analysis.HoldPolicy{}).Decide(context.Background(), analysis.DailySnapshot{})
	if err != nil {
		t.Fatalf("Decide returned error: %v", err)
	}
	if decision.Action != analysis.DecisionHold {
		t.Errorf("Action = %q, want %q", decision.Action, analysis.DecisionHold)
	}
}

type fakeBroker struct {
	clock      analysis.MarketClock
	account    analysis.AccountSnapshot
	positions  []analysis.Position
	openOrders []analysis.OpenOrder
	failCall   string
	failure    error
	calls      []string
}

func (b *fakeBroker) Clock(context.Context) (analysis.MarketClock, error) {
	b.calls = append(b.calls, "clock")
	if b.failCall == "clock" {
		return analysis.MarketClock{}, b.failure
	}
	clock := b.clock
	if clock.Timestamp.IsZero() {
		clock.Timestamp = testClockTime
	}
	return clock, nil
}

func (b *fakeBroker) Account(context.Context) (analysis.AccountSnapshot, error) {
	b.calls = append(b.calls, "account")
	if b.failCall == "account" {
		return analysis.AccountSnapshot{}, b.failure
	}
	return b.account, nil
}

func (b *fakeBroker) Positions(context.Context) ([]analysis.Position, error) {
	b.calls = append(b.calls, "positions")
	if b.failCall == "positions" {
		return nil, b.failure
	}
	return b.positions, nil
}

func (b *fakeBroker) OpenOrders(context.Context) ([]analysis.OpenOrder, error) {
	b.calls = append(b.calls, "open_orders")
	if b.failCall == "open_orders" {
		return nil, b.failure
	}
	return b.openOrders, nil
}

type fakePolicy struct {
	decision analysis.Decision
	failure  error
	calls    int
	snapshot analysis.DailySnapshot
}

func (p *fakePolicy) Decide(_ context.Context, snapshot analysis.DailySnapshot) (analysis.Decision, error) {
	p.calls++
	p.snapshot = snapshot
	return p.decision, p.failure
}

func mustDailyCycle(t *testing.T, broker analysis.Broker, policy analysis.DecisionPolicy) *analysis.DailyCycle {
	t.Helper()
	cycle, err := analysis.NewDailyCycle(broker, policy, &fakeMarketData{}, "AAPL")
	if err != nil {
		t.Fatalf("NewDailyCycle returned error: %v", err)
	}
	return cycle
}
