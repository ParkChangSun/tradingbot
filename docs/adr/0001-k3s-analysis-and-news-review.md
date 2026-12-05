# ADR 0001 — Run hourly analysis and batch AI news reviews on K3s

**Date** 2026-12-04

**Status** Accepted and implemented for v1. Live cluster verification is pending.

## Context

The bot performs read-only analysis of one US stock symbol using Alpaca Paper Trading. Before v1, the bot ran immediately at startup, waited 24 hours after each attempt, and read a rolling 24-hour news window. Its optional AI policy has a per-cycle budget. The existing Docker Compose setup persists the recommendation journal. See the [project guide](../README.md) for current behavior.

The homelab needs around-the-clock factual reports, selective AI review within a small monthly budget, and visibility into whether data collection succeeds. Kubernetes pod health alone cannot establish that an analysis cycle completed.

## Decisions

### Collection and reporting

- Run a factual analysis cycle around the clock. Default to hourly collection and six-hour AI review windows. Configure the intervals independently through environment variables.
- Refresh the market clock, paper account, positions, open orders, and market data each cycle, subject to the existing account and data validation guards. Use daily price history and completed hourly candles with volume. Include premarket, regular, and after-hours observations with session labels and timestamps.
- Publish a local report even when no news qualifies or no paid assessment occurs. Identify pending stories and the time of the last AI assessment. When there is no new candle, retain its actual timestamp so readers can tell whether a price observation followed a news event.
- Preserve read-only operation. A recommendation may yield a dry-run preview. It grants no authority to submit an order.

### Incremental news and background notes

- On first collection, retrieve the preceding 24 hours of symbol-tagged news through the cutoff available to the account. Thereafter collect additions and revisions since the last successfully covered cutoff. Page through the interval before advancing the durable checkpoint. Use article ID and update time to handle revisions and repeated results at inclusive boundaries.
- If news collection fails, continue with available market and account data, mark news unavailable, and retain the checkpoint for retry. A successful check with zero stories is a separate outcome.
- Batch pending stories for AI review. Rank by importance to the symbol, group related coverage, and preserve material facts, figures, qualifiers, timestamps, and source references. Keep low-importance stories and their exclusion reasons available for inspection. Use a source excerpt or original summary when a condensed claim needs support.
- If ranking fails, keep the articles pending for retry. When an assessment can still proceed, use the newest stories that fit and label them unranked. If a review finds every story routine, the market and account analysis still stands.
- Keep one active background note per significant event. A symbol may have several notes. Update a note when a correction changes its meaning. The AI chooses the next review time within a configurable maximum interval. At review, retain, revise, or retire the note. Include relevant notes within the request budget and retain omitted notes and their review times. Present an updated fact once when an article and note cover the same development.

### Paid reviews and input limits

- Review pending articles and due notes at the six-hour window. Skip empty batches. Hourly reports continue between reviews. A story arriving just after a review may wait nearly six hours for assessment, or longer if the budget is exhausted.
- Enforce a configurable calendar-month ceiling, initially USD 3, shared across ranking, note review, and recommendations. Reserve a conservative cost before a paid call, reconcile with actual usage when available, and persist the spending record across restarts. Defer unaffordable work and retain the pending batch.
- Bound request size and total cycle spending. Preserve account and price context, then select source-backed material changes and relevant older notes that fit. Keep omitted material available for later review. The legacy ten-article limit and serialized-request byte ceiling are implementation details. The final design does not depend on either number.
- A local synthetic sizing trial informed this decision. In one busy-hour fixture the current reduction logic retained ten headlines but discarded every summary, including the size of a forecast cut. Retaining eight articles with summaries preserved that figure under the same ceiling. This establishes a failure mode for that fixture. Production limits still need measurement.

### K3s deployment and monitoring

- Target the homelab K3s cluster. Use a single-replica Deployment with a Recreate rollout and persistent storage for the journal, news checkpoint, pending stories, event notes, and budget state. Keep credentials outside version control.
- Expose internal application metrics through a Service and a ServiceMonitor selected by the existing kube-prometheus-stack installation. Use Grafana to show the last successful market/account refresh, last news check and outcome, pending count and oldest pending age, last AI review and outcome, and monthly spend.
- Send structured operational logs through Grafana Alloy to Loki. Use a cycle identifier to follow an attempt. Keep account details and full analysis reports out of the operational log stream. Defer Alertmanager notifications.

## Alternatives and consequences

Assessing every hourly news batch would shorten the time to an AI judgment. Batching lets one review consider related stories and corrections together and avoids repeatedly sending the same context. Local headline visibility remains hourly. The monthly ceiling takes precedence over the six-hour review cadence.

A Kubernetes CronJob would suit a one-shot executable. Keeping schedules in one long-running process fits the existing entry point and allows collection and paid review to run at different intervals. Durable state is required for recovery after a pod restart.

## Open implementation choices and verification

V1 uses UTC monthly accounting, a configurable seven-day note-review maximum, and the existing conservative request and per-cycle spending bounds. No price-only paid trigger was agreed. Grafana's initial scope is operational status. The interface for inspecting excluded articles and their reasons remains open.

Verify with fake transports and a simulated clock that an empty review makes no paid call, a news outage preserves the checkpoint, and an unaffordable review retains the batch. Exercise a pod restart with pending work and recorded spending. On K3s, verify successful collection in Grafana and correlate the same cycle in Loki without exposing holdings. Local regression checks cover the scheduling and persistence behavior. Cluster verification requires a deployed instance.
