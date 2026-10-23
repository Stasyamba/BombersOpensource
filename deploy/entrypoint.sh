#!/bin/sh
set -eu
if [ -z "${DATABASE_URL:-}" ]; then
  : "${POSTGRES_PASSWORD:?POSTGRES_PASSWORD is required for the managed database}"
  DATABASE_URL="postgres://bombers:${POSTGRES_PASSWORD}@db:5432/bombers?sslmode=disable"
  export DATABASE_URL
fi
export GOOSE_DBSTRING="$DATABASE_URL"
goose -dir /app/migrations postgres up
if [ "${1:-}" = "schema-only" ]; then exit 0; fi
exec playable
