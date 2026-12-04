FROM golang:1.26.1-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
COPY internal/ ./internal/
RUN CGO_ENABLED=0 go build -trimpath -o /out/tradingbot . \
    && mkdir -p /out/journal

FROM build AS test-build
RUN CGO_ENABLED=0 go test -c -o /out/container.test ./internal/recommendation

FROM debian:bookworm-slim AS runtime
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
WORKDIR /app
COPY --from=build --chown=10001:10001 /out/journal/ /app/.tradingbot-recommendations/
COPY --from=build /out/tradingbot /usr/local/bin/tradingbot
USER 10001:10001
ENTRYPOINT ["/usr/local/bin/tradingbot"]

FROM runtime AS container-test
COPY --from=test-build /out/container.test /usr/local/bin/container.test
ENTRYPOINT ["/usr/local/bin/container.test"]

FROM runtime AS final
