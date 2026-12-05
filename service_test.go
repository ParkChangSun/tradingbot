package main

import (
	"context"
	"errors"
	"github.com/park/tradingbot/internal/analysis"
	"github.com/park/tradingbot/internal/recommendation"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func (f *fakeMarketData) Hourly(context.Context, string, time.Time) ([]analysis.HourBar, error) {
	return []analysis.HourBar{{DailyBar: analysis.DailyBar{Timestamp: testClockTime.Add(-time.Hour), Open: 99, Low: 98, High: 101, Close: 100, Volume: 120}, Session: "regular"}}, nil
}

func TestServiceRestartReviewAndNewsOutage(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	broker := &fakeBroker{}
	_, article := newsFixture()
	feed := &fakeMarketData{news: []analysis.NewsArticle{article}}
	policy := &fakePolicy{decision: analysis.Decision{Action: analysis.DecisionHold, Symbol: "AAPL", RecordID: "test", Review: []analysis.ReviewItem{{Key: "earnings", IDs: []int{article.ID}, Disposition: "keep", Fact: article.Headline, Evidence: article.Headline, ReviewAt: testClockTime.Add(720 * time.Hour).Format(time.RFC3339)}}}}
	c := Config{DecisionPolicy: "openai", TradingSymbol: "AAPL", RecommendationDirectory: dir, ReviewInterval: 6 * time.Hour, NoteMaxAge: 24 * time.Hour, MonthlyBudget: 3000000000, PlannerLimits: analysis.DefaultPlannerLimits()}
	runCycle := func(at time.Time) error {
		broker.clock.Timestamp = at
		cycle, err := analysis.NewCollector(broker, feed, "AAPL")
		if err != nil {
			t.Fatal(err)
		}
		b := botService{config: c, cycle: cycle, broker: broker, policy: policy, market: feed}
		return b.attempt(ctx)
	}
	state := func() cycleState {
		s, err := readState(filepath.Join(dir, "cycle-state.json"), "AAPL")
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	if err := runCycle(testClockTime); err != nil {
		t.Fatal(err)
	}
	if policy.calls != 0 || len(pending(state())) != 1 {
		t.Fatal("expected pending batch")
	}
	feed.newsFailure = errors.New("feed unavailable")
	if err := runCycle(testClockTime.Add(time.Hour)); !errors.Is(err, feed.newsFailure) {
		t.Fatal(err)
	}
	s := state()
	if s.NewsStatus != "unavailable" || !s.Checkpoint.Equal(testClockTime) || !s.LastMarket.Equal(testClockTime.Add(time.Hour)) {
		t.Fatal(s)
	}
	if report, err := os.ReadFile(filepath.Join(dir, "latest-report.json")); err != nil || !strings.Contains(string(report), "unavailable") {
		t.Fatal("missing degraded report")
	}
	feed.newsFailure = nil
	if err := runCycle(testClockTime.Add(6 * time.Hour)); err != nil {
		t.Fatal(err)
	}
	s = state()
	if policy.calls != 1 || len(pending(s)) != 0 || !s.Notes["earnings"].Review.Equal(testClockTime.Add(30*time.Hour)) {
		t.Fatal(s)
	}
	feed.news = nil
	if err := runCycle(testClockTime.Add(12 * time.Hour)); err != nil {
		t.Fatal(err)
	}
	if policy.calls != 1 || state().ReviewStatus != "empty" {
		t.Fatal("paid empty review")
	}
	policy.failure = recommendation.ErrMonthlyBudget
	if err := runCycle(testClockTime.Add(30 * time.Hour)); !errors.Is(err, recommendation.ErrMonthlyBudget) || state().ReviewStatus != "deferred_budget" {
		t.Fatal(err)
	}
}

func newsFixture() (analysis.NewsRequest, analysis.NewsArticle) {
	req := analysis.NewsRequest{Symbol: "AAPL", Start: testClockTime.Add(-24 * time.Hour), End: testClockTime}
	return req, analysis.NewsArticle{ID: 1, Headline: "Company reports earnings", Summary: "Reported revenue increased.", URL: "https://example.test/news/1", PublishedAt: req.Start, UpdatedAt: req.End, Symbols: []string{"AAPL"}}
}
