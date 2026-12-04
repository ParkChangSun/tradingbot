package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/park/tradingbot/internal/analysis"
	"github.com/park/tradingbot/internal/recommendation"
)

func run(ctx context.Context, w io.Writer, broker analysis.Broker, policy analysis.DecisionPolicy, marketData analysis.MarketData, symbol string, limits analysis.PlannerLimits) error {
	if err := limits.Validate(); err != nil {
		return err
	}
	cycle, err := analysis.NewDailyCycle(broker, policy, marketData, symbol)
	if err != nil {
		return err
	}
	result, err := cycle.Run(ctx)
	if err != nil {
		return err
	}
	slog.InfoContext(ctx, "analysis stage", "stage", "order_preview", "symbol", symbol)
	plan, planErr := analysis.RefreshOrderPlan(ctx, broker, marketData, result.Decision, cycle.Symbol(), result.Snapshot.Account.ID, limits)
	slog.InfoContext(ctx, "analysis result", "symbol", symbol, "outcome", result.Outcome, "action", result.Decision.Action, "plan", plan.Status, "record_id", result.Decision.RecordID, "execution", "disabled")

	return writeReport(w, result, plan, planErr)
}

func writeReport(w io.Writer, result analysis.CycleResult, plan analysis.OrderPlan, planErr error) error {
	historySummary := "history=skipped"
	if history := result.Snapshot.History; len(history.Bars) > 0 {
		historySummary = fmt.Sprintf("history=ready symbol=%s bars=%d latest_bar=%s feed=%s adjustment=%s", history.Symbol, len(history.Bars), history.Bars[len(history.Bars)-1].Timestamp.Format(time.DateOnly), history.Feed, history.Adjustment)
	}
	_, err := fmt.Fprintf(
		w,
		"daily cycle outcome=%s dry_run=%t execution=disabled risk_limits=preview_configured plan=%s positions=%d open_orders=%d market_open=%t %s\n",
		result.Outcome,
		result.DryRun,
		plan.Status,
		len(result.Snapshot.Positions),
		len(result.Snapshot.OpenOrders),
		result.Snapshot.Clock.IsOpen, historySummary,
	)
	if err != nil {
		return errors.Join(err, planErr)
	}
	if result.Decision.RecordID != "" {
		err = json.NewEncoder(w).Encode(struct {
			RecordID       string                          `json:"record_id"`
			Recommendation analysis.Decision               `json:"recommendation"`
			Validation     recommendation.ValidationReport `json:"validation"`
			Usage          *analysis.TokenUsage            `json:"usage"`
			Plan           analysis.OrderPlan              `json:"order_plan"`
		}{result.Decision.RecordID, result.Decision, recommendation.ExecutionDisabled("valid", result.Snapshot), result.Decision.Usage, plan})
	} else {
		err = json.NewEncoder(w).Encode(struct {
			Plan analysis.OrderPlan `json:"order_plan"`
		}{plan})
	}
	return errors.Join(err, planErr)
}
