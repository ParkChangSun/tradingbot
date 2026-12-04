package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/park/tradingbot/internal/analysis"
	"github.com/park/tradingbot/internal/recommendation"
)

func TestRunPrintsCycleResult(t *testing.T) {
	broker := &fakeBroker{
		clock: analysis.MarketClock{IsOpen: true},
		positions: []analysis.Position{
			{Symbol: "AAPL"},
		},
	}
	var output bytes.Buffer

	if err := run(context.Background(), &output, broker, analysis.HoldPolicy{}, &fakeMarketData{}, "AAPL", analysis.DefaultPlannerLimits()); err != nil {
		t.Fatalf("run returned error: %v", err)
	}

	const want = "daily cycle outcome=no_action dry_run=true execution=disabled risk_limits=preview_configured plan=no_trade positions=1 open_orders=0 market_open=true history=ready symbol=AAPL bars=20 latest_bar=2026-10-29 feed=iex adjustment=split\n"
	if got := output.String(); !strings.HasPrefix(got, want) || !strings.Contains(got, `"status":"no_trade"`) {
		t.Fatalf("output = %q, want %q", got, want)
	}
}

type recommendationTransport func(*http.Request) (*http.Response, error)

func (f recommendationTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestRunPrintsAndStoresAIRecommendation(t *testing.T) {
	const rationale = "Wait for more price history."
	decision, err := json.Marshal(analysis.Decision{
		Action: analysis.DecisionHold, Symbol: "AAPL", Rationale: rationale,
		ReassessmentConditions: []string{"Reassess after the next daily close."},
		NextReviewDate:         "2026-11-02",
	})
	if err != nil {
		t.Fatal(err)
	}
	response, err := json.Marshal(map[string]any{
		"model": recommendation.ApprovedModel, "service_tier": "default", "status": "completed",
		"usage": map[string]int{"input_tokens": 1000, "output_tokens": 500},
		"output": []any{map[string]any{
			"type": "message", "content": []any{map[string]string{"type": "output_text", "text": string(decision)}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: recommendationTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(response))}, nil
	})}
	journal := recommendation.FileRecommendationJournal{Directory: t.TempDir()}
	policy, err := recommendation.NewOpenAIPolicy("fake-key", recommendation.ApprovedModel, recommendation.DefaultCycleBudgetNanodollars, client, journal)
	if err != nil {
		t.Fatal(err)
	}
	broker := &fakeBroker{account: analysis.AccountSnapshot{
		ID: "paper-account", Status: "ACTIVE", Currency: "USD", Equity: "10000", Cash: "9000", BuyingPower: "9000",
	}}
	var output bytes.Buffer
	if err := run(context.Background(), &output, broker, policy, &fakeMarketData{}, "AAPL", analysis.DefaultPlannerLimits()); err != nil {
		t.Fatal(err)
	}
	summary, body, found := strings.Cut(output.String(), "\n")
	if !found || !strings.Contains(summary, "execution=disabled risk_limits=preview_configured") {
		t.Fatalf("summary=%q", summary)
	}
	var report struct {
		RecordID       string                          `json:"record_id"`
		Recommendation analysis.Decision               `json:"recommendation"`
		Validation     recommendation.ValidationReport `json:"validation"`
		Usage          *analysis.TokenUsage            `json:"usage"`
		Plan           analysis.OrderPlan              `json:"order_plan"`
	}
	if err := json.Unmarshal([]byte(body), &report); err != nil {
		t.Fatal(err)
	}
	if report.RecordID == "" || report.Recommendation.Rationale != rationale ||
		report.Validation.Execution != "disabled" || report.Usage == nil ||
		report.Usage.CostUpperNanodollars <= 0 || report.Plan.Status != "no_trade" {
		t.Fatalf("report=%s", body)
	}
	latest, err := journal.Latest(broker.account.ID, []string{"AAPL"})
	if err != nil || latest["AAPL"] == nil || latest["AAPL"].ID != report.RecordID {
		t.Fatalf("latest=%+v error=%v", latest, err)
	}
}

func TestRunPrintsGuardedCycle(t *testing.T) {
	broker := &fakeBroker{account: analysis.AccountSnapshot{TradingBlocked: true}}
	data := &fakeMarketData{}
	var output bytes.Buffer
	if err := run(context.Background(), &output, broker, analysis.HoldPolicy{}, data, "AAPL", analysis.DefaultPlannerLimits()); err != nil {
		t.Fatal(err)
	}
	const want = "daily cycle outcome=trading_blocked dry_run=true execution=disabled risk_limits=preview_configured plan=not_requested positions=0 open_orders=0 market_open=false history=skipped\n"
	if !strings.HasPrefix(output.String(), want) || !strings.Contains(output.String(), `"status":"not_requested"`) || data.calls != 0 {
		t.Fatalf("output=%q data calls=%d", output.String(), data.calls)
	}
}

func TestRunPrintsClosedMarketHistoryDate(t *testing.T) {
	// The broker clock is already the next UTC day, but still October 29 in New York.
	now := time.Date(2026, 10, 30, 2, 0, 0, 0, time.UTC)
	broker := &fakeBroker{clock: analysis.MarketClock{Timestamp: now}}
	bars := historyFixture(analysis.HistoryRequest{
		Cutoff: time.Date(2026, 10, 29, 4, 0, 0, 0, time.UTC),
		Count:  20,
	})
	var output bytes.Buffer
	if err := run(context.Background(), &output, broker, analysis.HoldPolicy{}, &fakeMarketData{bars: bars}, "AAPL", analysis.DefaultPlannerLimits()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "market_open=false history=ready symbol=AAPL bars=20 latest_bar=2026-10-28") {
		t.Fatalf("output=%q", output.String())
	}
}

type failingWriter struct{ err error }

func (w failingWriter) Write([]byte) (int, error) { return 0, w.err }
func TestRunPropagatesOutputError(t *testing.T) {
	failure := errors.New("write failed")
	err := run(context.Background(), failingWriter{failure}, &fakeBroker{}, analysis.HoldPolicy{}, &fakeMarketData{}, "AAPL", analysis.DefaultPlannerLimits())
	if !errors.Is(err, failure) {
		t.Fatalf("error=%v", err)
	}
}
