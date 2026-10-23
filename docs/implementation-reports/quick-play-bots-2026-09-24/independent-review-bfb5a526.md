# Independent review: bfb5a526

Reviewer: GPT-6 Astra / high. Date: 2026-09-24.

**Verdict: PASS for independent review of the accepted quick-play/bots block at `bfb5a526b73d2bbe91d568a17ca7254ec6e8efc5`, with the explicit attribution limitation below. No blocking source findings were identified.**

This is a narrow four-file review over the independently reviewed `10ef7f31` candidate. It carries forward the previous source assessment and 15 focused PASS cases documented in the previous review (локальный источник: `../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/quick-play-bots-2026-09-24/independent-review-10ef7f31.md`), which were run on that earlier exact SHA, not rerun wholesale here. The complete servercheck/smoothness gate for this new SHA remains a separate required acceptance step.

## Changed mechanism

`persistRoomTerminal` captures `terminalObservedAt` when terminal-result processing begins. `finishedAt` preserves the same UTC timestamp for the durable result. The persistence/retry loop still must obtain a confirmed `finished` receipt before any room cleanup. After successful persistence it waits only until `terminalObservedAt + 3s`, rather than always adding another three seconds after COMMIT.

This is correct for the reproduced additive-delay mechanism:

- Fast persistence retains the ordinary terminal-view interval.
- Persistence exceeding that interval does not incur a fresh three-second delay.
- Failed or unknown persistence does not permit early publication of a completed room transition.
- `time.Now()` retains its monotonic component for the local grace deadline; converting the separately stored `finishedAt` to UTC does not remove monotonic timing from `terminalObservedAt`.
- An elapsed deadline makes the existing timer immediately eligible. Shutdown can race that timer, but `cleanupRoomTerminalLocked` still checks `stopping` under the same coordinator mutex before mutating lifecycle state. Existing generation/shutdown guards and actor shutdown ordering are unchanged.

The deadline begins when this persistence handler observes the terminal state; it is not a new promise to bound every earlier queued storage operation or arbitrary database outage.

## New regression and diagnostics

`TestTerminalGraceIncludesSlowResultPersistence` holds a real PostgreSQL profile row lock for four seconds, finishes an actual running match, releases the lock, then requires the saved result and lobby transition within 1.5s. It checks that readiness and the automatic-ready deadline are cleared. The test would fail under the previous unconditional post-COMMIT three-second wait and is present in the mandatory integration manifest.

The browser recovery timeline is test-only, bounded to 256 records, and records HTTP state, WS match/sequence/time/phase, console/page errors, and failure-time DOM state. It does not change the original result assertion or its 8000ms timeout. The added failure-only state request is diagnostic, not part of the passing game's result transition.

## Independently executed on this SHA

All five focused tests passed:

- `TestTerminalGraceIncludesSlowResultPersistence` — PASS, 4.38s.
- `TestRoomTimerStopsWhenAppCloses` — PASS.
- `TestRoomTimerCallbackAfterCloseDoesNotEnterRoomLifecycle` — PASS.
- `TestRoomLifecyclePostCloseGuardsPreventCountdownAndPublication` — PASS.
- `TestRoomLifecyclePostCloseGuardsPreventTerminalCallbacks` — PASS.

Command from `server/`:

```
python3 ../.local/quick-play-bots/qa.py run go test -tags integration -run '^(TestTerminalGraceIncludesSlowResultPersistence|TestRoomTimerStopsWhenAppCloses|TestRoomTimerCallbackAfterCloseDoesNotEnterRoomLifecycle|TestRoomLifecyclePostCloseGuardsPreventCountdownAndPublication|TestRoomLifecyclePostCloseGuardsPreventTerminalCallbacks)$' -count=1 -v ./internal/app/room
```

The coordinator/implementer additionally report the row-lock test under race, ordinary browser terminal preview of at least 2.5s, repeated complete recovery-browser PASS runs, and broader Go validation. Those runs were not duplicated by this reviewer while the new full gate was running.

## Explicit limitation: the earlier gate failure

The original browser-recovery failure on `10ef7f31` was not deterministically reproduced in the isolated test and three complete recovery reruns. A passing diagnostic trace showed ordinary behavior: saved XP/current result while room phase remained playing during the grace period, then lobby with ready=false and auto=null, then the results table. There was no observed automatic-ready resurrection.

The failing run's artifacts do not prove a permanent results-screen failure: `test-failed-3.png` already shows the winner's correct +20/+0 technical-defeat table. `test-failed-2.png` belongs to the disconnected loser and must not be compared with it as frames of one page. The error-context YAML showed the winner with updated XP and a still-playing frame at approximately 14s; the precise timing/transport explanation for that combination was not recovered.

The controlled four-second SQL-lock regression proves that the former unconditional post-COMMIT wait added avoidable delay, and the reviewed change fixes that mechanism. **It does not prove that this was the sole cause of the original gate failure; a second cause cannot currently be excluded.** The original failure must remain in the report history and must not be relabelled as a proven harmless flake. The new exact-SHA full gate and retained timeline are necessary to assess recurrence.

## Scope and environment

The previous eight review findings remain addressed; this delta does not alter quick-search admission, bot account/session fencing, ordinary economy, room-pool isolation, behavior, or migration semantics. Accepted limitations about uncalibrated matchmaking quality and unmeasured production capacity remain unchanged.

No tracked edits, new agents, Git history changes, live port 4303 operations, or working-database changes were performed. Focused verification used only the isolated QA fixture database. HEAD and the clean tracked tree were checked at review start and completion. Independent review PASS is not an installation receipt or a claim that the new complete gate has already passed.
