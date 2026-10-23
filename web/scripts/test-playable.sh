#!/usr/bin/env bash
set -euo pipefail

SUITE=${1:-all}
if [[ "$SUITE" == all ]]; then
  for suite in shop gentle ux api p1 p2 p4 transport notifications gear hud home content visuals rooms results recovery io quick quick-recovery economy; do
    bash "$0" "$suite"
  done
  exit 0
fi
if [[ "$SUITE" != shop && "$SUITE" != gentle && "$SUITE" != ux && "$SUITE" != api && "$SUITE" != p1 && "$SUITE" != p2 && "$SUITE" != p4 && "$SUITE" != transport && "$SUITE" != notifications && "$SUITE" != gear && "$SUITE" != hud && "$SUITE" != home && "$SUITE" != content && "$SUITE" != visuals && "$SUITE" != rooms && "$SUITE" != results && "$SUITE" != recovery && "$SUITE" != io && "$SUITE" != quick && "$SUITE" != quick-recovery && "$SUITE" != economy ]]; then
  printf '%s\n' "usage: $0 [all|shop|gentle|ux|api|p1|p2|p4|transport|notifications|gear|hud|home|content|visuals|rooms|results|recovery|io|quick|quick-recovery|economy]" >&2
  exit 2
fi

ROOT_DIR=$(cd "$(dirname "$0")/../.." && pwd)
SERVER_DIR="$ROOT_DIR/server"
WEB_DIR="$ROOT_DIR/web"
: "${TEST_DATABASE_URL:?TEST_DATABASE_URL must be set for isolated playable smoke}"
unset GOROOT
RUN_ID="$$_${RANDOM}"
SMOKE_DB="bombers_smoke_${RUN_ID}"
SMOKE_URL="${TEST_DATABASE_URL%/*}/${SMOKE_DB}"
GO_BIN=${GO_BIN:-$(command -v go)}
GOOSE_BIN=${GOOSE_BIN:-$(command -v goose)}
PSQL_BIN=${PSQL_BIN:-$(command -v psql)}
NODE_BIN=${NODE_BIN:-$(dirname "$(command -v node)")}
RUN_DIR=$(mktemp -d "${TMPDIR:-/tmp}/bombers-playable-smoke.XXXXXX")
GO_LOG="$RUN_DIR/go.log"
WEB_LOG="$RUN_DIR/web.log"
BOTS_LOG="$RUN_DIR/bots.log"
BOTS_APP="$RUN_DIR/bots"
BOTS_PORT=${PLAYABLE_BOTS_PORT:-18113}
BOTS_CONTROL_TOKEN=$(python3 -c 'import secrets; print(secrets.token_hex(32))')
BOTS_GAME_TOKEN=$(python3 -c 'import secrets; print(secrets.token_hex(32))')
GO_APP="$RUN_DIR/playable"
ARTIFACT_DIR="$WEB_DIR/test-results/playable-$RUN_ID"
GO_PORT=${PLAYABLE_GO_PORT:-18112}
WEB_PORT=${PLAYABLE_WEB_PORT:-4313}
BROWSER_PORT=$WEB_PORT
BUNDLED_WEB_ROOT=
mkdir -p "$ARTIFACT_DIR"
BOT_POOL_SIZE=24
BOT_CAPACITY=32
QUICK_FIRST_DELAY=5s
QUICK_FALLBACK_WAIT=20s
if [[ "$SUITE" == quick-recovery ]]; then
  BOT_POOL_SIZE=1
  BOT_CAPACITY=1
  QUICK_FIRST_DELAY=2s
  QUICK_FALLBACK_WAIT=20s
fi

stop_child() {
  local pid=$1
  kill -CONT "$pid" 2>/dev/null || true
  kill -TERM "$pid" 2>/dev/null || true
  for _ in {1..50}; do
    if ! kill -0 "$pid" 2>/dev/null; then
      wait "$pid" 2>/dev/null || true
      return 0
    fi
    sleep 0.1
  done
  printf '%s\n' "Smoke child $pid did not stop within five seconds; terminating it." >&2
  kill -KILL "$pid" 2>/dev/null || true
  wait "$pid" 2>/dev/null || true
  return 1
}

