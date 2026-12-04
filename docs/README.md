# Trading bot project guide

This service performs read-only analysis of one US stock symbol using Alpaca Paper Trading account data, market data, and news. It starts a cycle immediately and waits 24 hours after each completed attempt, including failures. The schedule is elapsed time, not an exchange calendar; a restart starts another cycle. SIGINT and SIGTERM cancel the active cycle or wait.

The default decision policy always holds. An optional paid OpenAI policy generates recommendations. Directional decisions can produce a dry-run order preview, but the application has no order-submission interface. Server deployment, order execution, and a dashboard are future work, not current capabilities.

## Running and configuration

Use the Go version in `go.mod`. Copy `.env.example` to `.env` and supply Alpaca Paper Trading credentials and `TRADING_SYMBOL`; then run `go run .`. Existing process environment variables take precedence over `.env`. The symbol is trimmed and uppercased. Never commit credentials or generated journals.

`DECISION_POLICY` defaults to `hold`. Set it to `openai` and configure `OPENAI_API_KEY` to opt into paid recommendations. The example lists the approved model, per-cycle budget, and configurable preview limits. A fresh budget applies to every cycle; there is no daily or monthly cap. Recommendations and their input are saved under `.tradingbot-recommendations` in the working directory. Run only one process per journal.

`docker compose up --build` runs the service with `.env` and a named volume for journals. The container is configured to restart unless stopped. The process logs stages and errors to stderr and writes a cycle summary and JSON report to stdout. A running process does not guarantee successful cycles.

## Structure

- Root `main.go`, `config.go`, `environment.go`, `scheduler.go`, and `report.go` wire dependencies, validate configuration, schedule cycles, and print reports.
- `internal/analysis` defines the broker, market data, and decision boundaries; collects and validates snapshots; and produces guarded order previews.
- `internal/alpaca` implements read-only Paper Trading account access and market data/news access through the Alpaca SDK. Its transport handles cancellation, explicit credentials, and bounded response bodies.
- `internal/recommendation` implements the OpenAI policy, structured recommendation validation, spending bounds, and local journal. News is untrusted input, not instructions.
- Tests alongside the code use fakes and temporary files; see [components](components.md) for cycle details and limits.

Run `go vet ./...` and `go test ./...` for verification. Automated tests do not need Alpaca or OpenAI credentials or connections. A manual `go run .` makes real network requests, and OpenAI mode incurs charges.
