FROM node:22.20.0-alpine@sha256:dbcedd8aeab47fbc0f4dd4bffa55b7c3c729a707875968d467aaaea42d6225af AS web
ARG BOMBERS_BUILD_VERSION=development
ARG BOMBERS_AUDIO_SET=legacy
ARG BOMBERS_PLATFORM=web
ARG BOMBERS_AUTH_PROVIDER
ARG BOMBERS_PAYMENTS_PROVIDER
ENV VITE_BUILD_VERSION=$BOMBERS_BUILD_VERSION VITE_BOMBERS_AUDIO_SET=$BOMBERS_AUDIO_SET
WORKDIR /build/web
COPY web/package.json web/package-lock.json ./
RUN --mount=type=secret,id=npm_ca \
    if [ -s /run/secrets/npm_ca ]; then export NODE_EXTRA_CA_CERTS=/run/secrets/npm_ca; fi; \
    npm ci --no-audit --no-fund
COPY web/ ./
COPY audio/ /build/audio/
COPY tools/audio/validate-build.* /build/tools/audio/
COPY tests/fixtures/ /build/tests/fixtures/
RUN npm run build

FROM golang:1.26.12-alpine@sha256:d8fb4fff81351d1107e8cf6e1e542e556dcb78bb55e70631c65813e4a4e685dd AS server
ARG BOMBERS_BUILD_VERSION=development
ARG BOMBERS_GO_PROXY=https://proxy.golang.org,direct
ENV GOTOOLCHAIN=local CGO_ENABLED=0 GOPROXY=$BOMBERS_GO_PROXY
WORKDIR /build/server
COPY server/go.mod server/go.sum ./
RUN --mount=type=secret,id=npm_ca \
    if [ -s /run/secrets/npm_ca ]; then cat /etc/ssl/certs/ca-certificates.crt /run/secrets/npm_ca > /tmp/build-ca.pem; export SSL_CERT_FILE=/tmp/build-ca.pem; fi; \
    go mod download && go mod verify && rm -f /tmp/build-ca.pem
COPY server/ ./
RUN go build -trimpath -ldflags="-X main.buildVersion=${BOMBERS_BUILD_VERSION}" -o /out/playable ./cmd/playable
RUN go build -trimpath -o /out/bots ./cmd/bots
RUN go build -trimpath -o /out/offline-activate ./cmd/offline-activate
RUN --mount=type=secret,id=npm_ca \
    if [ -s /run/secrets/npm_ca ]; then cat /etc/ssl/certs/ca-certificates.crt /run/secrets/npm_ca > /tmp/build-ca.pem; export SSL_CERT_FILE=/tmp/build-ca.pem; fi; \
    GOBIN=/out go install -tags='no_clickhouse no_libsql no_mssql no_mysql no_sqlite3 no_vertica no_ydb' github.com/pressly/goose/v3/cmd/goose@v3.27.3 && rm -f /tmp/build-ca.pem

FROM alpine:3.23@sha256:fd791d74b68913cbb027c6546007b3f0d3bc45125f797758156952bc2d6daf40
WORKDIR /app
RUN addgroup -S bombers && adduser -S -G bombers bombers \
    && mkdir -p /app/telemetry && chown bombers:bombers /app/telemetry
COPY --from=server /out/playable /out/bots /out/offline-activate /out/goose /usr/local/bin/
COPY --from=server /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=web /build/web/dist ./web
COPY content/ ./content/
COPY server/db/migrations/ ./migrations/
COPY deploy/entrypoint.sh /usr/local/bin/bombers-entrypoint
USER bombers
ENV BOMBERS_CONTENT_ROOT=/app BOMBERS_WEB_ROOT=/app/web BOMBERS_PLAYABLE_ADDR=0.0.0.0:18102
EXPOSE 18102
HEALTHCHECK --interval=2s --timeout=2s --start-period=15s --retries=15 CMD wget -q -O /dev/null http://127.0.0.1:18102/healthz || exit 1
ENTRYPOINT ["/usr/local/bin/bombers-entrypoint"]
