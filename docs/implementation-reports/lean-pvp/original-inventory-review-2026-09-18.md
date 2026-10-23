# Independent review: original inventory, shop and results

## Scope

- Accepted base: `ba7ecb1d8c4c01c771a66a7a7879595640eeeccf`.
- Frozen candidate: `a53678d88f8d8dd8aac1b43c804f1c5d84346c1e` (`a8aee767` plus the source-sized hero-card correction).
- Brief: `docs/implementation-runs/main-2026-09-09/original-inventory-2026-09-18.md`.
- Review scope: source/UI, purchase outcome recovery, responsive PNGs at 320/390/844 landscape, and exact focused browser suites. This is not a new full acceptance of every existing component.
- Primary checkout and LIVE profiles were not modified by this review.

## Verdict

**PASS.** The frozen candidate `a53678d88f8d8dd8aac1b43c804f1c5d84346c1e` passes static review, the exact-source full gate, three independent focused browser suites, and visual inspection of the resulting inventory, shop, content, and result PNGs. I found no release-blocking defect in this scope.

## Static findings

- The candidate has no server, Go module, schema, or economy diff. Existing purchase prices, limits, loadout semantics, result projection, and award rules remain server-owned.
- `execute` preserves the existing pending-operation contract: it stores the complete request before mutation, keeps the same `operation_id` after an unknown/5xx/401 outcome, removes it only after a confirmed result or deterministic rejection, and refreshes server state. The recovery test requires the same ID before and after reload.
- Inventory geometry follows the pinned MXML: `InventoryW` 767×421, 72px tabs, `PackView` 246px, 4×5 60px slots, `EquipView` 471px, 123px shop categories, 3-column 80px item tiles, and 240×80 `MarketBombersIR` cards. Narrow layouts reflow while preserving 44px controls.
- The final hero catalog correction uses source-sized 240×80 cards with their byte-identical 240×72 backing and a separate detail pane. Previewing a locked Zombie shows the level-3 reason and performs no POST; choosing owned R2-D3 retains the existing mutation path.
- Inventory selection is inspection only. It does not invent a persistent equipment assignment: the screen truthfully states that stock applies per match and item selection/use happens during battle.
- The result frame retains the 486px source width and source textures, while height may grow to preserve the complete participant table, technical/canceled/shared outcomes, rewards, level progress, and replay/preparation actions. Server projection already sorts participants by place.
- The close action uses the recovered `closeButton.png`; the independently generated result PNGs visibly contain the original pink close image.
- `ItemIcon` uses six local temporary SVG symbols plus an unknown fallback in inventory, shop, battle bag, and active battle slot. They are isolated under `/placeholders/items/` and explicitly identified as user-authorized, non-original assets.

## Asset evidence

- Original verifier: PASS, 71/71 assets, pinned source `e4ac8519f332fec311d887f693e719fd3d595c03`, transformation `none`.
- Placeholder manifest: 7/7 declared files independently rehashed with no mismatch.
- Original source files inspected: `InventoryW.mxml`, `TopMenu.mxml`, `PackView.mxml`, `ItemsIR.mxml`, `EquipView.mxml`, `MarketView.mxml`, `MarketIR.mxml`, `MarketBombersIR.mxml`, `LeftMenu.mxml`, and `FightResultW.mxml`.

## Root browser evidence boundary

The first root HUD worker completed both tests but failed to terminate within 300 seconds, producing two global errors and process exit 1. It is retained as a failed run, not counted as PASS. A serial exact-source retry passed 2/2 in 47.218s with no global errors; exact touch passed 1/1 in 12.815s. Structured evidence is in `docs/implementation-reports/lean-pvp/original-inventory-2026-09-18/root-final-browser-index.json`.

## Independent focused runs

