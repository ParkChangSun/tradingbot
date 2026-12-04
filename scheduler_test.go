package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/park/tradingbot/internal/analysis"
)

func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return &logs
}

func TestScheduledStartupRepeatAndFailure(t *testing.T) {
	logs := captureLogs(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls, waits := 0, 0
	err := runScheduled(ctx, 24*time.Hour, func(context.Context) error {
		calls++
		if calls == 1 {
			return errors.New("news unavailable")
		}
		return nil
	}, func(_ context.Context, d time.Duration) error {
		waits++
		if d != 24*time.Hour || calls != waits {
			t.Fatalf("not immediate and serial: duration=%s calls=%d waits=%d", d, calls, waits)
		}
		if waits == 2 {
			cancel()
			return ctx.Err()
		}
		return nil
	})
	if err != nil || calls != 2 || waits != 2 {
		t.Fatalf("err=%v calls=%d waits=%d", err, calls, waits)
	}
	for _, want := range []string{"analysis cycle started", "analysis cycle failed", "news unavailable", "analysis cycle completed", "next_run=", "analysis service stopped"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("missing log %q", want)
		}
	}
}

func TestScheduledCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := runContinuously(ctx, time.Hour, func(context.Context) error { t.Fatal("cycle after cancellation"); return nil }); err != nil {
		t.Fatal(err)
	}
	if err := waitForCycle(ctx, 24*time.Hour); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	if err := runScheduled(ctx, time.Hour, func(received context.Context) error { cancel(); return received.Err() }, func(context.Context, time.Duration) error { t.Fatal("wait after cancellation"); return nil }); err != nil {
		t.Fatal(err)
	}
}

func TestAnalysisProgressLogs(t *testing.T) {
	logs := captureLogs(t)
	var output bytes.Buffer
	if err := run(context.Background(), &output, &fakeBroker{}, analysis.HoldPolicy{}, &fakeMarketData{}, "AAPL", analysis.DefaultPlannerLimits()); err != nil {
		t.Fatal(err)
	}
	for _, stage := range []string{"account_snapshot", "market_history", "news ready", "articles=0", "decision", "order_preview"} {
		if !strings.Contains(logs.String(), stage) {
			t.Errorf("missing %q in %s", stage, logs)
		}
	}
	if !strings.Contains(output.String(), "outcome=no_action") || !strings.Contains(output.String(), `"status":"no_trade"`) {
		t.Fatal(output.String())
	}
}
