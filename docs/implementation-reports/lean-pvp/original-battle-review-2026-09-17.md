# Independent review: original battle screen and HUD

## Scope

- Accepted home base: `e5c1899`.
- Reviewed implementation chain: `3d2777c` (HUD wire), `9bcfd34` (resolved pickup deltas), `6e3b9bf` (battle UI), and corrective final commit `d68b083bced7ec4d9fc66669d605cdf656cd4b13`.
- Brief: `docs/implementation-runs/main-2026-09-09/original-battle-2026-09-17.md`.
- Primary checkout and LIVE profiles were not modified by this review.

## Verdict

**PASS.** Source review, exact-final focused browser checks, and the full final gate all pass on `d68b083bced7ec4d9fc66669d605cdf656cd4b13`. No unresolved finding remains.

## Finding and correction

The initial `6e3b9bf` candidate had one confirmed accessibility regression in the short landscape media query: `.battle-mobile-weapon button` and `.battle-console-actions > button` were forced to `min-height:38px`, below the accepted 44px mobile target.

I added a review-only assertion to the detached `6e3b9bf` worktree. It failed for all three affected controls (`X · Малая аптечка`, `Предметы · Z`, `Выйти`) with `Received: 38`, `Expected: >=44`:

- Receipt: `/private/tmp/bombers-original-battle-review/web/test-results/playable-29770_14758/results.json`
- Receipt SHA-256: `e20a1056fd3cfb0c78ddb269ea0c2f6677cab8075f60e80d64919223f5331fbf`
- Result: 0 expected, 1 unexpected; three soft assertion failures identify the three controls.

Commit `d68b083` corrects both CSS selectors to 44px and makes the regression check permanent in `web/tests/playable/touch.spec.ts`. The test now verifies that the arena and all touch/weapon/action controls are visible, within the viewport, and meet their applicable minimum size (48px for the direction/action pad, 44px for weapon/Items/Exit).

## Source review

- The server snapshot exposes authoritative health, charges/capacity, speed, ordinary bomb power, the logical 90-second spiral schedule, and recipient-specific cumulative pickup totals. Pickup increments are derived from pre/post resolved world state and accumulated per profile, so a repeated snapshot does not add a pickup again and heal/spend are not inferred from unrelated value changes.
- `PickupTimeline` uses match ID plus strictly increasing snapshot sequence, accepts a fresh attach/reload total as its baseline, coalesces skipped cumulative gains, rejects regressions, and emits no message for a repeated or stale snapshot.
- The UI renders explicit unknown values as `—`; spiral uses authoritative world time and becomes `Идёт` when active. It presents health, bomb charges/capacity, power and speed in the original fixed frame plus the narrow readable HUD.
- Opening a battle dialog calls the existing control-release path. Item use and selection remain live. A short reconnect preserves the `PickupTimeline` cursor and coalesces cumulative gains across the gap; a fresh attach or page reload takes current totals as its baseline. Touch controls remain usable in portrait and landscape.
- The original sources contain no weapon PNGs. The text abbreviation/fallback is therefore accurate and does not claim a nonexistent original image.
- The resource verifier was run earlier from a checkout with the sibling references available: 59/59 required assets were byte-identical to the pinned source. The verifier cannot resolve those siblings from the `/private/tmp` detached worktree without recreating the expected directory layout, so it was not rerun there.

## Executable evidence

Exact-final detached checkout: `/private/tmp/bombers-original-battle-review-d68`, `HEAD=d68b083bced7ec4d9fc66669d605cdf656cd4b13`.

### p4 touch/layout

- Command: `PLAYABLE_PG_PORT=18205 PLAYABLE_GO_PORT=18205 PLAYABLE_WEB_PORT=4405 zsh web/scripts/test-playable.sh p4`
- Result: 1/1 PASS, 13.754s.
- Receipt: `/private/tmp/bombers-original-battle-review-d68/web/test-results/playable-34699_19284/results.json`
- Receipt SHA-256: `93c1e52a16adbea149961fa11ff2b9c7e200e731c97a7fb47d6025e28db4ba91`
- Landscape PNG: `.../playable-touch-phone-portr-23981-uch-release-cancel-and-bomb/phone-landscape.png`, SHA-256 `df983d867cb9679cdc6a052ebd221296c42b027d24938bb046c4c7f36926eb6c`; manually inspected at 844x390, with all controls visible, in bounds, and without overlap.
- Portrait PNG SHA-256: `141e062ce52bd579a3267e4d6e0b928e680dc20bc0d09c8936d66f5ec9dede89`.

### HUD2

- Command: `PLAYABLE_PG_PORT=18206 PLAYABLE_GO_PORT=18206 PLAYABLE_WEB_PORT=4406 zsh web/scripts/test-playable.sh hud`
- Result: 2/2 PASS, 48.418s.
- Receipt: `/private/tmp/bombers-original-battle-review-d68/web/test-results/playable-35225_18847/results.json`
- Receipt SHA-256: `f6de0e14e7bbd2d21bf9c843def8c0b40e03b0681b9c85bf313cc8f997d24df3`
- Covered scenarios: original geometry/four authoritative players/input release and cumulative pickup/reload/no repeat/unknown metadata.
- Screenshot SHA-256: countdown `ec8e0fb628ba3dd987d01a1722023d2d9c8d0f3c581cce01c59d3ac931e0eb55`; bag `1f128a26c4e433bd9cc3a5252ac26e3e3952185d88ef54a8dcc429e9be39056c`; desktop-four `d662cbe36c37b91cb3a96f73e1a716ea9c458ad7119167ce698b3f4f4b22f4e7`.

Both scripts exited 0. Ports `18205`, `18206`, `4405`, and `4406` were free afterward, and no process tied to the detached worktree remained. Unrelated long-lived `playwright-mcp` processes were left untouched. Content2 was not repeated on `d68b083`; its prior `6e3b9bf` pass remains a bounded pre-CSS-fix regression result, as requested.

Durable copies of the independent receipts and PNGs are under `docs/implementation-reports/lean-pvp/original-battle-2026-09-17/independent/`; the focused failing receipt is under `independent-initial/playable-29770_14758/results.json`.

## Exact-final full gate

- Receipt: `.local/original-battle-gate-d68b083/receipt.json`
- Receipt SHA-256: `9d3ce92e15e83d276d622bf5e62e6eec0798c16f17f33a583de33e8d3722a90c`
- Receipt identity: `status=PASS`, `source_revision=d68b083bced7ec4d9fc66669d605cdf656cd4b13`, `build_version=d68b083bced7`, empty-diff SHA-256 `e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855`.
- All 19 steps exited 0: client unit, server vet/race, build, database/application/container/address, two browser cases, archive/restart/ready/address/archive, three trace replays, application-log validation, and cleanup.
- Durability evidence: 15 stored records before restart, 16 after restart, stored bytes verified, three traces replayed.
- The gate explicitly remains a development contract/replay/collection/durability acceptance run; it is not a production SLO claim.

## Earlier full-gate baseline

The frozen pre-fix source `6e3b9bf` passed `.local/original-battle-gate-6e3b9bf/receipt.json`: 18/18 steps, 78 client tests, vet/race/build, two browser cases, restart/durability, and two trace replays. That receipt does not clear the 38px finding; the final decision must use the exact `d68b083` gate above.
