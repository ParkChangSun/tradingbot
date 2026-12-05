package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"

	"testing"
	"time"

	"github.com/park/tradingbot/internal/analysis"
)

func planningFixture() (analysis.DailySnapshot, analysis.LatestQuote) {
	return analysis.DailySnapshot{Clock: analysis.MarketClock{Timestamp: testClockTime, IsOpen: true}, Account: analysis.AccountSnapshot{ID: "paper-account", Status: "ACTIVE", Currency: "USD", Equity: "10000", Cash: "10000", BuyingPower: "40000"}},
		analysis.LatestQuote{Symbol: "AAPL", Feed: "iex", Timestamp: testClockTime.Add(-time.Second), BidPrice: "9", AskPrice: "10"}
}

type policyFunc func(context.Context, analysis.DailySnapshot) (analysis.Decision, error)

func (f policyFunc) Decide(ctx context.Context, s analysis.DailySnapshot) (analysis.Decision, error) {
	return f(ctx, s)
}

func runPlannerCycle(t *testing.T, b *fakeBroker, policy analysis.DecisionPolicy, data *fakeMarketData) (analysis.OrderPlan, string, error) {
	t.Helper()
	dir := t.TempDir()
	cfg := Config{TradingSymbol: "AAPL", ReviewInterval: 6 * time.Hour, RecommendationDirectory: dir, PlannerLimits: analysis.DefaultPlannerLimits(), DecisionPolicy: "openai"}
	cycle, err := analysis.NewCollector(b, data, "AAPL")
	if err != nil {
		t.Fatal(err)
	}
	bot := botService{config: cfg, broker: b, market: data, policy: policy, cycle: cycle}
	path := filepath.Join(dir, "cycle-state.json")
	state, err := readState(path, "AAPL")
	if err != nil {
		t.Fatal(err)
	}
	state.NextReview = testClockTime
	_, article := newsFixture()
	data.news = []analysis.NewsArticle{article}
	if err = storeJSON(path, state); err != nil {
		t.Fatal(err)
	}
	err = bot.attempt(context.Background())
	raw, readErr := os.ReadFile(filepath.Join(dir, "latest-report.json"))
	if readErr != nil {
		t.Fatal(readErr)
	}
	var report struct {
		Plan     analysis.OrderPlan
		RecordID string
	}
	if e := json.Unmarshal(raw, &report); e != nil {
		t.Fatal(e)
	}
	return report.Plan, report.RecordID, err
}
func TestCyclePlannerRefreshesAfterRecommendation(t *testing.T) {
	for _, kind := range []string{"new open order", "cash changed", "position changed", "new clock"} {
		t.Run(kind, func(t *testing.T) {
			s, q := planningFixture()
			b := &fakeBroker{account: s.Account, clock: s.Clock}
			data := &fakeMarketData{quote: q}
			policy := policyFunc(func(_ context.Context, original analysis.DailySnapshot) (analysis.Decision, error) {
				if len(b.calls) != 4 || original.Account.Cash != "10000" {
					t.Fatal("unexpected recommendation snapshot")
				}
				switch kind {
				case "new open order":
					b.openOrders = []analysis.OpenOrder{{ID: "new", Symbol: "MSFT"}}
				case "cash changed":
					b.account.Cash = "2000"
				case "position changed":
					b.positions = []analysis.Position{{Symbol: "AAPL", Side: "long", Quantity: "100", MarketValue: "1000"}}
				case "new clock":
					b.clock.Timestamp = testClockTime.Add(2 * time.Second)
					data.quote.Timestamp = testClockTime.Add(time.Second)
				}
				return analysis.Decision{Action: analysis.DecisionBuy, Symbol: "AAPL", Rationale: "test recommendation", RecordID: "test-record"}, nil
			})
			p, _, err := runPlannerCycle(t, b, policy, data)
			if err != nil {
				t.Fatal(err)
			}

			if kind == "new clock" {
				if p.Status != "preview" || p.ReferenceTime == nil || !p.ReferenceTime.Equal(b.clock.Timestamp) {
					t.Fatal("fresh clock not used")
				}
			} else {
				if p.Status != "blocked" || p.Proposed != nil {
					t.Fatal("planned against old account state")
				}
			}
			want := []string{"clock", "account", "positions", "open_orders", "account", "positions", "open_orders"}
			if kind != "new open order" {
				want = append(want, "clock")
			}
			if !reflect.DeepEqual(b.calls, want) {
				t.Fatalf("calls=%v want=%v", b.calls, want)
			}
			if kind == "new open order" && data.quoteCalls != 0 {
				t.Fatal("unnecessary quote for blocked orders")
			}
		})
	}
}

func TestPlannerRefreshFailuresAreReportedAlongsideRecommendation(t *testing.T) {
	for _, operation := range []string{"account", "positions", "open_orders", "clock", "quote"} {
		t.Run(operation, func(t *testing.T) {
			s, q := planningFixture()
			b := &fakeBroker{account: s.Account, clock: s.Clock}
			data := &fakeMarketData{quote: q}
			failure := errors.New("temporary data failure")
			policy := policyFunc(func(context.Context, analysis.DailySnapshot) (analysis.Decision, error) {
				if operation == "quote" {
					data.quoteFailure = failure
				} else {
					b.failCall = operation
					b.failure = failure
				}
				return analysis.Decision{Action: analysis.DecisionBuy, Symbol: "AAPL", RecordID: "test-record"}, nil
			})
			p, id, err := runPlannerCycle(t, b, policy, data)
			if !errors.Is(err, failure) || id != "test-record" {
				t.Fatalf("error=%v output=%s", err, id)
			}
			if p.Status != "unavailable" || p.Proposed != nil || p.Execution != "disabled" {
				t.Fatal("failed refresh produced a preview")
			}
		})
	}
}

func TestHoldPlannerNeedsNoQuoteOrRefresh(t *testing.T) {
	b := &fakeBroker{}
	data := &fakeMarketData{}
	plan, _, err := runPlannerCycle(t, b, analysis.HoldPolicy{}, data)
	if err != nil || len(b.calls) != 4 || data.quoteCalls != 0 || plan.Execution != "disabled" {
		t.Fatal(plan, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p, err := analysis.RefreshOrderPlan(ctx, b, data, analysis.Decision{Action: analysis.DecisionBuy, Symbol: "AAPL"}, "AAPL", "paper-account", analysis.DefaultPlannerLimits())
	if !errors.Is(err, context.Canceled) || p.Status != "unavailable" || len(b.calls) != 4 || data.quoteCalls != 0 {
		t.Fatal("canceled planner called APIs")
	}
}
