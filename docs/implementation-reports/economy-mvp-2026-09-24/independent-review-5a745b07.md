# Independent economy MVP review

**Verdict: PASS** — no blocking findings in the reviewed candidate and accepted scope.

- Candidate: `5a745b075d4030b554586ab27d2fadb2506c9f00`
- Base: `c42c8a8f`
- Branch: `feat/mvp-economy`
- Reviewer: GPT-6 Astra, high reasoning; independent from the backend implementation and root Web implementation.
- Date: 2026-09-24.
- Working tree was clean before review and remained clean at final verification; HEAD remained the candidate SHA. No tracked files or live database were changed.

## Scope and source findings

Reviewed the changed runtime paths for the accepted D-52 through D-57 block, including active content-02, profile creation, currency/price contracts, purchase transactions, world-to-result mapping, result persistence/projections, notifications, frozen colors, Web consumers, and the explicit offline reset. Read root/server AGENTS and the accepted economy plan. Generated contract changes were checked through their source definitions and changed consumers rather than treated as independent runtime implementations.

1. **Balances, prices, permanent uses.** Active profile creation uses the catalog starter for humans and bots: Joe/R2-D3, level 1, 40 energy, zero gold/crystals. Active API/purchases expose gold/crystal only. Historical content-01 and dormant premium rows remain for old receipts/FKs, not as a new grant or purchase route. Item price is recomputed from locked owned uses inside the transaction; the expected quote is checked before debit. Accepted caps are 5 for dynamite/mine/small-medkit and 3 for smoke/chameleon/medium-medkit. Replays preserve the original decision and cannot buy the next use. New battles instantiate their item stock from permanent owned uses.
2. **Transaction identity and no-op colors.** All new writes remain in the existing generation-fenced D03 kernel with profile locks, durable operation identity, version/outbox writes and unknown-commit replay. Same-current color creates a replayable unchanged decision with no debit, profile version increment or outbox. Actual color changes, including return to default, cost one crystal and require character ownership. The NoOp kernel branch rejects version writes/outbox/fresh-profile combinations.
3. **Exact combat time.** The only world producer writes the exact resolution moment into the elimination identity. `game.ResultMomentUS` now validates the complete match/round/event prefix, canonical integer syntax, nonnegative value and upper bound against observed world time. The terminal mapper uses each eliminated player's moment and the maximum terminal moment for the winner, so trailing step/spectator time is not paid. Invalid metadata takes the D-21 cancel path; temporary profile read failures remain retries. No public round/golden format rewrite is required for this explicit internal contract.
4. **Eligibility and atomic rewards.** Ordinary finishes, including ordinary simultaneous final defeat, receive floor(alive_combat_us/20_000_000). Technical/voluntary causes are preserved before the simultaneous outcome mapping and receive no new reward. Cancellation receives neither time gold nor quick completion. The accepted after-death spectator exit keeps the ordinary death outcome. Confirmed map loot is stored separately. Result, progression, survival gold and milestone are committed atomically under the terminal match lock. The journal key includes reason, permitting level and survival gold in one operation. Quick counting uses durable match origin plus eligible outcome, and the unique terminal transition/operation protects 99→100→101 against repeats. Legitimate delayed results can use current profile versions without overwriting a newer participation.
5. **Frozen appearance and projections.** Ready persists the character/color in loadout_snapshot and retains a captured profile. Actor configuration copies the frozen colors, while lobby-ready and historical result views read frozen data rather than the currently purchased color. Rendering changes only the sprite body layer; facial overlays, participant markers and gameplay status/opacity remain independent. Result and notification paths both expose survival gold and milestone crystals; level awards and loot remain distinct.
6. **Reset/recovery.** The reset is an explicit transaction outside automatic migrations. It takes the real owner advisory key, rejects open matches/reserved energy and a repeated reset, advances generation and closes old sessions. It archives prior level awards, restores the accepted baseline, preserves IDs/nicks/bot slots/history/operation receipts, and prevents old committed replay from crediting balances again. Historical level result readers union the archived awards. Runtime recovery still cancels lost unfinished worlds; there is no new checkpoint/resume claim.
7. **Bounded persistence.** The earlier default-send observation is not a reachable-loss finding for the accepted catalog: each map has five gold bonuses, and the durable channel capacity also accommodates the terminal envelopes. The delayed-result SQL test passes. No queue redesign is requested by this review.

## Independently executed evidence

All commands below ran from `server/` against the existing owned isolated economy QA PostgreSQL through `../.local/economy-mvp/qa.py`; no live DSN was used and the QA environment was left running.

- `go test -count=1 -tags=integration ./internal/storage/purchase ./tests/integration/d11 ./internal/app/room ./internal/game -run 'TestIntegrationPurchase_|TestIntegrationEconomy_|TestIntegrationGear_|TestTerminalParticipants_|TestResultMomentUS_' -v`
  - **PASS: 14 top-level tests, zero failures/skips.** Covers concurrent geometric purchase, stale quote, replay/lost response, owned/default/no-op colors, combined level+survival reward, 99→100→101, excluded outcomes, reset owner-lock rejection/one-shot/baseline/old replay, late result, HTTP profile/Ready invariants, and exact/malformed result moments.
  - Log: `independent-tests-5a745b07.log`.
- `go test -count=1 -tags=integration ./internal/app/room ./tests/integration/d11 ./tests/integration/s01 -run 'TestIntegrationNotifications_ResultPayloadNormalizesUUIDBeforePGQuery|TestTerminalGraceIncludesSlowResultPersistence|TestIntegrationRecovery_WebSocketConflictAndStaleControlDoNotReplaceOrAct|TestIntegrationD11K0[123]|TestIntegrationS01FreshManagerLoadsExistingProfile' -v`
  - **PASS: 7 top-level tests, zero failures/skips.** Covers HTTP notification survival/milestone/level fields, a genuine WebSocket conflict/control boundary, result persistence delayed behind a real PostgreSQL lock, finish-vs-cancel serialization, refund/loot replay, unknown COMMIT, and an existing profile loaded by a fresh manager.
  - Log: `independent-boundaries-5a745b07.log`.
- `python3 tools/economy/balance.py --check --output .local/economy-mvp/independent-balance-5a745b07.json`
  - **PASS:** first kit 1,050 gold; full accepted caps 248,550 gold; deterministic assumptions produce 4.43–5.33 combat hours. This is a model, not observed human balance or a measured median.

The first sandboxed attempt could not connect to localhost PostgreSQL (`operation not permitted`). An authorized network-capable rerun completed successfully; the final test logs above are those successful runs.

## Browser evidence inspected, not independently rerun

Root-produced results were inspected: `web/test-results/playable-63620_2416/results.json` records three passed economy scenarios, no skips/flakes/unexpected outcomes; `web/test-results/playable-93562_17074/results.json` records the updated color scenario passing. The 320-pixel color screenshot was visually inspected and the changed CSS/body-layer implementation reviewed.

The milestone browser scenario explicitly seeds 99 prior completions, then runs two actual four-human quick matches; it is not evidence of running 100 whole matches. Its code checks after-death spectator exit, approximately 42 seconds versus 72 seconds alive, one earned crystal, spending it on a first color, and no second grant at 101. The appearance scenario checks a profile recolor after Ready while battle/results retain the frozen color, reload persistence, and a lost response retried with the same operation ID.

These prior browser runs are supporting evidence provided by root, not newly executed exact-SHA browser runs by this reviewer. Root's separate complete servercheck/Chrome/smoothness gate remains the installation gate; this review PASS does not assert that that still-running gate or deployment has completed. No live reset, deployment, push or production/payment work was performed.
