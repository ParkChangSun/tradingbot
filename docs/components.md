# Components and data flow

## Collection

The collector reads clock, account, positions, and open orders each cycle. A trading-blocked account stops market analysis. Daily history contains 20 split-adjusted IEX bars in USD ending before today's New York date. Hourly history contains up to eight completed IEX bars from the last 14 days. The bot preserves provider timestamps and volume and uses the trading calendar for session boundaries, including early closes. An hour spanning the market open or close has a mixed-session label. Missing bars are never synthesized.

## News and reporting

The first lookup covers the 24 hours ending at the configured feed cutoff. Subsequent lookups start at the last covered cutoff. SDK pagination, bounded daily windows, and splitting dense windows keep a single request bounded. The collector validates identity, URL, symbol, and timestamps before recording a window. Repeated IDs at inclusive boundaries are ignored unless their update time advances. A failed window is retried. A news outage still produces a local report when market and account data are available.

The private cycle state contains the newest version of each collected story, pending status, exclusion reasons, active notes, and the next review time. Atomic replacement and an exclusive writer lock protect restart state. Original source IDs, summaries and links remain available locally. Disk use grows with collected stories and journal records.

## AI and spending

A single structured review call groups the supplied articles by event, ranks material changes and produces a recommendation. It can update or retire active notes. New substantive notes require source IDs and a supporting excerpt checked against the article. Due notes are supplied first. The program constrains each review time to the configured maximum. Items omitted for size remain eligible for later windows. Failed reviews leave articles pending. The report can show recent unranked articles. After an invalid structured review with known usage the bot may request an unranked assessment within the remaining allowance.

The program bounds the serialized AI request conservatively. A batch removes whole articles before discarding their summaries, keeps the account and market snapshot, and trims background notes as necessary. A single item that cannot fit causes deferral. Each HTTP attempt requires a persisted reservation. UTC monthly accounting includes reservations with unknown usage and uses the recorded uncached cost bound once usage is known. The stored rate table applies to the approved model and service tier. Journal validation runs when loading historical records. The monthly limit applies to the bot using this volume.

## Dry-run previews

For buy or sell intent, the planner refreshes account state and obtains a quote before calculating a whole-share preview. Defaults are long-only, cash-funded, no open orders, 10% maximum position weight, 80% maximum invested weight, and 2% maximum order weight. Stale or missing quotes block planning. Holds require no refreshed quote. Portfolio data and the resulting plan stay in the private report.

## Monitoring

The process serves Prometheus text metrics at `/metrics` on port 9090. Metrics expose timestamps, bounded outcome labels, pending count and age inputs, and monthly spend and ceiling. The dashboard derives ages using Prometheus time. A zero timestamp means an operation has not yet succeeded. Application logs use JSON. The Kubernetes Service is internal to the cluster.
