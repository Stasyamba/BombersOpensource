# Independent final review: results and profile progress

## Verdict

**PASS** for the frozen candidate `9be67b0100276f0440e7fb26f7aff3b37e2885fe`.

No blocking, major, or minor findings were found in the reviewed results/profile-progress scope. The candidate is a descendant of baseline `f0ce649d3e3e7682697840c68e6f093513417f78`; the previously accepted rooms/runtime reference is `c43c61b68f958c12c9532838cf64b119fd8250e5`.

Review worktree: `/private/tmp/bombers-results-review`, detached at the exact candidate SHA. The worktree was clean before and after review. The primary checkout and LIVE database were not mutated.

## Reviewed behavior and code

- Exact baseline-to-candidate diff: 20 files, 1003 insertions and 57 deletions. `git diff --check f0ce649..9be67b0` passed.
- The new result projection authenticates through the existing session and selects only that profile's latest terminal `done` participation in a `finished` or `canceled` match.
- The result, complete durable participant roster, stored character, ranks/groups, outcome, XP, loot, own marker, entry energy, refund, end time, arena, and terminal-operation level awards are read in one read-only `REPEATABLE READ` transaction. SQL inputs are parameterized; row iterators are closed and checked.
- Pre-start `left`/non-done participant rows do not become results or roster rows. Canceled matches suppress invented outcomes and ranks.
- Level-award amounts come from the match's retained `content_release_id`; later profile or current-catalog changes cannot rewrite the historical facts. If retained reward values are unavailable, the nullable API fields allow the UI to say so.
- Profile responses include `next_level`, `experience_to_next_level`, and `max_listed_level`; the catalog response includes the accepted level table. Experience above level 10 is presented as continuing progress, without declaring a permanent cap.
- The Web result screen waits for the existing post-game transition, requires the profile to be not ready and without an auto-ready timer, and cannot cover gathering/countdown/playing. Dismissal is stored per tab in `sessionStorage`; a later match ID opens normally. Replay is an explicit readiness call costing 3 energy, and preparation/menu remain available.
- The diff does not change migrations, world calculation, rank/XP rules, balance values, or match economics. It only reads existing durable D11/D08 facts and renders them.

## Independent commands and results

Environment used for Go: Go 1.26.8 from `/private/tmp/bombers-continuation-20260915/toolchains/go1.26.8/go/bin/go`, `GOTOOLCHAIN=local`, `GOPROXY=off`, the provided caches, `GOROOT` unset. PostgreSQL tests sourced `/private/tmp/bombers-continuation-20260915/database.env` without printing it and used Goose from `/private/tmp/bombers-main-20260909/tools/bin`.

1. `go test ./internal/playable` — PASS.
2. `go test -race ./internal/playable` — PASS, no race report.
3. `go test -v -tags=integration -run '^(TestIntegrationResults|TestProgressFor)' ./internal/playable` against actual isolated PostgreSQL — PASS, **9 leaf cases**:
   - finished roster and historical terminal facts: 1;
   - 2-, 3-, and 4-player/tied-place roster cases: 3;
   - canceled result plus pre-start-left exclusion: 1;
   - repeated GET read-only behavior: 1;
   - zero, level-2 boundary, and above-catalog-top progress cases: 3.
4. `npm run build` — PASS (`tsc -b` plus Vite production build). Produced `index-Dpxzeq_j.js` and `index-gn7wUZu7.css` in the temporary worktree build output.
5. `PLAYABLE_GO_PORT=18113 PLAYABLE_WEB_PORT=4315 npm run test:playable -- all` — PASS, **15/15 Chrome tests**, zero failures and zero skips:
   - P1: 2/2;
   - P2 delayed WebSocket: 1/1;
   - P4 touch: 1/1;
   - content: 2/2;
   - hero visuals: 1/1;
   - rooms: 6/6;
   - results: 2/2.

Each Chrome suite created and dropped its own temporary PostgreSQL database. The seven JSON receipts are:

- `/private/tmp/bombers-results-review/web/test-results/playable-5484_4693/results.json`
- `/private/tmp/bombers-results-review/web/test-results/playable-5853_27616/results.json`
- `/private/tmp/bombers-results-review/web/test-results/playable-6361_27993/results.json`
- `/private/tmp/bombers-results-review/web/test-results/playable-6436_13116/results.json`
- `/private/tmp/bombers-results-review/web/test-results/playable-6509_13204/results.json`
- `/private/tmp/bombers-results-review/web/test-results/playable-6585_14290/results.json`
- `/private/tmp/bombers-results-review/web/test-results/playable-7609_31993/results.json`

The first results test is a real two-player game: `ResultsWinner` starts at 30 XP, the opponent dies from real dynamite, the winner reaches 50 XP/level 2 and receives the persisted +25 gold level award. It checks the three-second scene transition, full two-player durable table, stored characters, stable GET/reload/reopen, no repeated award, the 2-energy replay block, recovery to 40, explicit reserve of 3, and a new battle.

The second results test is intentionally a durable PostgreSQL-to-HTTP-to-UI projection test. It covers four-player shared 3-4 places, simultaneous 1-2 final deaths, technical and voluntary outcomes, cancellation without ranks, own-only authorization against an outsider, max listed level 10 with 3200 XP, and 320/390/844 layouts. It does not claim a real four-player world calculation; that boundary is covered here as stored projection, while the first test supplies the real game/result/award proof.

## Visual inspection

Inspected all four new PNGs at original resolution:

- `results-level-up.png` — 1280x927;
- `results-shared-third-fourth.png` — 390x957;
- `results-simultaneous-final.png` — 844x947 full-page capture from the landscape viewport;
- `results-canceled.png` — 320x1138.

The focused result heading is visibly outlined, all participant rows and full nicknames remain readable, own-row marking is explicit, rank groups and canceled dashes are distinct, level awards are separated from match loot, and no horizontal clipping or overlapping controls were visible. The browser assertions also confirmed `document.documentElement.scrollWidth <= innerWidth` for the 320, 390, and 844 widths.

PNG directory: `/private/tmp/bombers-results-review/web/test-results/playable-7609_31993/artifacts/`.

## Limits

- This review did not update the working Docker service or LIVE database. Those actions remain with the coordinator after the independent PASS.
- It did not rerun the retired 71-package campaign, physical-device checks, load tests, external hosting, quests, O01, or chat; these are outside the authorized results/profile-progress batch.
- It did not treat coordinator-provided prior browser or Docker receipts as independent evidence. All PASS counts above come from this detached worktree's own commands and artifacts.
- The first attempted PostgreSQL command was blocked by sandbox TCP policy, and the first escalated attempt lacked Goose on `PATH`; the final command above used the specified local TCP permission and project Goose path and passed. These were harness setup failures, not candidate failures.
