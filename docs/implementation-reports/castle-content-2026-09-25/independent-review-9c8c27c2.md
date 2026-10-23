# Independent Castle MVP review — historical-results fixture delta

**Verdict: PASS** — no blocking findings for this exact candidate and accepted scope.

- Source revision: `9c8c27c2417e0a59c63de0847afe8e2e04323c3f`
- Branch: `feat/mvp-castle-content`; reviewer: GPT-6 Astra, high reasoning.
- Date: 2026-09-25. Exact HEAD and clean working tree independently verified.

## Committed delta

Git comparison with reviewed `738dfcc9f4e42de5f3b657a45925e12739d94884` confirms that only `web/tests/playable/results.spec.ts` changed. All runtime code, catalogs, assets, contracts, other tests and manifests are byte-identical to the preceding candidate.

The fixture now reads the actual archived `content/releases/content-02.json`, derives its ID and SHA-256, escapes the ID and JSON with the existing sqlLiteral helper, and inserts that archived catalog before its historical match in the same guarded fixture transaction. The relative URL resolves to the intended repository file. Its actual ID is content-02; SHA-256 is `9929f88fea0531cd67e3b1e25b7596caf66a69a3802fc29b396645425e2b2b2d`. Historical matches retain a reference to content-02 rather than being relabelled content-03. Repeated variants reuse the archived row via ON CONFLICT; no production startup/seed behavior changed.

All prior assertion lines were independently compared and remain unchanged, including places/outcomes, XP, actual level award, energy, reload equality, outsider isolation and absence of repeated awards. The change supplies a missing historical foreign-key prerequisite in a fresh smoke database; it does not weaken the result assertions or manufacture a current-release pass.

## Browser artifact verified

Independently inspected `web/test-results/playable-12734_26600/results.json` and `.local/castle-mvp/browser-results-01.log`:

- `normal match shows every result, actual level award and stable progress through reload and replay`: PASS, 24,015 ms.
- `persisted four-player tables display shared places and every outcome without re-awarding`: PASS, 5,590 ms.
- Totals: **2 expected passes; 0 skipped, unexpected or flaky results; no recorded errors.**

These tests were executed by root on the reviewed change before final commit publication. The artifact does not embed a source SHA; this is an independent inspection of root's receipt and the committed fixture, not a claim of an independently launched exact-SHA browser run. Unchanged PG/product tests were not repeated without cause.

## Evidence continuity

The product implementation is unchanged from the preceding 738dfcc9 review (локальный источник: `../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/castle-content-2026-09-25/independent-review-738dfcc9.md`). Its findings and explicitly attributed evidence remain applicable:

- Full catalog/authorization/arena/bot/economy/replay source review and 14 independent PG/HTTP/game/bot checks on `7b6c3b3a6ad44e076ad75e2153132e6a515fbdea`, plus asset checks and unchanged balance model: base review (локальный источник: `../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/castle-content-2026-09-25/independent-review-bc7dc679.md`), `independent-tests-7b6c3b3a.log`.
- Historical test-name restoration independently checked on `bc7dc679d7bb331a5b4f02fc5c5876ba3a8220a0`: `independent-renamed-test-bc7dc679.log`.
- Unknown-location HTTP 403 restoration independently tested on both route forms, two top-level tests on `42a6dd67c8488cc6724164097e2c59406bdd3ee3`: compatibility review (локальный источник: `../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/castle-content-2026-09-25/independent-review-42a6dd67.md`), `independent-boundary-42a6dd67.log`.
- Cancellation/focus UI fix source review and controlled browser receipt inspection on the changes committed as `738dfcc9f4e42de5f3b657a45925e12739d94884`: UI review (локальный источник: `../../../../archive/workspace-cleanup-20261023/INDEX.md#BombersOpensource/docs/implementation-reports/castle-content-2026-09-25/independent-review-738dfcc9.md`). Same-intent replay and changed-intent conflict assertions both remain.

The original implementation/replay blocker and level contract gap remain resolved. Economy remains identical to content-02, maps remain the approved layouts, and original/generated assets retain separate provenance. Rights in the original reference artwork remain unverified; no legal clearance is asserted.

## Gate boundary

The earlier 738dfcc9 gate failure on the missing historical fixture FK remains a failed gate, not a PASS. Root's new full gate is running separately at `servercheck-9c8c27c2-01`; this review does not assert completion of the full gate, Chrome/smoothness or installed-build acceptance. Those remain installation requirements.

No source, live data, deployment or push was changed by this reviewer. Only review artifacts were written under .local/castle-mvp.
