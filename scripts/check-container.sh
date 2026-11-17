#!/bin/sh
# No credentials or external API access. Only uniquely named test resources are removed.
set -eu
image=${1:-tradingbot:local}
test_image=tradingbot:container-test
name="tradingbot-check-$$"
volume="$name-journal"
cleanup() {
  result=$?
  trap - EXIT
  if docker container inspect "$name" >/dev/null 2>&1; then
    docker rm -f "$name" >/dev/null || result=1
  fi
  if docker volume inspect "$volume" >/dev/null 2>&1; then
    docker volume rm "$volume" >/dev/null || result=1
  fi
  exit "$result"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

docker build -t "$image" .
docker build --target container-test -t "$test_image" .
[ "$(docker image inspect -f '{{.Config.User}}' "$image")" = '10001:10001' ]
docker run --rm --network none --entrypoint /bin/sh "$image" -c \
  'test ! -e /app/.env && test ! -e /src && test -s /etc/ssl/certs/ca-certificates.crt'
docker volume create "$volume" >/dev/null
for mode in write read readonly; do
  mount="type=volume,src=$volume,dst=/app/.tradingbot-recommendations"
  if [ "$mode" = readonly ]; then mount="$mount,readonly"; fi
  docker run --rm --network none --mount "$mount" \
    -e "CONTAINER_JOURNAL_CHECK=$mode" "$test_image" -test.run '^TestContainerJournal$' -test.v
done

# Missing configuration must exit rather than appearing healthy.
if docker run --name "$name" --network none "$image"; then
  echo 'Missing configuration unexpectedly succeeded' >&2; exit 1
fi
docker logs "$name" 2>&1 | grep -q 'invalid configuration'
[ "$(docker inspect -f '{{.State.ExitCode}}' "$name")" = 1 ]
docker rm "$name" >/dev/null

# Network isolation forces an analysis failure; the service must log it and wait.
docker run -d --name "$name" --network none --restart unless-stopped \
  -e APCA_API_KEY_ID=fake -e APCA_API_SECRET_KEY=fake -e TRADING_SYMBOL=AAPL \
  -e DECISION_POLICY=hold "$image" >/dev/null
wait_log() {
  count=0
  until docker logs "$name" 2>&1 | grep -q "$1"; do
    count=$((count + 1))
    if [ "$count" -ge 40 ]; then docker logs "$name"; exit 1; fi
    sleep 1
  done
}
wait_log 'analysis cycle failed'
wait_log 'analysis waiting'
[ "$(docker inspect -f '{{.RestartCount}}' "$name")" = 0 ]
# Allow Docker's successful-start monitoring interval to elapse.
sleep 11
# Trigger the Go fatal-signal handler inside the container; Docker stop/kill
# would be an operator stop. SIGKILL from the same PID namespace is ignored by PID 1.
docker exec "$name" /bin/sh -c 'kill -ABRT 1' || true
count=0
until [ "$(docker inspect -f '{{.RestartCount}}' "$name")" -gt 0 ]; do
  count=$((count + 1))
  [ "$count" -lt 30 ] || exit 1
  sleep 1
done
sleep 2
docker stop --timeout 30 "$name" >/dev/null
[ "$(docker inspect -f '{{.State.ExitCode}}' "$name")" = 0 ]
docker logs "$name" 2>&1 | grep -q 'analysis service stopped'
echo 'Container checks passed'
