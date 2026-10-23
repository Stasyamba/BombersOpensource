# Independent review: persistent purchase/result notifications

## Scope

- Accepted base: `96508d3`; accepted gameplay runtime lineage: `a53678d`.
- Final frozen candidate: `a819b9556b1ca220e3e35ecba5ea96c1b46b93c4` (`7b3636f` plus the accepted null-safe outbox correction).
- Brief: `docs/implementation-runs/main-2026-09-09/notifications-2026-09-18.md`.
- Contract: `specs/tech/notification-delivery.md` and `NOTIFY-01`…`NOTIFY-06` in `specs/08-controls-and-session.md`.
- This review does not modify the primary checkout or LIVE profiles.

## Verdict

**PASS** for frozen candidate `a819b9556b1ca220e3e35ecba5ea96c1b46b93c4`. No blocking, material, or minor correctness findings remain. The exact-source full gate, independent notification browser suite, and all nine notification PostgreSQL integration leaves pass without skips or failures.

## Resolved blocking finding from `7b3636f`

`notificationPredicate` used:

```sql
type=ANY(...) AND NOT (
  type='profile.purchase.applied'
  AND payload->>'kind'='character_selection'
)
```

For a selected purchase event whose old or malformed JSON payload lacks `kind` (including `{}` or a scalar), PostgreSQL evaluated the inner comparison as `NULL`, then `NOT NULL` as `NULL`, and removed the row in `WHERE`. The contract requires a selected event with invalid payload to be delivered as `unavailable` without raw JSON.

`a819b95` replaces the predicate with `type <> 'profile.purchase.applied' OR payload->>'kind' IS DISTINCT FROM 'character_selection'`. This excludes exactly the audit-only subtype while retaining NULL/malformed selected purchases. The new real-PostgreSQL test inserts `{}`, scalar `42`, and exact `character_selection`; it requires two `unavailable` rows with no raw projection, `has_unread=true`, ACK 2, empty unread after ACK, both rows in read history, and complete absence of the selection event.

## Static findings that pass

- The implementation reads existing transactional outbox facts and does not create or replay an economic effect. Purchase changes come from the authenticated profile's wallet/energy ledgers; result details come from the authenticated participant row, retained match release, own loot, and own level awards.
- Result payloads are type/state whitelisted and UUID-normalized before `uuid[]` queries. Unsupported payloads produce the fixed `unavailable` view with no raw JSON, subject to the blocking predicate correction above.
- GET and ACK derive the recipient from the authenticated cookie. Queries constrain every projection by that profile. Mixed own/foreign ACK is one SQL statement and updates nothing unless every canonical unique UUID belongs to the authenticated profile and an allowed notification type. Unknown and foreign IDs share the same 404 response.
- ACK only sets `delivered_at=COALESCE(delivered_at, clock_timestamp())`. Repeating the same IDs succeeds, preserves the first read time, and does not alter profile version, wallets, energy, inventory, operations, or result facts.
- Page order is `(profile_version,id)`, not creation time. Unread moves forward and history backward. Cursor view, positive decimal version, canonical UUID, encoded length, page size, ACK count, and body size are bounded.
- Page rows, current profile version, and `has_unread` use one read-only REPEATABLE READ snapshot. The handler shares one two-second context across page and detail SQL.
- Notification work has a four-slot non-waiting admission limit. The slot, transactions, rows, and pool leases are released before JSON is written to a potentially slow client. Handlers do not acquire `AcceptedApp.mu`, read actor state, or perform SQL inside the actor. Lightweight session admission uses only the session manager's memory lock.
- The client keeps one current page and one retry set, polls serially with a ten-second abort and a five-to-six-second delay after completion, retries unknown ACK with identical IDs, and refreshes authoritative profile state instead of applying notification deltas locally.
- The center is mounted only on Home and Results. Countdown and battle render neither the trigger nor polling component. Native dialog cancellation returns focus; actions have 44px minimum targets and the 320px assertion checks horizontal containment.
- Migration `00003` adds only the two version/ID indexes. The recorded compatibility proof shows the accepted old Goose binary treating database version 3 as current without a downgrade or business-row deletion.

## Test adequacy reviewed

- Browser suite: three end-to-end cases cover lost ACK response and same-ID retry, reload/history, duplicate-free IDs, ledger-derived offer values despite a changed catalog, own/foreign isolation, 21-record paging, slow successful GET, manual page ACK, profile immutability, finished match/level award recovery, no opponent disclosure, and no notification polling during battle.
- PostgreSQL notification integration: nine leaf cases cover GET and ACK while outbox SQL is blocked with actor input still advancing, four-slot saturation and recovery, response-writer blocking after SQL release, unread/read durability across application restarts, late commit on a later version page, 21 purchases with energy-ledger projection and atomic foreign/canonical ACK, normalized/malformed result UUID projection, and null-safe malformed-purchase delivery/history/ACK with exact selection exclusion.
- Unit tests cover view-bound cursors, 64-bit versions as strings in the browser, page replacement/deduplication, bounds, immutable formatting, payload whitelist, cursor size, canonical UUID duplicates, ordering, and subtype filtering.
- Finished result delivery is exercised end to end. Canceled outbox creation and canceled result persistence/UI are covered by the accepted D11/results suites; there is no dedicated canceled-notification browser assertion in this slice. Static source composition is direct and does not introduce a separate canceled branch beyond the validated state/type pair.

