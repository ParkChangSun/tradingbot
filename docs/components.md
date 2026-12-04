# Key components and data flow

A cycle reads the market clock, account, positions, and open orders. A trading-blocked account stops further analysis. Otherwise the cycle collects and validates daily bars and symbol news, passes the snapshot to the configured decision policy, and reports the result. Closed market hours do not prevent read-only analysis. Collection or validation errors fail the cycle; the scheduler logs the failure and waits for the next attempt.

## Market data and news

The history request uses 20 daily IEX bars, split-adjusted in USD, from the previous 120 calendar days. The cutoff is midnight in New York at the start of the broker clock's date, so today's bar is excluded. The application validates the returned bars, but does not prove every expected exchange session is present or archive a reproducible historical dataset.

News covers the 24 hours ending at the broker clock time. The API filters by update time; older articles updated in that window can appear. The application fetches at most 11 results and retains up to 10 distinct articles, with a flag when the raw fetch reaches the extra result. Invalid data or access failures fail the cycle instead of triggering a fallback.

## Recommendations and previews

The hold policy makes no OpenAI calls. The optional OpenAI policy sends account, price, news, and previous recommendation context, validates the structured response, and records the request and outcome in a local journal. Input-size and per-cycle cost bounds are enforced; news may be reduced to fit, with omissions recorded. Credentials are excluded from model input and journal records.

For buy or sell intent, the planner refreshes account state and obtains a current quote before calculating a whole-share preview. Its default limits are long-only, cash-funded, no open orders, 10% maximum position weight, 80% maximum invested weight, and 2% maximum order weight. Stale or missing quotes block planning. A hold requires no refreshed quote. The report distinguishes preview, blocked, no-trade, unavailable, and not-requested outcomes; none can submit an order. Execution safeguards, reconciliation, and recovery remain future work.
