# Independent package B code review

**Verdict: PASS** — independent source and targeted integration review of `ccdb5b3c41c00597e07de69296b18af93ce673f5`. No blocking findings remain in the reviewed scope.

Source revision: `ccdb5b3c41c00597e07de69296b18af93ce673f5`; review date 2026-09-28; reviewer GPT-6 Astra/high. HEAD and clean working tree were checked after the independent tests. This verdict covers package B / D-70 and does not assert completion of the separate root full servercheck or authorize deployment by itself.

## Historical failure and corrected candidate

Candidate `42fc8add6f5e5629f768efa347e8692a9c07aa5d` remains **FAIL**. Its original report and receipt are preserved in `code-review-42fc8add.md`, `verdict-42fc8add.json`, and `independent-d11-compile-42fc8add.log`.

The new candidate fixes D11 fixtures by storing the actual content-03 manifest and its source SHA, using that historical release on fixture matches, and removing obsolete FinishInput fields. Existing historical expected rewards and assertions remain unchanged. No runtime fallback or weakened validation was introduced. Additional tests cover release01–04, friend carry, and the exact microsecond boundary. The remaining delta is a research clarification and the new Chrome case inventory. Product runtime code is unchanged from the previously reviewed candidate; the source assessment below carries forward with that explicit equivalence.

## Source assessment

- content-04 changes only id, match_rewards and the carry flag against content-03. Prior releases remain unchanged; prices, caps, starter, maps and purchase/selection operation_contract_id=content-02 remain stable.
- Terminal rules are read by joining matches.content_release_id to the saved content_releases.manifest inside the existing D03 transaction. The loader handles the stored Manifest shape, not raw release JSON. Explicit release01–04 rule validation rejects missing/unsupported rules and does not substitute the active release.
- Carry is one constrained int64 field on profiles. The kernel locks participating profiles before the effect. Eligible content-04 time, carry update, progression, wallet ledger, durable participant projection, operation receipt and profile version commit together. Replay is resolved before effect application. Added before/after values preserve historical per-result accounting.
- content-01 adds no survival payout/milestone. content-02/03 retain per-match flooring and do not consume or overwrite a pre-existing new carry. Technical/voluntary results retain the profile carry and produce no survival gold/XP. Cancellation also preserves carry; old-release cancellation does not claim to use new carry in its projection.
- The pure XP mapper now uses release-specific simultaneous XP, and round.awardedXP checks technical/voluntary cause before simultaneous defeat. TerminalParticipants preserves these causes. Thus ordinary final simultaneous defeat can receive 2 XP without granting it to technical/voluntary participants.
- Time addition validates negative/range/overflow conditions. Wallet overflow remains a PostgreSQL transaction failure and rolls back the prior carry/progression updates. The supported stored interval is validated as 20 seconds before the arithmetic helper is used.
- Existing operation identity/hash and lock order are retained. Legitimate concurrent or late results use the durable profile carry under its lock; aggregate payout/remainder is order-independent, while which result gets the crossing coin follows commit order.
- Migration 00010 is additive with zero defaults and range constraints; it does not reconstruct historical unpaid time or rewrite balances/results. Its downgrade rejects removal of nonzero carry/history.
- Before/after carry reaches result readers, state DTO, participant rows, notification reader/app/transport and OpenAPI/generated types. Web explanations use stored result values, distinguish excluded matches, and hide zero/zero legacy values. Current help explains carry and XP without changing purchase or match mechanics.

## Independently executed on this exact revision

Receipt: `independent-tests-ccdb5b3c.log` (SHA-256 `f5b85d29d95431c92ab57327ad7d62882e30f86ca3c16d8dba40f8c7d4ebf4bd`). Targeted Go tests ran with `-count=1 -tags=integration` against the existing owned disposable PostgreSQL QA database. **29 top-level tests PASS, 0 FAIL, 0 SKIP**, exit 0. No Docker or live database was used.

The selected packages were `internal/app/room`, `internal/storage/result`, `internal/progression`, `internal/game/round`, and `tests/integration/d11`. Coverage included:

- Stored release01/02/03/04 rules, old release carry isolation, ordinary friend carry, 19+1 and 15+15 seconds, and 19,999,999+1 microseconds.
- Technical/voluntary/cancel exclusions and ordinary simultaneous results; release-specific XP and cause priority.
- 99→100→101 exactly-once milestone; wallet overflow rollback and terminal retry; malformed saved manifests rejected.
- Concurrent and late terminal results, lost COMMIT acknowledgement replay, and preservation of a newer participation.
- Historical content-02 purchase, character/colour selection and offer operation replay under content-04, with conflicting intent still rejected.
- Real HTTP notification carry fields; D11 finish/cancel race, loot/refund behavior, progression, historical receipts and one-shot offline reset.

## Supporting evidence and boundaries

Root exploratory Chrome report `web/test-results/playable-68644_19230/results.json` records 4 expected, 0 skipped, 0 unexpected and 0 flaky cases. Its carry case uses an actual private match after a 19-second prior carry fixture, checks one gold at the boundary, and verifies the explanation and saved values after reload. This is supporting evidence from before the final freeze, not an independently rerun exact-SHA browser gate.

Root's full source-bound servercheck is a separate gate and was still running when this report was written; its final receipt must be checked before installation. The pacing analysis remains synthetic, not measured player balance or a universal timing recommendation. This reviewer changed only local review artifacts, made no source/live changes, and did not run a parallel broad suite.
