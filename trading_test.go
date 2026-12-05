package main

import (
	"context"
	"errors"

	"strings"
	"testing"

	"github.com/park/tradingbot/internal/analysis"
)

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
			cycle, e := analysis.NewCollector(broker, &fakeMarketData{}, "AAPL")
			if e != nil {
				t.Fatal(e)
			}

			_, err := cycle.CollectMarket(context.Background())
			if err == nil {
				t.Fatal("Run returned nil error")
			}
			if !strings.Contains(err.Error(), tt.want) || !strings.Contains(err.Error(), "broker unavailable") {
				t.Errorf("error = %q, want operation and cause", err)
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
