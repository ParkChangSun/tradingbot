# Run the analysis service with Docker

Docker packages the existing analysis-only application. Order submission remains
unavailable. Server deployment, a full daily-cycle observation, and server reboot
recovery still require verification on the chosen server.

## Build and configure

Install Docker Engine and the Docker Compose plugin. Run commands from the
repository root. Compose is optional; an equivalent Docker command is below.

```bash
docker compose build
```

If you do not already have `.env`, copy `.env.example` to `.env`. Set your Alpaca
Paper Trading credentials and `TRADING_SYMBOL` in that ignored file. Keep
`DECISION_POLICY=hold` for the first check. Do not overwrite an existing `.env`.
Compose explicitly passes `.env` values as process environment variables; the
file is not mounted or copied into the image. Only Go build inputs enter the
build context. Do not print resolved Compose configuration containing credentials;
use `docker compose config --quiet` for validation.

The image runs as UID/GID `10001:10001`, includes HTTPS certificates, and starts
the binary directly so it receives SIGTERM. Market timezone data is already
embedded in the application. The named volume `tradingbot-journals` is mounted
at `/app/.tradingbot-recommendations`, matching the existing relative journal
path. A fresh volume inherits the image directory's ownership. An existing
volume must have ownership compatible with UID/GID 10001.

## First real check

Stop any existing bot using the same journal before starting this instance.
If you want existing history, follow the migration procedure below first.

```bash
docker compose config --quiet
docker compose up -d
docker compose logs -f bot
```

Confirm account, market-history, and news stages, `analysis cycle completed`,
`execution=disabled`, and `analysis waiting` with its next-run timestamp. Then
stop the service after the first cycle:

```bash
docker compose stop
docker compose logs --tail 20 bot
```

Expect `analysis service stopped`. A running container alone does not prove a
successful analysis. API/access failures are logged and the application waits
24 hours after the attempt; Docker does not restart it for these cycle failures.
Fix the cause and start again when ready. Every startup runs another cycle
immediately, including after a crash.

Hold mode performs real Alpaca reads but does not call OpenAI or create journal
records. To verify AI generation and journal creation, explicitly select
`DECISION_POLICY=openai` and supply the OpenAI settings described in the README.
Each eligible startup can incur a new per-cycle charge. Recreate the container
after changing environment settings; `docker compose restart` does not reload
them. Stop after the first result if only performing a check. This optional
paid check is separate from automated verification.

## Routine operation

```bash
# Start or apply an environment/configuration change.
docker compose up -d
# View recent output (may contain account/recommendation data).
docker compose logs --tail 100 bot
# Build and replace the container after a source update; retain the volume.
docker compose up -d --build
# Stop and remove containers while retaining journals.
docker compose down
```

The restart policy is `unless-stopped`: unexpected process exits trigger a
restart, while an intentional stop stays stopped. Server recovery also depends
on Docker starting at boot and must be tested on the target server. Logs rotate
at 10 MB per file with three files retained; this is not a permanent log archive.
There is no analysis-success health check or external alerting in this milestone.
Run only one bot per journal. Do not scale the service.

Do not use `docker compose down -v` or delete `tradingbot-journals` when you want
to retain history. Container replacement preserves the volume; volume deletion
does not. See Docker's [restart policy documentation](https://docs.docker.com/engine/containers/start-containers-automatically/)
and [volume documentation](https://docs.docker.com/engine/storage/volumes/).

## Preserve existing history

This is an optional, explicit migration; starting Compose does not automatically
import local history. Stop the old bot and the Compose service first. Keep the
original `.tradingbot-recommendations` directory until application-level reading
has been verified. Back it up outside the repository before copying.

The following command imports the default local journal into an **empty** volume,
refuses to overwrite existing volume contents, and sets ownership for the runtime
user. It uses root only for the one-time storage preparation. The application
continues to run as UID 10001. Replace the source path if your old journal lives
elsewhere. Docker must be running on the machine holding that source directory.

```bash
docker compose stop
docker volume create tradingbot-journals
docker run --rm --user 0:0 --entrypoint /bin/sh \
  --mount "type=bind,src=$(pwd)/.tradingbot-recommendations,dst=/source,readonly" \
  --mount type=volume,src=tradingbot-journals,dst=/app/.tradingbot-recommendations \
  tradingbot:local -ec '
    target=/app/.tradingbot-recommendations
    test -z "$(ls -A "$target")"
    cp -a /source/. "$target/"
    chown -R 10001:10001 "$target"
    chmod 700 "$target"
  '
```

A hold-mode check does not load AI history. During the optional AI check, confirm
that the newly saved record references the expected previous validated
recommendation for the same account and symbol. If journal parsing or permissions
fail, keep the original backup, stop the container, and correct the migration
before continuing. Do not erase malformed records merely to make startup pass.

## Back up and restore

Stop the service before taking a consistent backup. Use an absolute destination
outside the repository; backups contain account data. This example creates a
new file with restrictive host permissions and refuses to overwrite an old one:

```bash
docker compose stop
(umask 077; set -C
 docker run --rm --network none --entrypoint /bin/tar \
   --mount type=volume,src=tradingbot-journals,dst=/app/.tradingbot-recommendations,readonly \
   tradingbot:local -C /app/.tradingbot-recommendations -cf - . \
   > /absolute/backup/location/journals.tar)
```

Check that the command succeeded and the archive can be listed with
`tar -tf /absolute/backup/location/journals.tar` before relying on it.
To restore, stop all writers and extract a trusted backup into a new staging
directory outside the repository. Use that directory as `/source` in the import
command above and an empty destination volume. The import applies the correct
ownership. Keep the previous volume or backup until application-level validation
succeeds. Restart the service when ready.

## Plain Docker alternative

After `docker compose down` (without `-v`), reuse the same image and volume:

```bash
docker run -d --name tradingbot --env-file .env \
  --restart unless-stopped --stop-timeout 30 \
  --log-opt max-size=10m --log-opt max-file=3 \
  --mount type=volume,src=tradingbot-journals,dst=/app/.tradingbot-recommendations \
  tradingbot:local
```

Use `docker logs -f tradingbot` and `docker stop tradingbot`. Remove that stopped
container before switching back to Compose. Never run both against the journal.

## Automated container checks

```bash
go vet ./...
go test ./...
sh scripts/check-container.sh
```

The script builds the application and a separate test image, uses fake credentials
with networking disabled, and removes only its uniquely named containers and
volume. It checks non-root execution, HTTPS certificate presence, missing-config
failure, real journal save/read across container replacement, read-only journal
failure, analysis failure followed by a wait, automatic process restart, and clean
SIGTERM shutdown while waiting. Existing unit tests cover cancellation during a
cycle and scheduling without waiting a day. The test binary is absent from the
production image. No real `.env` or existing journals are used by this script.

A successful local check does not verify Alpaca permissions, OpenAI generation,
a real 24-hour interval, or host reboot recovery. Record those results separately
when performing the manual check and subsequent server deployment.
