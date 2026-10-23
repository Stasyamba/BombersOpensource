# D03-T: durable operation contract

`operation.Store.Execute` accepts one canonical request: a stable operation
key, a 32-byte hash over all semantically relevant request fields, the target
profile, expected runtime generation, wallet effect, durable outcome, and
outbox event. It uses the accepted `storage/pool.Pool` D02 boundary; an
operation acquires its lease through that boundary and starts pgx transactions
only from that lease.

For a new accepted request, a single PostgreSQL transaction must fence the
runtime generation, lock the affected profile, update the wallet, append one
wallet journal entry, increment `profiles.version`, insert `operations`, and
insert one `outbox_events` row. A successful COMMIT precedes a definite
success response. The returned `Result` contains the durable operation ID,
exact outcome JSON, and committed profile version.

`Execute` and `ExecuteEffect` are compatibility adapters over one internal
transaction kernel. The kernel alone owns the D02 lease and pgx transaction,
generation `FOR SHARE` fence, optional declared existing-match `FOR UPDATE`
lock, copied and sorted existing-profile locks, idempotency hash decision,
whole-transaction retry, COMMIT-unknown handling and cleanup, operation row,
profile-version writes, and outbox writes. The root order is generation, the
declared existing match when non-nil, profiles in UUID order, then child rows.
A trusted `Effect` owns only its domain SQL and matching domain journal. It may
update or select the already declared and held match row, but it must not
acquire a new undeclared existing match or profile root. `Execute`
preserves its legacy raw `operations.result`, `Result`, and `Resolve` contract;
generic effects store a canonical `operation-effect-v1` envelope and use
`EffectReceipt` and `ResolveEffect`. Black-box parity tests cover the shared
fence, replay, conflict, and resolution behavior. Independent code review must
reject duplicated transaction loops because public behavior cannot prove the
internal structural reuse.

The generic envelope uses JSON fields `format`, `operation_id`, `outcome`, and
`profiles`. Each profile has `profile_id`, `version`, and `outboxes`; each
outbox has `id`, `type`, and `payload`. `Replay` is call-local and is never
stored. Profiles sort by ID and outboxes by type then ID. Existing requesters
must belong to the locked profile set. A fresh requester may be inserted into
`operations` as NULL until its trusted effect creates the profile; the kernel
then validates its `Created` version write and updates the requester before
COMMIT. Claiming a preexisting profile as `Created`, or mutating an undeclared
profile, returns `ErrInvalidEffect` and rolls back every write.

Reusing a key with an identical hash returns the old durable receipt with
`Replay=true`; it creates no wallet, journal, operation, outbox, or version
change. Reusing a key with another hash returns `operation.ErrConflict`.

`40001` and `40P01` retry the *complete* transaction at most three attempts in
total. A non-retryable error runs once and leaves no partial effect. Test-only
observers bracket a real PostgreSQL transaction: `AfterBegin` follows BeginTx,
`AfterFence` follows the `runtime_control FOR SHARE` fence, `BeforeCommit`
sees staged operation/journal/outbox plus the changed wallet/version through
the transaction while a second connection sees every old baseline value, and
`AfterCommit` sees the complete durable row set from that other connection.
The observer constructor is compiled only under the
`integration` tag; ordinary production callers only receive `operation.New`.
An injected SQLSTATE then requires a real rollback before the next attempt.

If COMMIT succeeds but the response is lost, `Execute` returns
`operation.ErrOutcomeUnknown`, without inventing a definite failure. The caller
uses `Resolve(ctx, operationKey)` to obtain the durable receipt. Cancellation
after `BeginTx` requires cleanup under an independent short context so the
connection is usable again. A request whose expected generation differs from
`runtime_control.generation` inside its transaction returns
`operation.ErrStaleGeneration` and writes nothing. The accepted FOR SHARE
fence blocks a concurrent generation takeover until the transaction ends.

Every D03 integration leaf creates a uniquely named `bombers_d03_` PostgreSQL
database, applies the accepted D01 migrations through Goose, and drops only
that database in cleanup. `TEST_DATABASE_URL` is read only from process
environment and is never printed or passed in argv.
