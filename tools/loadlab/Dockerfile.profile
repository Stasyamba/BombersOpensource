ARG BASE_IMAGE=bombers-load-20260915-app:latest
FROM golang:1.26.8-alpine@sha256:ce864e7223ac17b1775e6fd0b4c0db580c2eb50e7953a427916379e4b92a1628 AS profiler
ENV GOTOOLCHAIN=local CGO_ENABLED=0
WORKDIR /build/server
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
RUN go build -trimpath -tags=loadprofile -o /out/playable ./cmd/playable

FROM ${BASE_IMAGE}
COPY --from=profiler /out/playable /usr/local/bin/playable
