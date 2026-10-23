# D06 energy contract

This fixture locks the D06 public component contract before its implementation.
It derives its numbers from `specs/07-economy-and-progression.md` section 3,
`specs/02-lobby-and-match.md` sections 3--4, and technical sections 9.3,
10.3, and 10.5.

`energy.State.Units` is the total profile energy, including `ReservedUnits`.
The first PvP reservation has exactly three units.  `FreeCap` is 40 and a
completed free-recovery interval is 600 seconds.  A nil `RegenAnchorAt` means
that no free-recovery time is accumulating because total units are at least
40.

`Materialize` receives a server-controlled `at` time.  When it consumes whole
intervals while still below the cap, it advances the anchor by exactly those
intervals and keeps any remainder.  Repeated materialization therefore cannot
discard 50 or 599 seconds of elapsed time.  It clears the anchor on reaching
40 and never materializes free energy while the total is 40 or more.

`Reserve`, `CommitReservation`, and `ReleaseReservation` are state transitions
for the single active reservation.  A duplicate reserve or release is a
domain refusal for the arithmetic API; its durable counterpart is replay-safe
through the D03 operation key and reservation state.  `RefundEntry` returns
three actually committed units once and does not apply the free cap.  A level
award applies `max(units, 40)`.

Every storage command declares `operation.EffectInput` for the same existing
profile and calls the accepted D03 `ExecuteEffect` kernel. `Store.Apply` is
also a bounded composable helper: callers pass the live `pgx.Tx` and D03
`EffectContext` for every sorted, declared profile under one optional existing
match root. It writes only energy rows/reservations/journal and returns typed
state/reason descriptors. It neither begins, commits, retries, locks a second
root, nor changes the match lifecycle. D09/D11 own the production match,
participant, session, XP and terminal-result changes; tests may compose the
helper with minimal test-owned match/participant updates to prove atomicity.

The supported action and entrypoint matrix is explicit:

| Action | Standalone storage entrypoint | Caller-owned `Store.Apply` |
| --- | --- | --- |
| `materialize` | `Store.Materialize` | covered |
| `reserve` | `Store.Reserve` | covered |
| `commit` | none; match start owns the transaction | covered |
| `release` | `Store.ReleaseReservation` | covered |
| `refund` | none; match cancellation owns the transaction | covered |
| `level_minimum` | `Store.ApplyLevelMinimum` | covered |

Every standalone operation outcome and outbox payload use the same complete
state object: `profile_id`, `units`, `reserved_units`, nullable
`regen_anchor_at`, and `reason`. `Receipt.State` must equal that stored outcome;
the operation kind is supplied by `Command.Operation.Kind` and is preserved.
Every caller-owned composite outcome contains the same state fields for each
sorted profile. Tests verify the stored D03 envelope, profile version, outbox
identity/type/payload, reservation lifecycle, and exact aggregate journal
delta/reason/after values for every row in the matrix.

`profile_energy.units` is a PostgreSQL `bigint`, so every valid `int64` value
must survive the full standalone path exactly. In particular,
`9007199254740993` and `9223372036854775807` remain unchanged in
`Receipt.State`, the stored operation outcome, the outbox payload, and replay.
Tests decode those values through typed integers or `json.Number`; conversion
through `float64` is not an acceptable equality check. The maximum-value case
uses non-increasing materialization and does not require an overflowing result.

Every standalone reservation command declares the same existing match in both
`Command.Operation.ExistingMatchID` and `ReservationCommand.MatchID`. A nil or
different D03 match root is `operation.ErrInvalidEffect` before the shared
kernel starts, even when both match rows are otherwise valid. A reserve also
requires `ReadyRevision` to equal the locked participant's current
`match_participants.ready_revision`; stale input is `energy.ErrInvalidState`
and rolls the whole D03 effect back. The revision rule applies to both the
standalone reserve path and `ReserveAction` in a caller-owned effect.

The D03 outcome includes every resulting state and reason, so replay returns
the original outcome exactly, including nullable `regen_anchor_at`, while the
current profile may have changed after that operation. A single `energy_entries` row per
`(operation_id, profile_id)` represents the aggregate materialization and
mutation delta; materialization must not create a second journal row.

`CommitReservation` and `RefundEntry` are deliberately not standalone storage
commands. Their old declarations could mutate one profile while falsely
appearing to start or cancel a match. D09/D11 will compose `Store.Apply` for
all locked participants with their own conditional match lifecycle change in
one D03 effect. For cancellation, `running -> canceled` is checked first; a
zero affected-row result is a terminal refusal before any energy, journal,
version, outbox, or operation effect. The free cap is never a refund guard:
an eligible match at 45 energy becomes 48.
