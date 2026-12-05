# Trading bot v1

The bot runs read-only analysis of one US stock with Alpaca Paper Trading. It collects account and market data immediately at startup, then waits one collection interval after each attempt. Closed markets still produce factual reports. Paid AI reviews require explicit opt-in. A directional recommendation can produce a dry-run preview. There is no order-submission interface.

## Local setup

Copy `.env.example` to `.env`, set the Alpaca paper credentials and stock symbol, and run `docker compose up --build` or `go run .`. Both commands contact Alpaca. Existing environment variables take precedence over the local file. Keep credentials and the data volume private.

| Setting | Default | Purpose |
|---|---|---|
| `COLLECTION_INTERVAL` | `1h` | Elapsed wait after each collection attempt |
| `AI_REVIEW_INTERVAL` | `6h` | Earliest time between review windows, evaluated on collection |
| `NEWS_FEED_DELAY` | `15m` | Delay applied to the news cutoff. Use `0s` for real-time news access |
| `NOTE_MAX_REVIEW_INTERVAL` | `168h` | Maximum time before an active note is due for review |
| `DECISION_POLICY` | `hold` | Local reports only. Use `openai` with `OPENAI_API_KEY` to enable paid reviews |
| `OPENAI_MONTHLY_BUDGET_USD` | `3` | Shared UTC calendar-month ceiling for this data volume |
| `OPENAI_CYCLE_BUDGET_USD` | `0.05` | Maximum AI reservation for one review cycle |

The first review window opens one review interval after initial collection. Restarts retain the review schedule. An empty review costs nothing. A local cycle records the last successful AI assessment separately from the latest observations.

Operational logs go to stderr. The latest private report is `.tradingbot-recommendations/latest-report.json` in the working directory. The same directory holds the news checkpoint, pending stories, active notes, and per-account recommendation journals. Use one writer per persistent volume. Retain or back up the whole directory to preserve pending work and spending history. The state belongs to one symbol.

## K3s and Grafana

The [K3s manifests](../deploy/k3s) provide a one-replica Recreate Deployment, persistent volume claim, internal metrics Service, ServiceMonitor, and Grafana dashboard ConfigMap. The container runs as UID 10001. The storage class must support the pod's filesystem group and file locking.

1. Build the image for your nodes and import it into K3s on each eligible node, or publish it in your registry and set the Deployment image. For a single node with Docker and K3s on the same host:

   ```sh
   docker build -t tradingbot:v1 .
   docker save tradingbot:v1 | sudo k3s ctr images import -
   ```

2. Choose a namespace watched by Prometheus and the Grafana dashboard sidecar. Match the ServiceMonitor's `release` label to your Prometheus selector and the dashboard label to your sidecar configuration. Ensure Alloy's pod log discovery includes the bot namespace. Use a dedicated environment file with the required settings or provision the `tradingbot-env` Secret with your existing secret manager.

   ```sh
   kubectl -n monitoring create secret generic tradingbot-env --from-env-file=.env
   kubectl -n monitoring apply -k deploy/k3s
   kubectl -n monitoring rollout status deployment/tradingbot
   ```

3. Open **Trading bot** in Grafana and choose the Prometheus and Loki data sources. Verify the market refresh timestamp advances after a successful cycle and that the news check outcome is visible. In Loki, query the pod logs, for example `{namespace="monitoring",container="bot"} | json` if Alloy supplies those labels. The dashboard log panel expects `pod` and `container` labels. Adjust its selector if your Alloy configuration uses different names. Filter by `cycle_id` to correlate outcomes. Alert notifications are deferred. Full reports and holdings stay on the PVC.

## Verification

Run `go vet ./...` and `go test -count=1 ./...` from the repository root. Tests use fake transports and temporary data directories. Render deployment resources offline with `kubectl kustomize deploy/k3s`. To smoke-test a deployed instance, start in hold mode, inspect the private report and Grafana metrics, then restart the pod and confirm the checkpoint and queue survived. A live smoke test requires your K3s cluster and Alpaca access.

See [component behavior](components.md) and [ADR 0001](adr/0001-k3s-analysis-and-news-review.md).

## Starting the next development session

Start with [the v1 decisions](adr/0001-k3s-analysis-and-news-review.md) and [the data flow](components.md). At the repository root, `service.go` coordinates a cycle, `collection.go` advances the news checkpoint, `review.go` runs scheduled reviews, and `state.go` persists the queue and notes. Provider adapters, analysis and preview rules, and AI request and journal validation live under `internal/`.

The bot already writes a private JSON report and exposes operational status in Grafana. A human-readable portfolio and analysis view was discussed. Before building it, decide who may see balances and holdings. Alertmanager notifications are deferred.
