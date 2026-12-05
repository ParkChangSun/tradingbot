package main

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"time"

	"github.com/park/tradingbot/internal/analysis"
)

type marketFeed interface {
	analysis.MarketData
	Hourly(context.Context, string, time.Time) ([]analysis.HourBar, error)
}
type botService struct {
	config  Config
	cycle   *analysis.Collector
	broker  analysis.Broker
	market  marketFeed
	policy  analysis.DecisionPolicy
	metrics botMetrics
}

func (b *botService) attempt(ctx context.Context) (attemptErr error) {
	started := time.Now().UTC()
	stage := "state"
	outcome := "failed"
	defer func() {
		b.metrics.markAttempt(started, outcome)
		if attemptErr != nil {
			slog.WarnContext(ctx, "cycle operation incomplete", "cycle_id", cycleID(ctx), "stage", stage, "outcome", outcome)
		}
	}()
	cfg := b.config
	path := filepath.Join(cfg.RecommendationDirectory, "cycle-state.json")
	s, err := readState(path, cfg.TradingSymbol)
	if err != nil {
		return err
	}
	defer func() { b.metrics.update(s, cfg) }()
	stage = "account_and_daily_market"
	r, err := b.cycle.CollectMarket(ctx)
	if err != nil {
		return err
	}
	var reviewErr, newsErr, planErr error
	plan := analysis.OrderPlan{Status: "not_requested", Execution: "disabled", Limits: cfg.PlannerLimits}
	if r.Outcome != analysis.OutcomeTradingBlocked {
		snap := &r.Snapshot
		stage = "hourly_market"
		snap.Hourly, err = b.market.Hourly(ctx, s.Symbol, snap.Clock.Timestamp)
		if err != nil {
			return err
		}
		s.LastMarket = snap.Clock.Timestamp
		stage = "news"
		newsErr = b.collectNews(ctx, &s, snap)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		s.NewsStatus = "available"
		s.LastNewsCheck = snap.Clock.Timestamp
		if newsErr != nil {
			s.NewsStatus = "unavailable"
		}
		snap.NewsStatus = s.NewsStatus
		stage = "persist_state"
		if err = storeJSON(path, s); err != nil {
			return err
		}
		r.Decision, reviewErr = b.review(ctx, &s, *snap)
		r.Outcome = analysis.OutcomeObserved
		if r.Decision.RecordID != "" {
			r.Outcome = analysis.OutcomeDecisionReady
			plan, planErr = analysis.RefreshOrderPlan(ctx, b.broker, b.market, r.Decision, s.Symbol, snap.Account.ID, cfg.PlannerLimits)
		}
	}
	stage = "persist_state"
	if err = storeJSON(path, s); err != nil {
		return err
	}
	// Reports contain private portfolio data and remain on the volume.
	report := cycleReport{CycleID: cycleID(ctx), Result: r, Plan: plan, LastReviewOutcome: s.ReviewStatus, LastAssessment: s.LastAssessment, RecordID: r.Decision.RecordID, Pending: len(pending(s))}
	report.ReviewThisCycle = "not_due"
	if s.LastReview.Equal(r.Snapshot.Clock.Timestamp) {
		report.ReviewThisCycle = s.ReviewStatus
	}
	if r.Outcome == analysis.OutcomeTradingBlocked {
		report.ReviewThisCycle = "trading_blocked"
	}
	if report.ReviewThisCycle == "unranked" || (reviewErr != nil && s.ReviewStatus == "failed") {
		for _, a := range pending(s) {
			report.Unranked = append(report.Unranked, a.Article)
			if len(report.Unranked) == 10 {
				break
			}
		}
	}
	if err = storeJSON(filepath.Join(cfg.RecommendationDirectory, "latest-report.json"), report); err != nil {
		return err
	}
	outcome = "success"
	if r.Outcome == analysis.OutcomeTradingBlocked {
		outcome = "trading_blocked"
	} else if newsErr != nil || reviewErr != nil || planErr != nil {
		outcome = "degraded"
	}
	slog.InfoContext(ctx, "cycle report saved", "cycle_id", cycleID(ctx), "news", s.NewsStatus, "review", s.ReviewStatus, "pending", report.Pending)
	switch {
	case planErr != nil:
		stage = "order_preview"
	case reviewErr != nil:
		stage = "review"
	case newsErr != nil:
		stage = "news"
	}
	return errors.Join(reviewErr, newsErr, planErr)
}

type cycleReport struct {
	CycleID           string
	Result            analysis.CycleResult
	Plan              analysis.OrderPlan
	ReviewThisCycle   string
	LastReviewOutcome string
	LastAssessment    time.Time
	RecordID          string
	Pending           int
	Unranked          []analysis.NewsArticle `json:",omitempty"`
}
type cycleKey struct{}

func cycleID(ctx context.Context) string { v, _ := ctx.Value(cycleKey{}).(string); return v }
