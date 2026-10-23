# Independent acceptance-boundary review: a06c6e0e

**Verdict: PASS**

Exact candidate: `a06c6e0edc5da8b7c86fe48723c9f40454f6d455`. Reviewer: GPT-6 Astra / high. Date: 2026-09-24.

The only delta from independently reviewed `3dc2c97b` is `web/tests/playable/quick-play.spec.ts`. Go runtime and the corrected bot identity/behavior contract are unchanged. These test-boundary corrections are justified by the accepted game rules; no blocking findings were identified.

## Match-finish deadline

Verified the fixture `tests/fixtures/G11/spiral-v1.json` against `server/internal/game/spiral/scheduler.go`: start 90,000,000us, interval 1,250,000us, indexed from zero. A 17×11 arena has 187 cells; the last scheduled cell is therefore at `90 + 186×1.25 = 322.5s` of match time. The prior fixed 180-second result wait did not cover that accepted rule when bots survive until late spiral elimination.

The replacement computes remaining time from the observed full public tile count and `at_us`, then adds a bounded 15-second persistence/display margin. It records the calculation as evidence. The finite 420-second total test budget covers nominal matchmaking, the accepted match duration and post-result assertions. It does not create an unlimited wait or count a timeout as success.

The assertions requiring the results screen, durable `finished` result, four saved participants, bot accounting, zero remaining reservations, ordinary purchase/idempotent debit, reload continuity and a fresh search remain intact. Nominal solo still requires exactly four participants, all three bots moving and an ordinary bomb before waiting for the result.

## Recovery composition

QUICK-06 permits a 2–3-player fallback after the configured waiting/filling policy. The SIGSTOP/SIGCONT case tests executor failure, refund and recovery, so requiring exactly four after resumed old-assignment reconciliation was stricter than that accepted contract.

The corrected case still requires actual `playing`, a visible composition of 2–4 participants, closed search modal, and a successful ordinary forfeit/leave. Its earlier explicit search error and exact prestart refund assertions remain. It still rejects a one-player or missing battle. Nominal solo, pair and four-human scenarios retain their exact-four expectations; their assertions were not relaxed. The unchanged matchmaking policy/regressions remain responsible for the fallback timing boundary.

## Verification and historical failure

- Verified exact HEAD and the clean tracked tree.
- Compared the entire delta: one test file only; no runtime or game-rule changes.
- Recomputed the fixture-derived last-cell deadline: `322500000us`.
- Loaded the Playwright quick suite with `--list`: all nine named tests discovered without module/fixture-loading errors. This did not execute browser scenarios and is not reported as a browser PASS.
- Read `.local/bot-safety/verify-3dc2c97b-01/receipt.json` and the browser report `web/test-results/playable-3527_20651/results.json`: **the previous run remains FAIL, 7 passed / 2 failed, zero skipped, zero reported flaky cases**. Its failures are the 180000ms results wait and the exact-four assertion observing three participants. No claim is made that the failed run passed or was a random flake.

The new focused gate must complete successfully for this exact candidate before cutover. The previous independent Go/strategy review carries forward only because that runtime is unchanged; this report does not predict the result of the currently running browser/smoothness checks.

No tracked edits, live-service/database changes or new agents were performed.
