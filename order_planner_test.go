package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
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

func outputPlan(t *testing.T, output string) analysis.OrderPlan {
	t.Helper()
	parts := strings.SplitN(output, "\n", 2)
	if len(parts) != 2 {
		t.Fatal("missing structured report")
	}
	var report struct {
		Plan analysis.OrderPlan `json:"order_plan"`
	}
	if err := json.Unmarshal([]byte(parts[1]), &report); err != nil {
		t.Fatal(err)
	}
	return report.Plan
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
				return analysis.Decision{Action: analysis.DecisionBuy, Symbol: "AAPL", Rationale: "test recommendation"}, nil
			})
			var out bytes.Buffer
			if err := run(context.Background(), &out, b, policy, data, "AAPL", analysis.DefaultPlannerLimits()); err != nil {
				t.Fatal(err)
			}
			p := outputPlan(t, out.String())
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
			var out bytes.Buffer
			err := run(context.Background(), &out, b, policy, data, "AAPL", analysis.DefaultPlannerLimits())
			if !errors.Is(err, failure) || !strings.Contains(out.String(), `"record_id":"test-record"`) {
				t.Fatalf("error=%v output=%s", err, out.String())
			}
			if p := outputPlan(t, out.String()); p.Status != "unavailable" || p.Proposed != nil || p.Execution != "disabled" {
				t.Fatal("failed refresh produced a preview")
			}
		})
	}
}

func TestHoldPlannerNeedsNoQuoteOrRefresh(t *testing.T) {
	b := &fakeBroker{}
	data := &fakeMarketData{}
	var out bytes.Buffer
	if err := run(context.Background(), &out, b, analysis.HoldPolicy{}, data, "AAPL", analysis.DefaultPlannerLimits()); err != nil {
		t.Fatal(err)
	}
	if len(b.calls) != 4 || data.quoteCalls != 0 || outputPlan(t, out.String()).Status != "no_trade" {
		t.Fatal("hold unexpectedly requested sizing data")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p, err := analysis.RefreshOrderPlan(ctx, b, data, analysis.Decision{Action: analysis.DecisionBuy, Symbol: "AAPL"}, "AAPL", "paper-account", analysis.DefaultPlannerLimits())
	if !errors.Is(err, context.Canceled) || p.Status != "unavailable" || len(b.calls) != 4 || data.quoteCalls != 0 {
		t.Fatal("canceled planner called APIs")
	}
}