cleanup() {
  local result=$?
  trap - EXIT INT TERM
  if [[ -n "${BOTS_PID:-}" ]]; then stop_child "$BOTS_PID" || result=1; fi
  if [[ -n "${GO_PID:-}" ]]; then stop_child "$GO_PID" || result=1; fi
  if [[ -n "${WEB_PID:-}" ]]; then stop_child "$WEB_PID" || result=1; fi
  [[ -f "$GO_LOG" ]] && cp "$GO_LOG" "$ARTIFACT_DIR/server.log"
  [[ -f "$BOTS_LOG" ]] && cp "$BOTS_LOG" "$ARTIFACT_DIR/bots.log"
  [[ -f "$BOTS_APP" ]] && rm -f "$BOTS_APP"
  [[ -f "$WEB_LOG" ]] && cp "$WEB_LOG" "$ARTIFACT_DIR/vite.log"
  [[ -f "$GO_APP" ]] && rm -f "$GO_APP"
  if [[ "${DB_CREATED:-0}" == 1 ]]; then
    PGCONNECT_TIMEOUT=3 PGOPTIONS='-c statement_timeout=5000' "$PSQL_BIN" "$TEST_DATABASE_URL" -v ON_ERROR_STOP=1 -c "DROP DATABASE \"$SMOKE_DB\"" >/dev/null || result=1
  fi
  exit "$result"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

# Quick-play acceptance must exercise the same static/API wrapper as the
# distributed image, including internal bot routes; Vite alone misses it.
if [[ "$SUITE" == shop || "$SUITE" == gentle || "$SUITE" == ux || "$SUITE" == quick || "$SUITE" == quick-recovery || "$SUITE" == economy ]]; then
  (cd "$WEB_DIR" && "$NODE_BIN/npm" run build) >"$RUN_DIR/web-build.log" 2>&1
  BUNDLED_WEB_ROOT="$WEB_DIR/dist"
  BROWSER_PORT=$GO_PORT
fi

for port in "$GO_PORT" "$WEB_PORT" "$BOTS_PORT"; do
  if curl -s --max-time 1 -o /dev/null "http://127.0.0.1:$port/"; then
    printf '%s\n' "Smoke port $port is already occupied; refusing to reuse another service." >&2
    exit 1
  fi
done
"$PSQL_BIN" "$TEST_DATABASE_URL" -v ON_ERROR_STOP=1 -c "CREATE DATABASE \"$SMOKE_DB\"" >/dev/null
DB_CREATED=1
GOOSE_DBSTRING="$SMOKE_URL" "$GOOSE_BIN" -dir "$SERVER_DIR/db/migrations" postgres up >/dev/null
(
  cd "$SERVER_DIR"
  GOPROXY=${GOPROXY:-off} GOTOOLCHAIN=local "$GO_BIN" build -o "$GO_APP" ./cmd/playable
  GOPROXY=${GOPROXY:-off} GOTOOLCHAIN=local "$GO_BIN" build -o "$BOTS_APP" ./cmd/bots
)

(
  cd "$SERVER_DIR"
  exec env DATABASE_URL="$SMOKE_URL" BOMBERS_PLAYABLE_ADDR="127.0.0.1:$GO_PORT" BOMBERS_WEB_ROOT="$BUNDLED_WEB_ROOT" BOMBERS_TEST_WORLD_SEED=1 \
    BOMBERS_BOTS_URL="http://127.0.0.1:$BOTS_PORT" BOMBERS_BOTS_CONTROL_TOKEN="$BOTS_CONTROL_TOKEN" BOMBERS_BOTS_GAME_TOKEN="$BOTS_GAME_TOKEN" \
    BOMBERS_BOT_POOL_SIZE="$BOT_POOL_SIZE" BOMBERS_QUICK_FIRST_BOT_DELAY="$QUICK_FIRST_DELAY" BOMBERS_QUICK_NEXT_BOT_INTERVAL=5s BOMBERS_QUICK_FALLBACK_WAIT="$QUICK_FALLBACK_WAIT" "$GO_APP" >"$GO_LOG" 2>&1
) & GO_PID=$!
(
  cd "$SERVER_DIR"
  exec env -u DATABASE_URL -u TEST_DATABASE_URL BOMBERS_BOTS_LISTEN_ADDR="127.0.0.1:$BOTS_PORT" BOMBERS_GAME_BASE_URL="http://127.0.0.1:$GO_PORT" \
    BOMBERS_BOTS_CONTROL_TOKEN="$BOTS_CONTROL_TOKEN" BOMBERS_BOTS_GAME_TOKEN="$BOTS_GAME_TOKEN" BOMBERS_BOTS_CAPACITY="$BOT_CAPACITY" "$BOTS_APP" >"$BOTS_LOG" 2>&1
) & BOTS_PID=$!
(
  cd "$WEB_DIR"
  exec env BOMBERS_API_ORIGIN="http://127.0.0.1:$GO_PORT" "$NODE_BIN/node" "$WEB_DIR/node_modules/vite/bin/vite.js" --host 127.0.0.1 --port "$WEB_PORT" --strictPort >"$WEB_LOG" 2>&1
) & WEB_PID=$!

wait_ready() {
  local child_pid=$1 service_url=$2 service_log=$3
  for _ in {1..60}; do
    if ! kill -0 "$child_pid" 2>/dev/null; then break; fi
    if curl -fsS "$service_url" >/dev/null 2>&1; then return 0; fi
    sleep 0.25
  done
  sed -n '1,120p' "$service_log" >&2
  return 1
}
wait_ready "$GO_PID" "http://127.0.0.1:$GO_PORT/healthz" "$GO_LOG"
wait_ready "$BOTS_PID" "http://127.0.0.1:$BOTS_PORT/healthz" "$BOTS_LOG"
wait_ready "$WEB_PID" "http://127.0.0.1:$WEB_PORT/" "$WEB_LOG"
printf '%s\n' "Smoke report: $ARTIFACT_DIR/results.json"
(
  cd "$WEB_DIR"
  exec env PLAYABLE_SUITE="$SUITE" PLAYABLE_BASE_URL="http://127.0.0.1:$BROWSER_PORT" PLAYABLE_BUNDLED_WEB_ROOT="$BUNDLED_WEB_ROOT" PLAYABLE_GO_PID="$GO_PID" PLAYABLE_BOTS_PID="$BOTS_PID" PLAYABLE_SQL_URL="$SMOKE_URL" PLAYABLE_PSQL_BIN="$PSQL_BIN" \
    PLAYABLE_GO_BINARY="$GO_APP" PLAYABLE_BOTS_BINARY="$BOTS_APP" PLAYABLE_BOTS_ADDR="127.0.0.1:$BOTS_PORT" PLAYABLE_GAME_ORIGIN="http://127.0.0.1:$GO_PORT" \
    PLAYABLE_BOTS_CONTROL_TOKEN="$BOTS_CONTROL_TOKEN" PLAYABLE_BOTS_GAME_TOKEN="$BOTS_GAME_TOKEN" \
    PLAYABLE_RESULT_DIR="$ARTIFACT_DIR/artifacts" PLAYABLE_REPORT_FILE="$ARTIFACT_DIR/results.json" \
    "$NODE_BIN/npm" exec -- playwright test --config tests/playable/playwright.config.ts
)
