package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"
)

// Run immediately, then wait a full interval after each completed attempt.
// Calls are serial; failures wait for the next scheduled attempt, never immediate retries.
func runContinuously(ctx context.Context, interval time.Duration, cycle func(context.Context) error) error {
	return runScheduled(ctx, interval, cycle, waitForCycle)
}

func waitForCycle(ctx context.Context, interval time.Duration) error {
	timer := time.NewTimer(interval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func runScheduled(ctx context.Context, interval time.Duration, cycle func(context.Context) error, wait func(context.Context, time.Duration) error) error {
	if interval <= 0 || cycle == nil || wait == nil {
		return fmt.Errorf("positive interval, cycle, and wait are required")
	}
	for {
		if ctx.Err() != nil {
			slog.Info("analysis service stopped")
			return nil
		}
		started := time.Now()
		cycleCtx := context.WithValue(ctx, cycleKey{}, started.UTC().Format(time.RFC3339Nano))
		logger := slog.With("cycle_id", cycleID(cycleCtx))
		logger.Info("analysis cycle started")
		err := cycle(cycleCtx)
		if ctx.Err() != nil {
			slog.Info("analysis service stopped")
			return nil
		}
		if err != nil {
			logger.Error("analysis cycle failed", "error_type", fmt.Sprintf("%T", err), "duration", time.Since(started))
		} else {
			logger.Info("analysis cycle completed", "duration", time.Since(started))
		}
		slog.InfoContext(ctx, "analysis waiting", "next_run", time.Now().Add(interval).UTC().Format(time.RFC3339))
		if err := wait(ctx, interval); err != nil {
			if ctx.Err() != nil {
				slog.Info("analysis service stopped")
				return nil
			}
			return fmt.Errorf("wait for next analysis: %w", err)
		}
	}
}
