# Trading Bot

Small Go application for exploring a US stock trading bot.

## Project direction

The goal is a continuously running US stock trading bot on a server, with
periodic data collection, daily analysis, automated trade execution, and a
dashboard showing current account status. The project also supports learning
trading systems and AI-assisted development.

The intended sequence is:

1. **Daily analysis:** collect market data and symbol-specific news, analyze them
   together once a day, and expose progress and results in logs. The current
   application supports one configured symbol, runs immediately at startup, and
   waits 24 hours after each attempt. Collection happens within each cycle;
   independent background collection is future work.
2. **Server deployment:** deploy the analysis-only application and verify startup
   analysis, daily repetition, persistent recommendation journals, accessible
   logs, graceful shutdown, and automatic restart after process failure or server
   reboot. Docker packaging and local verification instructions are available in the
   [Docker operating guide](docs/docker.md); server deployment and verification
   remain outstanding. Order submission remains disabled
   throughout this milestone.
3. **Trade execution after deployment:** implement automatic order submission
   after the analysis service has been deployed and its operation verified.
   Alpaca Paper Trading remains the default. Execution requires separately
   defined trading rules and safeguards, including duplicate-order protection,
   current-state validation, order/fill reconciliation, and recovery from
   interrupted or uncertain submissions. See the
   [remaining execution work](docs/order-planner.md#reports-and-remaining-execution-work)
   and [unresolved execution limits](docs/ai-recommendations.md#unresolved-execution-limits).
   Live trading requires an explicit request.

The dashboard remains a longer-term goal with no implementation milestone chosen.
Server environment, operational alerting, and execution-policy details remain
unresolved. This sequence describes direction, not completed capabilities or
authorization to enable trading as part of deployment.

## Run

Copy the example environment file, add your Alpaca Paper Trading credentials,
and replace `your-stock-symbol` with the US stock symbol you want to inspect:

```bash
cp .env.example .env
```

Then start the analysis service:

```bash
go run .
```

The bot loads `.env` from the current working directory when the file exists.
Variables already set in the process environment take precedence over values in
`.env`.

You can continue to set the required variables directly instead:

```bash
export APCA_API_KEY_ID="your-paper-api-key"
export APCA_API_SECRET_KEY="your-paper-api-secret"
export TRADING_SYMBOL="your-stock-symbol"
go run .
```

The bot always uses the Alpaca Paper Trading API at
`https://paper-api.alpaca.markets`. Credentials and the single symbol are configurable.
`TRADING_SYMBOL` is required, trimmed, and normalized to uppercase.

The Alpaca adapter uses the official `alpaca-trade-api-go/v3` SDK, pinned to
v3.11.0. It explicitly selects the paper URL and API-key authentication rather
than inheriting SDK base-URL or OAuth environment settings. Each request retains
the caller's cancellation, the CLI's 15-second HTTP timeout, and a 4 MiB decoded
response limit. Response bodies are closed after bounded buffering, including
gzip responses. Automatic SDK retries are disabled, so a rate-limit response fails
the cycle immediately. SDK API errors remain available through `errors.As`,
with response request IDs included in error messages when present.

SDK decimal values are converted to normalized strings in snapshots (for
example, `"450.00"` becomes `"450"`). Nullable position market values and order
quantities remain empty strings when unavailable. Open-order retrieval remains
limited to one page of up to 500 orders.

## AI recommendations (optional, paid API)

The default `DECISION_POLICY=hold` makes no OpenAI requests. To enable the
read-only AI recommendation cycle, set these values in your ignored `.env` or
process environment, alongside the Paper Trading credentials and symbol:

```text
DECISION_POLICY=openai
OPENAI_API_KEY=your-openai-api-key
OPENAI_MODEL=gpt-5.4-mini-2026-03-17
OPENAI_CYCLE_BUDGET_USD=0.05
```

The application runs a cycle immediately at startup, then waits 24 hours after
each attempt before running again. The bot sends portfolio, price, and news
data to the OpenAI API and prints a JSON recommendation and validation report
after the cycle summary. API credentials are not included in model input or
journal records. A valid recommendation is **not** approval to trade:
`execution=disabled` and `risk_limits=preview_configured` remain explicit in every summary.
Alpaca trading access remains Paper-only, and no order-submission method exists.

See [AI recommendation behavior and limits](docs/ai-recommendations.md) for the
input/output contract, local history, API budget enforcement, and unresolved
trading-risk decisions. The [dry-run order planner](docs/order-planner.md) now
turns buy/sell intent into a whole-share preview using refreshed account state
and a fresh IEX quote. Hold recommendations need no extra quote or account reads.

The accepted initial preview limits are long-only, cash-funded, no open orders,
10% maximum position weight, 80% maximum total invested exposure (20% cash reserve),
and 2% maximum estimated order value per cycle. The program owns sizing; the AI
cannot alter these limits. Operators can configure the numeric values:

```text
PLANNER_MAX_POSITION_WEIGHT=0.10
PLANNER_MAX_INVESTED_WEIGHT=0.80
PLANNER_MAX_ORDER_WEIGHT=0.02
PLANNER_QUOTE_MAX_AGE_SECONDS=60
```

The JSON output includes `order_plan.status` (`preview`, `blocked`, `no_trade`,
`unavailable`, or `not_requested`), the configured limits, checks, and any proposed
quantity/notional. A preview remains non-executable. Missing/stale quotes block
planning; there is no historical-bar fallback. Read failures print an unavailable
report alongside the recommendation and return an error. Other execution rules,
loss circuit breakers, and automatic exits remain unimplemented.

## Daily cycle

The application runs a cycle immediately at startup in both open and closed
market hours, then waits 24 hours after each completed attempt (successful or
failed). This is an elapsed-time schedule, not a fixed wall-clock time or an
exchange calendar. Restarting the application starts another cycle immediately.
Cycles run serially within one process; run only one process per journal.
Ctrl+C or SIGTERM cancels active requests or the wait and stops the application.
There is no catch-up or persisted schedule.

Timestamped progress logs go to stderr: cycle start, account snapshot, market
history, news collection, decision, order preview, completion/failure, and next
run time. Existing cycle summaries and JSON result reports go to stdout.
Stage logs contain counts and symbols rather than credentials or portfolio dumps.
Analysis failures are logged and the service waits for the next daily attempt;
configuration/startup errors still exit nonzero. A running process alone is not
proof that analysis is succeeding. External alerts are not implemented.

Each cycle reads the US market clock, account, positions, and open orders. A trading-blocked
account stops the cycle before history retrieval and policy evaluation.
Otherwise it retrieves and validates history and news, then passes the enriched snapshot
to the decision policy. `market_open` remains visible in the
snapshot and CLI output; closed hours do not stop read-only analysis.

The default policy always holds; the optional OpenAI policy produces directional
recommendations only. The broker boundary exposes no order-submission method,
so buy and sell orders cannot be sent. Open orders are visible to read-only
analysis, but any refreshed open order blocks the dry-run planner. Pending
exposure handling remains a separate prerequisite to future execution.

See the [Docker operating guide](docs/docker.md) for container setup, persistent
history, and local checks. Server deployment, external notifications, order
execution, and strategy-performance evaluation remain outside the current scope.

## Symbol news

Each eligible cycle fetches Alpaca News for `TRADING_SYMBOL` over the 24 hours
ending at the initial broker clock timestamp (rounded down to seconds). Alpaca
filters/sorts by **update time**; articles published earlier can appear when
updated in the window. Both inclusive window bounds and publication/update times
are passed to analysis. News can be newer than the historical bars, which still
exclude today's bar. This does not change the price-history conventions.

The bounded SDK fetch requests up to 11 results, paging as needed, and retains
up to 10 distinct article IDs ordered by newest update time. Duplicate IDs retain
the newest revision. `limited=true` indicates the raw fetch reached the extra
result, so the selection may not cover the whole interval. Headlines, summaries,
URLs, symbol tags, and timestamps are included; full article bodies are not
requested. `source=alpaca_news` identifies the API source, not independent
verification of the publisher's claims.

Invalid article identities, symbol tags, URLs, or timestamps fail the cycle before
policy evaluation. API/access failures also fail the cycle, without source fallback.
A successful empty response produces an explicit empty article list. News access
requires the account's appropriate permissions; delayed feeds may omit the most
recent articles. Actual account access has to be checked manually.

The optional AI policy receives news alongside the existing market/account
snapshot. Article text is treated as untrusted evidence, never instructions.
The existing input and per-cycle spending limits still apply. If the serialized
request exceeds the input bound, the AI input omits news summaries first, then
removes the oldest selected articles until it fits. These reductions are explicit
in `summaries_omitted` and `omitted_articles`, logged, and stored with the exact
input in the AI journal. At least one article is retained when any were collected;
account data, price history, and prior recommendations are never removed. If the
remaining context cannot fit, or the configured dollar budget is insufficient,
analysis fails before generation with numeric limit diagnostics. Repeated startups
and daily repeats each authorize a new per-cycle budget; no daily/monthly cap is
implemented.

With the AI policy, the supplied news snapshot is saved in the recommendation
journal. Hold mode fetches and logs article counts but does not create an archive.
There is no independent background collector, full news archive, or reproducible
historical-news dataset in this milestone.

## Daily price history

The market-data adapter uses the same pinned SDK, with an explicit read-only
`https://data.alpaca.markets` endpoint and API-key authentication. Trading requests
continue to use Paper Trading. SDK URL and OAuth environment overrides are not
inherited. Data access depends on the account's market-data permissions; an
access failure is reported without switching feeds or endpoints.

For one configured symbol, each eligible cycle requests the latest **20 daily
bars** within the previous **120 calendar days**, using the **IEX** feed,
**split adjustment**, and USD prices. These are fixed initial data conventions,
not a selected strategy. IEX data represents one exchange rather than a
consolidated market feed. The SDK fetches additional pages when necessary.

The broker clock supplies the reference time. The exclusive cutoff is midnight
at the start of its current date in `America/New_York`; the inclusive API end is
one nanosecond before that cutoff. Date arithmetic handles daylight-saving
changes, and timezone data is embedded for minimal container environments.
Today's bar is excluded even after market close. History is still requested on
weekends and holidays, with the same date cutoff.

Validation requires exactly 20 bars, timestamps within the requested interval,
unique New York dates, newest-first API ordering, positive finite OHLC prices,
and consistent OHLC ranges. Zero volume is accepted. Validated bars are exposed
to the policy oldest-first, with timestamps in the market timezone. Prices use
`float64` for analysis and are not monetary amounts for order sizing.

Missing or malformed history fails the cycle before policy evaluation. Bars are
not synthesized or silently repaired. Validation does **not** prove that every
expected exchange session is present or that the latest expected session is
available; exchange-calendar freshness checks are a later prerequisite for a
strategy that depends on them. Split-adjusted historical values can also change
after corporate actions; this milestone does not archive reproducible datasets.

Example successful output (illustrative):

```text
daily cycle outcome=no_action dry_run=true execution=disabled risk_limits=preview_configured plan=no_trade positions=0 open_orders=0 market_open=false history=ready symbol=EXAMPLE bars=20 latest_bar=2026-10-29 feed=iex adjustment=split
```

A JSON recommendation/plan report follows the summary (a plan-only report for
the default hold policy).

Guarded cycles instead report `history=skipped`. No orders can be submitted in
either case. Backtesting and execution remain outside this milestone.
The AI policy stores local recommendation records, not a reproducible archive of
all market data or an order/fill ledger.

## Test

```bash
go vet ./...
go test ./...
```

Automated tests use fake credentials, temporary journals, and transports; no
Alpaca or OpenAI connection is required. A manual `go run .` with local Paper
Trading credentials and `DECISION_POLICY=hold` verifies account/data/news access
without an OpenAI call. With `DECISION_POLICY=openai`, each eligible cycle makes at most one paid
generation attempt and writes a local journal record. Stop with Ctrl+C after
checking the first result if you do not want daily repeats. Neither mode submits orders.
Never commit the local `.env` or generated account/recommendation records.