## Evidence boundaries

- The initial whole-tree Go attempt is not counted as a green whole-tree CI result because the pre-existing `httpgen` calibration environment failed on the old SDK/AJV combination. Targeted notification packages, vet/race, real PostgreSQL, browser suites, and the mandatory full gate are the acceptance evidence.
- Notification concurrency and timeout numbers are development bounds, not production SLO or target capacity claims.
- The notification Chrome suite exercises the stricter 320x800 narrow layout rather than a separate 390px case. Offline GET status text, the ten-second GET/ACK abort path, and every possible legacy-detail degradation are established by source/unit coverage rather than separate Chrome cases. The tested 6.5-second delayed GET, lost ACK response, `unavailable` PostgreSQL projections, and inspected 320px rendering cover the adjacent runtime boundaries.
- An attempted independent PostgreSQL command first resolved `/opt/homebrew/bin/go` to Go 1.26.5 and stopped before any test because that toolchain did not match the candidate's pinned environment. It is not test evidence. The rerun used the repository's pinned Go 1.26.8 toolchain and passed.

## Exact final evidence

### Mandatory full gate

- Receipt: `BombersOpensource/.local/notifications-gate-a819b95/receipt.json`.
- SHA-256: `4434a1c5ce2de77214ff6e2c7d2d4e6a93b4cef3f4af10c39e58a4036493d1d7`.
- Receipt status is `PASS`; `source_revision` is the exact frozen SHA; `source_diff_sha256` is the SHA-256 digest of an empty source diff.
- All 19 recorded steps exit 0: 83 client unit tests, server vet/race, build, database and application start, two collection browser cases, restart, before/after archive checks, three trace replays, log check, and cleanup.
- Stored records advance from 13 to 14 across restart, stored bytes are verified, and all three recorded traces replay. The receipt explicitly sets `production_slo_acceptance=false`; these figures prove the development contract and durability path only.

### Independent PostgreSQL notification integration

- Raw JSONL: `BombersOpensource/docs/implementation-reports/lean-pvp/notifications-2026-09-18/independent/postgres.jsonl`.
- SHA-256: `9516abaf89cffbfb91f3a3693953982e0d5926a9ffad69ee897cb0add7da5518`.
- Nine leaf cases pass. The raw stream has ten named pass records because the actor-blocking case also records its GET and ACK subtests, plus one package pass. There are zero fail and zero skip records.
- This exact rerun includes the new malformed-purchase regression, actor progress while GET/ACK SQL is blocked, four-slot rejection/recovery, slow-writer resource release, restart durability, late commits, result UUID normalization, and pagination/energy/atomic ACK.

### Independent Chrome notification suite

- JSON reporter: `BombersOpensource/docs/implementation-reports/lean-pvp/notifications-2026-09-18/independent/notifications/results.json`.
- SHA-256: `c8199fa9377ff73a19fcd3d8f0e45653ba3fc517166390e2afb5b0fe2b672445`.
- Playwright reports 3 expected, 0 unexpected, 0 skipped, 0 flaky, and an empty global error list; duration 47.173 seconds.
- All four screenshots were inspected at original resolution. Desktop history, the 320px history dialog, finished-result award recovery, and exhausted unread pagination are readable. Controls remain visible, the 320px dialog has no horizontal overflow or overlap, and the result notification renders correctly over the completed-result screen.
- Screenshot digests: `notifications-history-desktop.png` `3fcbb120f77aa119a4fe0c7d70b8c3995a4e5de5065eb85d57bf017634ecc832`; `notifications-history-320.png` `832a9ef53abdb29ebbc19362a5374cec26d7b3af71b0dfffffb303c1bd0ac31c`; `notifications-result-award.png` `2247c9c9aaaa7753a7c50a6844fafb46a2c90ebef89ad873523fd978cbef3c86`; `notifications-pages-complete.png` `3a20081d3db7d80e8e269ba8b2822b43381b1bb6e5fbec9fc17e4ffb3d3544f6`.

### Source isolation

- The independent detached checkout ended at the exact frozen SHA with an empty `git status --short` after its temporary dependency link and copied raw result were removed.
- Review and independent runtime work did not modify the primary checkout or any LIVE profile. Durable copies of independent raw evidence were written by the release coordinator under the implementation report directory.
