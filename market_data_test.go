package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/park/tradingbot/internal/analysis"
)

var testClockTime = time.Date(2026, 10, 30, 15, 0, 0, 0, time.UTC)

type fakeMarketData struct {
	news         []analysis.NewsArticle
	newsFailure  error
	newsCalls    int
	calls        int
	request      analysis.HistoryRequest
	failure      error
	bars         []analysis.DailyBar
	quoteCalls   int
	quote        analysis.LatestQuote
	quoteFailure error
}

func (f *fakeMarketData) LatestQuote(_ context.Context, symbol string) (analysis.LatestQuote, error) {
	f.quoteCalls++
	if f.quoteFailure != nil {
		return analysis.LatestQuote{}, f.quoteFailure
	}
	if f.quote.Symbol != "" {
		return f.quote, nil
	}
	return analysis.LatestQuote{Symbol: symbol, Feed: "iex", Timestamp: testClockTime.Add(-time.Second), BidPrice: "99", AskPrice: "100"}, nil
}

func (f *fakeMarketData) DailyBars(_ context.Context, req analysis.HistoryRequest) ([]analysis.DailyBar, error) {
	f.calls++
	f.request = req
	if f.failure != nil {
		return nil, f.failure
	}
	if f.bars != nil {
		return f.bars, nil
	}
	return historyFixture(req), nil
}
func historyFixture(req analysis.HistoryRequest) []analysis.DailyBar {
	bars := make([]analysis.DailyBar, req.Count)
	for i := range bars {
		bars[i] = analysis.DailyBar{Timestamp: req.Cutoff.AddDate(0, 0, -i-1), Open: 100, High: 110, Low: 90, Close: 105, Volume: 0}
	}
	return bars
}
func TestCycleMarketDataGuardsAndFailures(t *testing.T) {
	for _, tt := range []struct {
		name                   string
		blocked, badData, fail bool
		wantCalls              int
	}{
		{name: "blocked", blocked: true},
		{name: "API error", fail: true, wantCalls: 1}, {name: "validation error", badData: true, wantCalls: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			broker := &fakeBroker{account: analysis.AccountSnapshot{TradingBlocked: tt.blocked}}
			data := &fakeMarketData{}
			sentinel := errors.New("data unavailable")
			if tt.fail {
				data.failure = sentinel
			}
			if tt.badData {
				data.bars = []analysis.DailyBar{}
			}
			policy := &fakePolicy{decision: analysis.Decision{Action: analysis.DecisionHold}}
			cycle, err := analysis.NewDailyCycle(broker, policy, data, "AAPL")
			if err != nil {
				t.Fatal(err)
			}
			result, err := cycle.Run(context.Background())
			if tt.fail && !errors.Is(err, sentinel) {
				t.Fatalf("error=%v", err)
			}
			if tt.badData && (err == nil || !strings.Contains(err.Error(), "validate daily history")) {
				t.Fatalf("error=%v", err)
			}
			if tt.wantCalls == 0 && (err != nil || len(result.Snapshot.History.Bars) != 0) {
				t.Fatalf("result=%v error=%v", result, err)
			}
			if data.calls != tt.wantCalls || policy.calls != 0 {
				t.Fatalf("data calls=%d policy calls=%d", data.calls, policy.calls)
			}
		})
	}
}
func TestCycleValidatesMarketDataDependencies(t *testing.T) {
	for _, tt := range []struct {
		data   analysis.MarketData
		symbol string
		want   string
	}{
		{nil, "AAPL", "market data"}, {&fakeMarketData{}, " ", "symbol"},
	} {
		_, err := analysis.NewDailyCycle(&fakeBroker{}, analysis.HoldPolicy{}, tt.data, tt.symbol)
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Fatalf("error=%v", err)
		}
	}
}

func TestCycleRequestsHistoryUsingBrokerClock(t *testing.T) {
	now := time.Date(2026, 10, 30, 2, 0, 0, 0, time.UTC)
	data := &fakeMarketData{}
	policy := &fakePolicy{decision: analysis.Decision{Action: analysis.DecisionHold}}
	cycle, err := analysis.NewDailyCycle(&fakeBroker{clock: analysis.MarketClock{Timestamp: now}}, policy, data, " brk.b ")
	if err != nil {
		t.Fatal(err)
	}
	result, err := cycle.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if data.calls != 1 || data.request.Symbol != "BRK.B" || data.request.Cutoff.UTC().Format(time.RFC3339) != "2026-10-29T04:00:00Z" {
		t.Fatalf("calls=%d request=%v", data.calls, data.request)
	}
	history := policy.snapshot.History
	if history.Symbol != "BRK.B" || history.Feed != "iex" || history.Adjustment != "split" || len(history.Bars) != 20 || !history.Bars[0].Timestamp.Before(history.Bars[19].Timestamp) || !result.DryRun {
		t.Fatalf("result=%v", result)
	}
}

func (f *fakeMarketData) News(_ context.Context, req analysis.NewsRequest) ([]analysis.NewsArticle, error) {
	f.newsCalls++
	return f.news, f.newsFailure
}
