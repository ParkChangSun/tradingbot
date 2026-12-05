package main

import (
	"fmt"
	"github.com/park/tradingbot/internal/recommendation"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

type botMetrics struct {
	text    atomic.Value
	attempt atomic.Value
}

func timestamp(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}
func (m *botMetrics) update(s cycleState, c Config) {
	var out strings.Builder
	queue := pending(s)
	var oldest time.Time
	for _, a := range queue {
		if oldest.IsZero() || a.FirstSeen.Before(oldest) {
			oldest = a.FirstSeen
		}
	}
	fmt.Fprintf(&out, "tradingbot_market_refresh_timestamp_seconds %d\ntradingbot_news_check_timestamp_seconds %d\ntradingbot_news_checkpoint_timestamp_seconds %d\ntradingbot_review_timestamp_seconds %d\ntradingbot_assessment_timestamp_seconds %d\ntradingbot_pending_articles %d\ntradingbot_oldest_pending_timestamp_seconds %d\n", timestamp(s.LastMarket), timestamp(s.LastNewsCheck), timestamp(s.Checkpoint), timestamp(s.LastReview), timestamp(s.LastAssessment), len(queue), timestamp(oldest))
	fmt.Fprintf(&out, "tradingbot_news_status{outcome=%q} 1\ntradingbot_review_status{outcome=%q} 1\n", s.NewsStatus, s.ReviewStatus)
	j := recommendation.MonthlyJournal{FileRecommendationJournal: recommendation.FileRecommendationJournal{Directory: c.RecommendationDirectory}}
	if n, e := j.Spent(time.Now()); e == nil {
		fmt.Fprintf(&out, "tradingbot_monthly_spend_usd %.9f\n", float64(n)/1e9)
	}
	fmt.Fprintf(&out, "tradingbot_monthly_limit_usd %.9f\n", float64(c.MonthlyBudget)/1e9)
	m.text.Store(out.String())
}
func (m *botMetrics) markAttempt(start time.Time, outcome string) {
	m.attempt.Store(fmt.Sprintf("tradingbot_collection_attempt_timestamp_seconds %d\ntradingbot_collection_status{outcome=%q} 1\n", start.Unix(), outcome))
}
func (m *botMetrics) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	fmt.Fprint(w, m.text.Load())
	if result := m.attempt.Load(); result != nil {
		fmt.Fprint(w, result)
	}
}
