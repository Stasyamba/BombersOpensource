# Playable load-protocol client

`server/cmd/loadplayable` drives only the locally exposed playable protocol.
It rejects every non-`localhost`/`127.0.0.1` target and rejects port `4303`,
which is the preserved local deployment. It neither opens PostgreSQL nor
performs cleanup through SQL.

Run it from `server/` with an isolated load stack, for example:

```sh
go run ./cmd/loadplayable \
  -base-url http://127.0.0.1:4318 \
  -players 100 -match-size 2 -duration 30s \
  -prefix load2a -output /private/tmp/load-100-2.json -setup-parallel 8
```

`-players` must divide exactly into `-match-size` (`2` or `4`). The tool
creates one room per group, logs each unique client in, joins, posts Ready,
waits for the accepted ordinary gather/countdown timers, then opens `/ws?v=1`.
Clients begin `/api/state` polling immediately after login, so early sessions
remain active during a large setup. Each client owns its own cookie jar while
sharing the read-only HTTP transport.

The currently running recovery adapter uses these public messages, which are
intentionally recorded here instead of assuming the broader planned API:

| Purpose | Public request/message |
| --- | --- |
| Login | `POST /api/login` with `{"nickname": ...}` |
| Room | `POST /api/rooms/create`, `/join`, then `/api/ready` |
| State and liveness | `GET /api/state` every 750 ms; WS `{"type":"heartbeat"}` every 5 s |
| Movement | `{"type":"move","direction":"right","pressed":true,"cursor":N}` followed by a release with a larger cursor |
| Ordinary bomb | `{"type":"bomb","cursor":N}` after a confirmed movement cursor |

Messages follow the [playable v1 contract](../../specs/tech/playable-transport.md).
The authenticated connection identifies the match; command objects contain
only their declared fields. Movement and one-shot actions have separate
monotonic cursor streams. This client sends at most one bomb per match, using
its positive movement cursor as that bomb's action cursor.

Every WebSocket has exactly one reader and one writer. The reader consumes all
snapshots. The writer is bounded and accepts heartbeat, move transitions and
the one ordinary bomb from its designated participant. A movement path is
chosen from snapshot floor cells adjacent to that participant's actual spawn;
the client alternates it with its reverse. It records no movement attempt when
there is no safe two-cell path, rather than holding a direction against a wall.

During observation the designated participant in every world sends one bomb
only after a changed position and a cursor receipt. It immediately continues
the safe movement cycle. The report records sent bombs and observed bomb
objects separately; an observed socket is not evidence of an active world.

The JSON report has distinct setup, warmup, observation and cleanup counters.
It includes actual unique playable match IDs, fresh connected and alive players,
and missing participants at the observation start/end; HTTP status/error and
full-response latency samples; WebSocket snapshot counts, bytes, per-client
gaps and sequence gaps; movement receipts, changed positions, bomb and damage
observations; and one monotonically sequenced representative stream per world
for simulated-time/wall-time ratios. Latency reservoirs are bounded and
explicitly report the stream count, sample count and `sampled` flag; their min
and max are stream extrema, while percentiles are calculated from the bounded
sample. Shutdown closes are excluded from load failures.

`commands.*.enqueued` means that a message entered the client's bounded writer
queue; it does not claim that `WebSocket.Write` completed. `attempts` and
`dropped` (and their `bombs_*` equivalents) retain client-side backpressure.
A queue-full drop is also a WebSocket error, so it invalidates the run rather
than being silently treated as a slow accepted command.
The legacy `sent` and `bombs_sent` JSON fields remain deprecated aliases for
`enqueued` and `bombs_enqueued` so readers of existing run artifacts continue
to work.

Each phase also retains at most 32 WebSocket error samples. They contain a UTC
timestamp, a control-character-free message capped at 240 bytes and, where the
WebSocket library exposes one, the close code. They contain no cookies or
session credentials.

The `data_quality` object is deliberately a protocol-completeness gate, not a
speed SLA. A run exits nonzero for setup/protocol failures, HTTP or WebSocket
errors, timeouts, a missing or non-alive requested participant, no confirmed
movement, or fewer sent/observed ordinary bombs than worlds. It does not turn
any latency number into an invented pass/fail threshold.

For browser coordination, pass `-ready-file` and `-start-file`. The ready JSON
contains only counts and a timestamp after all clients are connected. The
clients keep polling, heartbeating and reading while waiting, up to
`-barrier-wait` (45 s by default), then begin observation when the start file
appears. It never writes session credentials or cookies.
