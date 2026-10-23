# Independent D-73 final source and L01 delta review

**Verdict: PASS** for `c06ee476e7cd6bb2326617bd76d02198b1a3fe28`. Date2026-09-29, GPT-6 Astra/high. Exact HEAD and clean tree checked after independent targeted test. No blocking findings remain in this review scope.

## Exact delta

Against `29a2fdcfde9321a3b97274f65e2da655ee0dc8af`, only three L01 harness/test files and one added mandatory test name in servercheck manifest changed. Game/server/content/SQL/migrations/Web product code and the production movement collector, validation bounds and physics are unchanged.

The harness now records a network snapshot synchronously at its actual transport callback delivery, before queuing asynchronous rendering/reconciliation. It records the prior actually delivered snapshot of the same current connection epoch and uses a delivered-ACK set. ACKs merely received by WebSocket but still waiting in the synthetic inbound-delay timer do not clear pending input. Only sent_at<=snapshot delivery time can contribute to pending latency. Scalar observations are captured before later sends/ACKs/render frames and are not retrospectively mutated.

The deterministic regression covers later sends against old snapshot time, pending ACK before actual delivery, subsequent ACK delivery, epoch reset, and a genuine future-input observation that the unchanged collector must still reject. It does not clamp negative values, widen tolerances or discard a failed observation. The manifest adds this exact test as required.

A per-epoch map was considered and not required for the current trace: synthetic inbound delay applies only to constant-rtt; that scenario settles before faulted, where close/reconnect occurs with immediate inbound callbacks. The late old input_epoch packet after reconnect is distinct from resuming a prior connection's snapshot stream. This is a bounded conclusion about the current harness trace, not a claim that arbitrary future interleaved connections would need no additional state.

## Independent and carried evidence

Independently executed on exact c06ee476: `vitest run --config vitest.config.ts tests/component/l01/network-observation.test.ts`. **1 test PASS**, no fail/skip, exit0. Receipt `independent-l01-delivery-c06ee476.log`, SHA256 `e4d76d2ed90e1dd9cc07cbc6035b7fc8b6521b89242332671aa215cfe23cba8b`. The earlier draft execution is not substituted for this exact-revision run.

Carried explicitly because all affected product/test sources remain identical:

- 226ee82a:10 independent targeted Go/realPG/HTTP checks, including actual activation/preview SQL, causal preconditions, rollback/retry, startup guard, historical release rules, lateXP handling, first/second/cap quotes and old intent replay. Log `independent-tests-226ee82a.log` and detailed product assessment `code-review-226ee82a.md`.
- 29a2fdcf:1 independent bot ordinary HTTP/PG purchase test, asserting two identical requests cause exactly one−10 gold ledger entry and one permanent use. Log `independent-bot-purchase-29a2fdcf.log`.
- Private installer unchanged, SHA256 `10051e4f7fa78c13593debe7c187be34cd6665b583ee56ce086a7bdf1a0223c8`; source review of unknown activation outcome, forward-only recovery, deterministic immutable digests and per-profile proof/journal checks carries forward. Reviewer has not executed it or changed live data.

Root/Sol separately report L01 unit36 and real browser2 PASS; these are supporting executor receipts, not independently rerun browser evidence here. The exact full c06 gate remains a separate root gate.

## Failed candidate history retained

Full226 gate remains FAIL due stale bot-price expectation; full29 gate remains FAIL due L01 causal clock sampling. Both receipts and archived review/verdict files retain those results. Independent subsets passing on those candidates do not imply their full acceptance. Root's new exact full gate and installation receipt must be checked before declaring D-73 installed.

No source edits or live operations were performed by this reviewer. The accepted economic values and caveats remain as reviewed: first kit350, late prices preserved, global faster energy, no reset of XP/history, and synthetic1–2h combat/baseline target rather than a promise to every player.

## Subsequent full-gate outcome

Full c06 gate FAIL at browser-recovery (gate-c06ee476/receipt.json). Original latency cause is not proven; successful active-probe diagnostic reruns do not replace acceptance. A recovery-only passive harness revision21cbe257 is being checked with an explicit full-matrix continuation.
