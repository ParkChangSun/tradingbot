# Guidance for coding agents

This Go project is an analysis-only US stock trading bot. Read [the project guide](docs/README.md) and the relevant code and tests before changing behavior.

- Keep Alpaca Paper Trading as the default and do not add order submission or enable live trading without explicit authorization. A planner preview is not permission to trade.
- Never expose credentials or log a full configuration. Use fake credentials, fake transports, and temporary journals in tests; keep `.env` and generated journals out of version control.
- Keep analysis and risk checks independent of external API adapters. Preserve cancellation, bounded responses, error reporting, and the journal's validation when changing integrations.
- Make focused changes; do not invent trading rules or treat future project goals as implemented features. Update relevant documentation when behavior or configuration changes.
- Format changed Go files with `gofmt`. Run `go vet ./...` and `go test ./...` from the repository root for Go changes; report failures or skipped checks. Tests must not require real API access.
