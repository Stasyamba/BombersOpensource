#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR=$(cd "$(dirname "$0")/../.." && pwd)
SUITE=${1:-all}
if [[ $# != 0 ]]; then shift; fi
PREBUILT_DIR=
if [[ $# == 2 && "$1" == --build-dir ]]; then
  PREBUILT_DIR=$(cd -- "$2" && pwd)
elif [[ $# != 0 ]]; then
  printf '%s\n' "Usage: $0 [all|SUITE] [--build-dir DIR]" >&2
  exit 2
fi

SUITE_MODE=$(python3 - "$ROOT_DIR/web/tests/playable/suites.json" "$SUITE" <<'PYTHON'
import json
from pathlib import Path
import sys

suites = json.loads(Path(sys.argv[1]).read_text())
modes = {name: suite['mode'] for name, suite in suites.items() if 'mode' in suite}
name = sys.argv[2]
if name == 'all':
    print('\n'.join(modes))
elif name in modes:
    print(modes[name])
else:
    print(f"Unknown playable suite {name!r}. Choose from: all, " + ', '.join(modes), file=sys.stderr)
    sys.exit(2)
PYTHON
)
if [[ "$SUITE" == all ]]; then
  while IFS= read -r suite; do
    bash "$0" "$suite" "$@"
  done <<< "$SUITE_MODE"
  exit 0
fi

SERVER_DIR="$ROOT_DIR/server"
WEB_DIR="$ROOT_DIR/web"
: "${TEST_DATABASE_URL:?TEST_DATABASE_URL must be set for isolated playable smoke}"
unset GOROOT
RUN_ID="$$_${RANDOM}"
SMOKE_DB="bombers_smoke_${RUN_ID}"
SMOKE_URL=$(SMOKE_DB="$SMOKE_DB" python3 - <<'URL'
import os
from urllib.parse import urlsplit
url = urlsplit(os.environ['TEST_DATABASE_URL'])
print(url._replace(path='/' + os.environ['SMOKE_DB']).geturl())
URL
)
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
ACTIVATE_APP="$RUN_DIR/offline-activate"
ARTIFACT_DIR="$WEB_DIR/test-results/playable-$RUN_ID"
GO_PORT=${PLAYABLE_GO_PORT:-18112}
WEB_PORT=${PLAYABLE_WEB_PORT:-4313}
BROWSER_PORT=$WEB_PORT
BUNDLED_WEB_ROOT=
mkdir -p "$ARTIFACT_DIR"
BOT_CAPACITY=32
QUICK_FIRST_DELAY=5s
QUICK_FALLBACK_WAIT=20s
if [[ "$SUITE" == quick-recovery ]]; then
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
  if [[ "$result" != 0 && -n "${STARTUP_STAGE:-}" ]]; then
    printf 'Playable startup failure: %s\n' "$STARTUP_STAGE" >&2
  fi
  if [[ -n "${BOTS_PID:-}" ]]; then stop_child "$BOTS_PID" || result=1; fi
  if [[ -n "${GO_PID:-}" ]]; then stop_child "$GO_PID" || result=1; fi
  if [[ -n "${WEB_PID:-}" ]]; then stop_child "$WEB_PID" || result=1; fi
  [[ -f "$GO_LOG" ]] && cp "$GO_LOG" "$ARTIFACT_DIR/server.log"
  [[ -f "$BOTS_LOG" ]] && cp "$BOTS_LOG" "$ARTIFACT_DIR/bots.log"
  [[ -f "$WEB_LOG" ]] && cp "$WEB_LOG" "$ARTIFACT_DIR/vite.log"
  rm -f "$RUN_DIR/bots" "$RUN_DIR/playable" "$RUN_DIR/offline-activate"
  if [[ "${DB_CREATED:-0}" == 1 ]]; then
    PGCONNECT_TIMEOUT=3 PGOPTIONS='-c statement_timeout=5000' "$PSQL_BIN" "$TEST_DATABASE_URL" -v ON_ERROR_STOP=1 -c "DROP DATABASE \"$SMOKE_DB\"" >/dev/null || result=1
  fi
  exit "$result"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
STARTUP_STAGE=setup

if [[ -n "$PREBUILT_DIR" ]]; then
  for binary in bots playable offline-activate; do
    [[ -x "$PREBUILT_DIR/$binary" ]] || {
      printf '%s\n' "Missing playable binary $PREBUILT_DIR/$binary" >&2
      exit 1
    }
    # Restart scenarios expect executable paths owned by the individual suite.
    ln -s "$PREBUILT_DIR/$binary" "$RUN_DIR/$binary"
  done
fi

# Bundled suites use the same static/API wrapper as the distributed image.
if [[ "$SUITE_MODE" == bundled ]]; then
  if [[ -n "$PREBUILT_DIR" ]]; then
    BUNDLED_WEB_ROOT="$PREBUILT_DIR/web"
  else
    STARTUP_STAGE=web-build
    (cd "$WEB_DIR" && "$NODE_BIN/npm" run build) >"$RUN_DIR/web-build.log" 2>&1
    BUNDLED_WEB_ROOT="$WEB_DIR/dist"
  fi
  [[ -f "$BUNDLED_WEB_ROOT/index.html" ]] || {
    printf '%s\n' "Missing bundled application in $BUNDLED_WEB_ROOT" >&2
    exit 1
  }
  BROWSER_PORT=$GO_PORT
fi

STARTUP_STAGE=check-loopback-ports
for port in "$GO_PORT" "$WEB_PORT" "$BOTS_PORT"; do
  if curl -s --max-time 1 -o /dev/null "http://127.0.0.1:$port/"; then
    printf '%s\n' "Smoke port $port is already occupied; refusing to reuse another service." >&2
    exit 1
  fi
done
STARTUP_STAGE=create-database
"$PSQL_BIN" "$TEST_DATABASE_URL" -v ON_ERROR_STOP=1 -c "CREATE DATABASE \"$SMOKE_DB\"" >/dev/null
DB_CREATED=1
STARTUP_STAGE=migrate-database
GOOSE_DBSTRING="$SMOKE_URL" "$GOOSE_BIN" -dir "$SERVER_DIR/db/migrations" postgres up >/dev/null
if [[ -z "$PREBUILT_DIR" ]]; then
  STARTUP_STAGE=build-go-binaries
  (
    cd "$SERVER_DIR"
    GOPROXY=${GOPROXY:-off} GOTOOLCHAIN=local "$GO_BIN" build -o "$RUN_DIR/" \
      ./cmd/playable ./cmd/bots ./cmd/offline-activate
  )
fi
STARTUP_STAGE=offline-activation
DATABASE_URL="$SMOKE_URL" "$ACTIVATE_APP" --interval 180 --expected-revision 0 --retire-old-pool \
  --expected-slot-sha256 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855 >/dev/null

(
  cd "$SERVER_DIR"
  exec env -u BOMBERS_BOT_POOL_SIZE DATABASE_URL="$SMOKE_URL" BOMBERS_PLAYABLE_ADDR="127.0.0.1:$GO_PORT" BOMBERS_WEB_ROOT="$BUNDLED_WEB_ROOT" BOMBERS_TEST_WORLD_SEED=1 \
    BOMBERS_BOTS_URL="http://127.0.0.1:$BOTS_PORT" BOMBERS_BOTS_CONTROL_TOKEN="$BOTS_CONTROL_TOKEN" BOMBERS_BOTS_GAME_TOKEN="$BOTS_GAME_TOKEN" \
    BOMBERS_QUICK_FIRST_BOT_DELAY="$QUICK_FIRST_DELAY" BOMBERS_QUICK_NEXT_BOT_INTERVAL=5s BOMBERS_QUICK_FALLBACK_WAIT="$QUICK_FALLBACK_WAIT" "$GO_APP" >"$GO_LOG" 2>&1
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
  local child_pid=$1 service_url=$2
  local deadline=$((SECONDS + 60))
  while (( SECONDS < deadline )); do
    if ! kill -0 "$child_pid" 2>/dev/null; then break; fi
    if curl --max-time 2 -fsS "$service_url" >/dev/null 2>&1; then return 0; fi
    sleep 0.25
  done
  return 1
}
STARTUP_STAGE=app-health
wait_ready "$GO_PID" "http://127.0.0.1:$GO_PORT/healthz"
STARTUP_STAGE=bots-health
wait_ready "$BOTS_PID" "http://127.0.0.1:$BOTS_PORT/healthz"
STARTUP_STAGE=web-health
wait_ready "$WEB_PID" "http://127.0.0.1:$WEB_PORT/"
STARTUP_STAGE=
printf '%s\n' "Smoke report: $ARTIFACT_DIR/results.json"
(
  cd "$WEB_DIR"
  exec env PLAYABLE_SUITE="$SUITE" PLAYABLE_BASE_URL="http://127.0.0.1:$BROWSER_PORT" PLAYABLE_BUNDLED_WEB_ROOT="$BUNDLED_WEB_ROOT" PLAYABLE_GO_PID="$GO_PID" PLAYABLE_BOTS_PID="$BOTS_PID" PLAYABLE_SQL_URL="$SMOKE_URL" PLAYABLE_PSQL_BIN="$PSQL_BIN" \
    PLAYABLE_GO_BINARY="$GO_APP" PLAYABLE_BOTS_BINARY="$BOTS_APP" PLAYABLE_BOTS_ADDR="127.0.0.1:$BOTS_PORT" PLAYABLE_GAME_ORIGIN="http://127.0.0.1:$GO_PORT" \
    PLAYABLE_BOTS_CONTROL_TOKEN="$BOTS_CONTROL_TOKEN" PLAYABLE_BOTS_GAME_TOKEN="$BOTS_GAME_TOKEN" \
    PLAYABLE_RESULT_DIR="$ARTIFACT_DIR/artifacts" PLAYABLE_REPORT_FILE="$ARTIFACT_DIR/results.json" \
    "$NODE_BIN/npm" exec -- playwright test --config tests/playable/playwright.config.ts
)