- Detached checkout HEAD: `a53678d88f8d8dd8aac1b43c804f1c5d84346c1e`; no tracked or untracked source changes after removal of the temporary `web/node_modules` symlink.
- `gear`: PASS 1/1 in 4.549s; zero skipped, unexpected, flaky, or global errors. Receipt: `web/test-results/playable-69190_10610/results.json`, SHA-256 `45062792d10353ca3bdb2c58d58788662559a078c384f82886ff8f40d2897fac`.
- `content`: PASS 2/2 in 13.958s; zero skipped, unexpected, flaky, or global errors. Receipt: `web/test-results/playable-69727_27823/results.json`, SHA-256 `ef7fc09e8cb30f87ab43681cab45737ad91236fe208a615b8dcf3dec10c8df31`.
- `results`: PASS 2/2 in 46.699s; zero skipped, unexpected, flaky, or global errors. Receipt: `web/test-results/playable-70017_10993/results.json`, SHA-256 `678fb93113fef49714083704f84448caac01f149cd8bbcae7ddfb2c8c70e1014`.

Visual inspection confirms:

- Desktop hero cards use the corrected 240×80 source proportion with a separate large preview, and owned R2-D3 remains selected while the locked level-3 Zombie remains an inspection-only preview.
- Inventory and shop are legible at 320px and 390px. Tabs and the close control do not overlap; the 844px landscape views remain horizontally contained and expose the remaining content through dialog scrolling.
- Portrait and landscape battle content render the restored field, player rail, HUD, bag control, server-owned equipment, and the selected `fields-2` arena without visual breakage.
- Result views retain every participant and reward/progress section. Shared `3–4` and `1–2` places, simultaneous outcomes, and the canceled outcome render correctly. The 320px canceled view stays in bounds and shows the returned energy.

Representative PNG SHA-256 values:

- heroes desktop: `66c8d1f46c846d0bbdd8469c2f75dab45c67ba4a6b6f4fc988be011e39dc0248`
- inventory/shop 320: `3abff3e4904b1e19806b1a0352e8ae7ca4f00189d9acae5df2ae55bafe279401` / `9f93972b6abf13586cdec3b7eee60c3d12040ef0ea307e2bd2bb28bea2750396`
- inventory/shop 844: `f9e842a86c01da006cc9377459ba6879cc7349c733612de3297e9cc942e04d9b` / `18e44888ad43342804fb52101add3df8cc2a544624e7cb21e8a87fa71a21a1d9`
- content portrait/landscape: `220d69807bf9623ebbe36896f15ea4c7a7d32d9e14c0ceeddc48e6d0a9a3287b` / `ca8abcee8bff91bf9224f7034651d02606e114638e45e39207dea708e4a34450`
- result level-up/shared/simultaneous/canceled: `4419d50e5f9d6d4e1fbbebb0464c0a83e4ce5ef31ab71eac68078b8683901367` / `d407ec6cb689ad17a48964b6a3d0cd4a8ef735be2d97d0497bf8c8cb3c89f901` / `1812d14b41f1ac6543eff3847151c93213ee9e542afc656443fc4c6b33c639d0` / `e85071059ce1faadc454802b450c03e2b00807266116510691b9ffa216be1730`

## Exact-final full gate

PASS on exact source `a53678d88f8d8dd8aac1b43c804f1c5d84346c1e`. Receipt: `.local/original-inventory-gate-a53678d/receipt.json`, SHA-256 `43df47617f1dc47228d71107926868ef990d44fa8782e7fd5c130c5b23407385`.

All 19 recorded steps exited 0, including 78 client unit tests, server vet/race, build, two browser cases, restart, archive comparison, and three trace replays. The receipt records the empty source-diff digest, exact build version `a53678d88f8d`, records increasing from 12 to 13 across restart, and verified stored bytes.

## Boundaries retained

- The seven item symbols are declared temporary placeholders, not recovered original art.
- The full-gate receipt explicitly covers the development contract/replay/collection/durability scope and does not claim production SLO acceptance.
- The first root HUD run remains a real failed evidence run because its worker did not terminate after both tests completed. The clean serial retry and all exact-final independent suites passed; the failed run has not been erased or counted as PASS.
