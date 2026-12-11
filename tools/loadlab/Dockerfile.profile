ARG BASE_IMAGE=bombers-load-20260915-app:latest
FROM golang:1.26.12-alpine@sha256:d8fb4fff81351d1107e8cf6e1e542e556dcb78bb55e70631c65813e4a4e685dd AS profiler
ENV GOTOOLCHAIN=local CGO_ENABLED=0
WORKDIR /build/server
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
RUN go build -trimpath -tags=loadprofile -o /out/playable ./cmd/playable

FROM ${BASE_IMAGE}
COPY --from=profiler /out/playable /usr/local/bin/playable
