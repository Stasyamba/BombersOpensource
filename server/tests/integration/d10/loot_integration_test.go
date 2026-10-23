//go:build integration

package d10_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/storage/loot"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	storagepool "github.com/Stasyamba/BombersOpensource/server/internal/storage/pool"
	"github.com/jackc/pgx/v5"
)

const databaseURLEnv = "TEST_DATABASE_URL"

type fixture struct {
	Version                 string          `json:"version"`
	TemporaryDatabasePrefix string          `json:"temporary_database_prefix"`
	Timeout                 string          `json:"timeout"`
	CleanupTimeout          string          `json:"cleanup_timeout"`
	LockObservationTimeout  string          `json:"lock_observation_timeout"`
	AcquireTimeout          string          `json:"acquire_timeout"`
	SQLTimeout              string          `json:"sql_timeout"`
	MaxConnIdleTime         string          `json:"max_conn_idle_time"`
	MaxConnLifetime         string          `json:"max_conn_lifetime"`
	MaxConnLifetimeJitter   string          `json:"max_conn_lifetime_jitter"`
	RuntimeGeneration       int64           `json:"runtime_generation"`
	Currency                string          `json:"currency"`
	Kind                    string          `json:"kind"`
	Amount                  int64           `json:"amount"`
	EntityID                int64           `json:"entity_id"`
	ClaimedAtMS             int64           `json:"claimed_at_ms"`
	InitialWalletBalance    int64           `json:"initial_wallet_balance"`
	InitialProfileVersion   int64           `json:"initial_profile_version"`
	OperationKind           string          `json:"operation_kind"`
	JournalReason           string          `json:"journal_reason"`
	OutboxType              string          `json:"outbox_type"`
	OutboxPayload           json.RawMessage `json:"outbox_payload"`
	Outcome                 json.RawMessage `json:"outcome"`
}

type temporaryDatabase struct {
	admin *pgx.Conn
	conn  *pgx.Conn
	name  string
	url   string
}

type seedData struct {
	matchID           string
	recipient         string
	competitor        string
	recipientVersion  int64
	competitorVersion int64
	generation        int64
}

func TestIntegrationD10Harness_CalibratesRealPostgresAndFixture(t *testing.T) {
	f, ctx, db, seed := setup(t)
	var state, wallet int64
	mustScan(t, ctx, db.conn, "SELECT count(*) FROM loot_claims", &state)
	mustScan(t, ctx, db.conn, "SELECT balance FROM wallets WHERE profile_id=$1 AND currency=$2", []any{&wallet}, seed.recipient, f.Currency)
	if state != 0 || wallet != f.InitialWalletBalance {
		t.Fatalf("fixture rows loot/wallet=%d/%d, want 0/%d", state, wallet, f.InitialWalletBalance)
	}
	assertSemanticJSON(t, f.Outcome, f.Outcome)

	var staged atomic.Int32
	input := claimInput(f, seed, "d10:calibration:effect-envelope", seed.recipient)
	operations := operation.NewForIntegrationTests(openPool(t, ctx, db.url, f, 2), operation.IntegrationFaults{BeforeCommit: func(context.Context, pgx.Tx, int) error {
		staged.Add(1)
		return nil
	}})
	effectReceipt, err := operations.ExecuteEffect(ctx, operation.EffectInput{
		OperationKey:       input.OperationKey,
		RequestHash:        input.RequestHash,
		Kind:               f.OperationKind,
		ExpectedGeneration: input.ExpectedGeneration,
		ExistingMatchID:    &input.MatchID,
		RequestProfileID:   &input.ProfileID,
		ExistingProfiles:   []operation.ProfileExpectation{{ProfileID: input.ProfileID, ExpectedVersion: input.ExpectedProfileVersion}},
	}, calibrationEffect{input: input, f: f})
	if err != nil || effectReceipt.Replay || staged.Load() != 1 {
		t.Fatalf("D03 calibration effect=(%+v,%v), staged=%d; want original durable envelope/none/1", effectReceipt, err, staged.Load())
	}
	assertClaimDurable(t, ctx, db.conn, f, seed, input, loot.Receipt{MatchID: input.MatchID, EntityID: input.EntityID, ProfileID: input.ProfileID, Kind: input.Kind, Amount: input.Amount, ClaimedAtMS: input.ClaimedAtMS, Operation: effectReceipt}, false)
}

func TestIntegrationD10K01_OneEntityHasOneDurableRecipientAndExactReceipt(t *testing.T) {
	f, ctx, db, seed := setup(t)
	store := newLootStore(t, ctx, db, f, operation.IntegrationFaults{})
	input := claimInput(f, seed, "d10:k01:primary", seed.recipient)
	first := mustClaim(t, ctx, store, input)
	assertClaimDurable(t, ctx, db.conn, f, seed, input, first, false)
	if first.Operation.Profiles[0].Version != 3 {
		t.Fatalf("first claim version=%d, want real 2→3", first.Operation.Profiles[0].Version)
	}
	secondEntity := input
	secondEntity.OperationKey = "d10:k01:sequential-second"
	secondEntity.RequestHash = hash(32, 0x42)
	secondEntity.EntityID++
	secondEntity.ExpectedProfileVersion = first.Operation.Profiles[0].Version
	secondEntity.ClaimedAtMS++
	second := mustClaim(t, ctx, store, secondEntity)
	assertClaimDurable(t, ctx, db.conn, f, seed, secondEntity, second, false)
	if second.Operation.Profiles[0].Version != 4 {
		t.Fatalf("second claim version=%d, want real 3→4", second.Operation.Profiles[0].Version)
	}

	replay := mustClaim(t, ctx, store, input)
	if !replay.Operation.Replay {
		t.Fatal("same-key replay did not mark its operation receipt")
	}
	assertSameClaim(t, first, replay)

	changed := input
	changed.RequestHash = append([]byte(nil), input.RequestHash...)
	changed.RequestHash[0] ^= 0xff
	if _, err := store.Claim(ctx, changed); !errors.Is(err, operation.ErrConflict) {

		t.Fatalf("changed same-key claim error=%v, want operation.ErrConflict", err)
	}

	duplicate := input
	duplicate.OperationKey = "d10:k01:new-key-duplicate"
	duplicate.RequestHash = hash(32, 0x43)
	duplicate.ExpectedProfileVersion = second.Operation.Profiles[0].Version
	if _, err := store.Claim(ctx, duplicate); !errors.Is(err, loot.ErrAlreadyClaimed) {

		t.Fatalf("new-key duplicate claim error=%v, want loot.ErrAlreadyClaimed", err)
	}
}

func TestIntegrationD10K01_ConcurrentRecipientsLeaveOneClaim(t *testing.T) {
	f, ctx, db, seed := setup(t)
	var staged atomic.Int32
	store := newLootStore(t, ctx, db, f, operation.IntegrationFaults{BeforeCommit: func(context.Context, pgx.Tx, int) error { staged.Add(1); return nil }})
	first := claimInput(f, seed, "d10:k01:race:first", seed.recipient)
	second := claimInput(f, seed, "d10:k01:race:second", seed.competitor)
	type response struct {
		input   loot.ClaimInput
		receipt loot.Receipt
		err     error
	}
	start := make(chan struct{})
	responses := make(chan response, 2)
	var ready sync.WaitGroup
	ready.Add(2)
	for _, input := range []loot.ClaimInput{first, second} {
		go func(input loot.ClaimInput) {
			ready.Done()
			<-start
			receipt, err := store.Claim(ctx, input)
			responses <- response{input: input, receipt: receipt, err: err}
		}(input)
	}
	ready.Wait()
	close(start)
	left, right := <-responses, <-responses
	responsesByOutcome := []response{left, right}
	var winner *response
	refusals := 0
	for index := range responsesByOutcome {
		got := &responsesByOutcome[index]
		switch {
		case got.err == nil:
			if winner != nil {
				t.Fatalf("two recipients committed: %s and %s", winner.input.ProfileID, got.input.ProfileID)
			}
			winner = got
		case errors.Is(got.err, loot.ErrAlreadyClaimed):
			refusals++
		default:
			t.Fatalf("concurrent claim error=%v, want one success and one ErrAlreadyClaimed", got.err)
		}
	}
	if winner == nil || refusals != 1 {
		t.Fatalf("concurrent claims winner/refusals=%v/%d, want one/one", winner != nil, refusals)
	}
	if staged.Load() != 1 {
		t.Fatalf("D03 staged effects=%d, want exactly one winner effect", staged.Load())
	}
	assertClaimDurable(t, ctx, db.conn, f, seed, winner.input, winner.receipt, false)
	assertRaceLoserUntouched(t, ctx, db.conn, f, seed, first, second, winner.input)
}

func TestIntegrationD10K01_RejectsStaleObservedProfileVersionWithoutPartialRows(t *testing.T) {
	f, ctx, db, seed := setup(t)
	input := claimInput(f, seed, "d10:k01:stale-profile-version", seed.recipient)
	mustExec(t, ctx, db.conn, "UPDATE profiles SET version=version+1 WHERE id=$1", seed.recipient)
	_, err := newLootStore(t, ctx, db, f, operation.IntegrationFaults{}).Claim(ctx, input)
	if !errors.Is(err, operation.ErrInvalidEffect) {

		t.Fatalf("stale profile version error=%v, want operation.ErrInvalidEffect", err)
	}
	assertNoClaimRows(t, ctx, db.conn, f, seed)
}

func TestIntegrationD10K02_TerminalBoundaryUsesSharedMatchLock(t *testing.T) {
	t.Run("cancellation_commits_before_new_claim", func(t *testing.T) {
		f, ctx, db, seed := setup(t)
		terminal := begin(t, ctx, db.conn)
		defer func() { _ = terminal.Rollback(context.Background()) }()
		mustScanTx(t, ctx, terminal, "SELECT id FROM matches WHERE id=$1 FOR UPDATE", new(string), seed.matchID)
		claimPID := make(chan int32, 1)
		store := newLootStore(t, ctx, db, f, operation.IntegrationFaults{AfterFence: func(ctx context.Context, tx pgx.Tx, _ int64, _ int) error {
			var pid int32
			if err := tx.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&pid); err != nil {
				return err
			}
			claimPID <- pid
			return nil
		}})
		result := make(chan error, 1)
		claimDone := make(chan struct{})
		defer func() {
			joinWorker(t, claimDone, duration(t, f.SQLTimeout, "sql_timeout"), "terminal-first claim worker")
		}()
		go func() {
			defer close(claimDone)
			_, err := store.Claim(ctx, claimInput(f, seed, "d10:k02:terminal-first", seed.recipient))
			result <- err
		}()
		var waiterPID int32
		select {
		case err := <-result:

			t.Fatalf("claim returned before the controlled match lock: %v", err)
		case waiterPID = <-claimPID:
		}
		waitForBlockedClaim(t, ctx, db.conn, waiterPID, duration(t, f.LockObservationTimeout, "lock_observation_timeout"))
		cancelMatch(t, ctx, terminal, seed.matchID)
		if err := terminal.Commit(ctx); err != nil {
			t.Fatalf("commit controlled terminal transition: %v", err)
		}
		if err := receiveError(t, result, duration(t, f.SQLTimeout, "sql_timeout"), "claim after terminal"); !errors.Is(err, loot.ErrMatchNotRunning) {

			t.Fatalf("claim after terminal error=%v, want loot.ErrMatchNotRunning", err)
		}
		assertNoClaim(t, ctx, db.conn, f, seed)
	})

	t.Run("claim_commits_before_cancellation", func(t *testing.T) {
		f, ctx, db, seed := setup(t)
		entered, release := make(chan struct{}), make(chan struct{})
		var releaseOnce sync.Once
		releaseClaim := func() { releaseOnce.Do(func() { close(release) }) }
		defer releaseClaim()
		store := newLootStore(t, ctx, db, f, operation.IntegrationFaults{BeforeCommit: func(context.Context, pgx.Tx, int) error {
			close(entered)
			<-release
			return nil
		}})
		input := claimInput(f, seed, "d10:k02:claim-first", seed.recipient)
		result := make(chan struct {
			receipt loot.Receipt
			err     error
		}, 1)
		claimDone := make(chan struct{})
		defer func() {
			releaseClaim()
			joinWorker(t, claimDone, duration(t, f.SQLTimeout, "sql_timeout"), "claim-first worker")
		}()
		go func() {
			defer close(claimDone)
			receipt, err := store.Claim(ctx, input)
			result <- struct {
				receipt loot.Receipt
				err     error
			}{receipt, err}
		}()
		select {
		case got := <-result:

			t.Fatalf("claim returned before D03 staged boundary: %v", got.err)
		case <-time.After(25 * time.Millisecond):
		}
		waitSignal(t, entered, duration(t, f.LockObservationTimeout, "lock_observation_timeout"), "D03 BeforeCommit after D10 staged claim")
		terminalDone := make(chan error, 1)
		terminalConn := openObserver(t, ctx, db.url)
		terminalWorker := make(chan struct{})
		defer func() { joinWorker(t, terminalWorker, duration(t, f.SQLTimeout, "sql_timeout"), "terminal worker") }()
		go func() {
			defer close(terminalWorker)
			terminalDone <- cancelMatchAsync(ctx, terminalConn, seed.matchID)
		}()
		requireBlocked(t, terminalDone, duration(t, f.LockObservationTimeout, "lock_observation_timeout"), "terminal transition behind D10 shared match lock")
		releaseClaim()
		got := receiveClaim(t, result, duration(t, f.SQLTimeout, "sql_timeout"), "claim before terminal")
		if got.err != nil {

			t.Fatalf("claim before terminal: %v", got.err)
		}
		if err := receiveError(t, terminalDone, duration(t, f.SQLTimeout, "sql_timeout"), "terminal after claim"); err != nil {
			t.Fatalf("terminal after claim: %v", err)
		}
		assertClaimDurable(t, ctx, db.conn, f, seed, input, got.receipt, false)
		replay := mustClaim(t, ctx, store, input)
		if !replay.Operation.Replay {
			t.Fatal("durable claim replay after terminal is not marked replay")
		}
		assertSameClaim(t, got.receipt, replay)
	})
}

func TestIntegrationD10K02_StagedRollbackAndLostCommitResponse(t *testing.T) {
	t.Run("precommit_refusal_rolls_back_every_row", func(t *testing.T) {
		f, ctx, db, seed := setup(t)
		refusal := errors.New("controlled D10 post-stage refusal")
		store := newLootStore(t, ctx, db, f, operation.IntegrationFaults{BeforeCommit: func(context.Context, pgx.Tx, int) error { return refusal }})
		if _, err := store.Claim(ctx, claimInput(f, seed, "d10:k02:rollback", seed.recipient)); !errors.Is(err, refusal) {

			t.Fatalf("post-stage refusal=%v, want controlled refusal", err)
		}
		assertNoClaim(t, ctx, db.conn, f, seed)
	})

	t.Run("lost_commit_response_replays_durable_claim", func(t *testing.T) {
		f, ctx, db, seed := setup(t)
		input := claimInput(f, seed, "d10:k02:lost-commit", seed.recipient)
		committed := 0
		store := newLootStore(t, ctx, db, f, operation.IntegrationFaults{AfterCommit: func(context.Context, int) error { committed++; return operation.ErrCommitResponseLost }})
		if _, err := store.Claim(ctx, input); !errors.Is(err, operation.ErrOutcomeUnknown) {

			t.Fatalf("lost commit response error=%v, want operation.ErrOutcomeUnknown", err)
		}
		if committed != 1 {
			t.Fatalf("lost response hook calls=%d, want 1", committed)
		}
		// A same-key claim is the public D10 recovery path; it must return the
		// exact durable claim instead of attempting a second mutation.
		replayed := mustClaim(t, ctx, newLootStore(t, ctx, db, f, operation.IntegrationFaults{}), input)
		if !replayed.Operation.Replay {
			t.Fatal("lost-commit recovery did not return replay")
		}
		assertClaimDurable(t, ctx, db.conn, f, seed, input, replayed, true)
	})
}

func TestIntegrationD10K03_ConfirmedLootSurvivesParticipantAndD21TerminalStates(t *testing.T) {
	cases := []struct {
		name  string
		after func(*testing.T, context.Context, *pgx.Conn, seedData)
	}{
		{"death", func(t *testing.T, ctx context.Context, conn *pgx.Conn, seed seedData) {
			mustExec(t, ctx, conn, "UPDATE match_participants SET state='dead', eliminated_at_ms=99 WHERE match_id=$1 AND profile_id=$2", seed.matchID, seed.recipient)
		}},
		{"logout", func(t *testing.T, ctx context.Context, conn *pgx.Conn, seed seedData) {
			mustExec(t, ctx, conn, "INSERT INTO sessions (id,profile_id,token_hash,owner_generation,created_at,ended_at,end_reason) VALUES ($1,$2,$3,$4,now(),now(),'logout')", uuid(811), seed.recipient, hash(32, 0x81), seed.generation)
		}},
		{"timeout", func(t *testing.T, ctx context.Context, conn *pgx.Conn, seed seedData) {
			mustExec(t, ctx, conn, "UPDATE match_participants SET state='dead', eliminated_at_ms=100, death_reason='timeout' WHERE match_id=$1 AND profile_id=$2", seed.matchID, seed.recipient)
		}},
		{"d21_canceled", func(t *testing.T, ctx context.Context, conn *pgx.Conn, seed seedData) {
			tx := begin(t, ctx, conn)
			defer func() { _ = tx.Rollback(context.Background()) }()
			mustScanTx(t, ctx, tx, "SELECT id FROM matches WHERE id=$1 FOR UPDATE", new(string), seed.matchID)
			cancelMatch(t, ctx, tx, seed.matchID)
			if err := tx.Commit(ctx); err != nil {
				t.Fatalf("controlled D21 terminal transaction: %v", err)
			}
		}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			f, ctx, db, seed := setup(t)
			store := newLootStore(t, ctx, db, f, operation.IntegrationFaults{})
			input := claimInput(f, seed, "d10:k03:"+test.name, seed.recipient)
			receipt := mustClaim(t, ctx, store, input)
			test.after(t, ctx, db.conn, seed)
			assertClaimDurable(t, ctx, db.conn, f, seed, input, receipt, false)
		})
	}
}

func mustClaim(t *testing.T, ctx context.Context, store *loot.Store, input loot.ClaimInput) loot.Receipt {
	t.Helper()
	receipt, err := store.Claim(ctx, input)
	if err != nil {

		t.Fatalf("Claim(%s): %v", input.OperationKey, err)
	}
	return receipt
}

func newLootStore(t *testing.T, ctx context.Context, db *temporaryDatabase, f fixture, faults operation.IntegrationFaults) *loot.Store {
	t.Helper()
	p := openPool(t, ctx, db.url, f, 4)
	return loot.New(operation.NewForIntegrationTests(p, faults))
}

func claimInput(f fixture, seed seedData, key, recipient string) loot.ClaimInput {
	expectedVersion := seed.recipientVersion
	if recipient == seed.competitor {
		expectedVersion = seed.competitorVersion
	}
	return loot.ClaimInput{OperationKey: key, RequestHash: hash(32, byte(len(key))), ExpectedGeneration: seed.generation, ExpectedProfileVersion: expectedVersion, MatchID: seed.matchID, EntityID: f.EntityID, ProfileID: recipient, Kind: f.Kind, Amount: f.Amount, ClaimedAtMS: f.ClaimedAtMS}
}

func assertClaimDurable(t *testing.T, ctx context.Context, conn *pgx.Conn, f fixture, seed seedData, input loot.ClaimInput, receipt loot.Receipt, wantReplay bool) {
	t.Helper()
	var profileID, kind, operationID, operationKey, operationKind, journalOperationID, journalProfileID, currency, reason, outboxID, outboxOperationID, outboxProfileID, outboxType string
	var entityID, amount, claimedAt, balance, delta, balanceAfter, version, outboxVersion, outboxAttempts int64
	var storedHash []byte
	var requester *string
	var storedResult, payload json.RawMessage
	mustScan(t, ctx, conn, `SELECT l.entity_id,l.profile_id,l.kind,l.amount,l.claimed_at_ms,l.operation_id,o.operation_key,o.kind,o.request_profile_id,o.request_hash,o.result
		FROM loot_claims l JOIN operations o ON o.id=l.operation_id WHERE l.match_id=$1 AND l.entity_id=$2`, []any{&entityID, &profileID, &kind, &amount, &claimedAt, &operationID, &operationKey, &operationKind, &requester, &storedHash, &storedResult}, input.MatchID, input.EntityID)
	mustScan(t, ctx, conn, "SELECT balance FROM wallets WHERE profile_id=$1 AND currency=$2", []any{&balance}, input.ProfileID, f.Currency)
	mustScan(t, ctx, conn, "SELECT operation_id,profile_id,currency,delta,balance_after,reason FROM wallet_entries WHERE operation_id=$1", []any{&journalOperationID, &journalProfileID, &currency, &delta, &balanceAfter, &reason}, operationID)
	mustScan(t, ctx, conn, "SELECT id,profile_version,type,payload,operation_id,profile_id,attempts FROM outbox_events WHERE operation_id=$1", []any{&outboxID, &outboxVersion, &outboxType, &payload, &outboxOperationID, &outboxProfileID, &outboxAttempts}, operationID)
	mustScan(t, ctx, conn, "SELECT version FROM profiles WHERE id=$1", []any{&version}, input.ProfileID)
	if entityID != input.EntityID || profileID != input.ProfileID || kind != input.Kind || amount != input.Amount || claimedAt != input.ClaimedAtMS {
		t.Fatalf("durable claim=%d/%s/%s/%d/%d, want input", entityID, profileID, kind, amount, claimedAt)
	}
	baselineVersion := seed.recipientVersion
	if input.ProfileID == seed.competitor {
		baselineVersion = seed.competitorVersion
	}
	beforeBalance := f.InitialWalletBalance + (input.ExpectedProfileVersion-baselineVersion)*input.Amount
	if balance != beforeBalance+input.Amount || delta != input.Amount || balanceAfter != balance || version != input.ExpectedProfileVersion+1 || outboxVersion != version {
		t.Fatalf("wallet/version=%d/%d/%d/%d, want %d/%d/%d/%d", balance, delta, balanceAfter, version, beforeBalance+input.Amount, input.Amount, beforeBalance+input.Amount, input.ExpectedProfileVersion+1)
	}
	if journalOperationID != operationID || journalProfileID != input.ProfileID || currency != f.Currency || reason != f.JournalReason || outboxOperationID != operationID || outboxProfileID != input.ProfileID || outboxType != f.OutboxType || outboxAttempts != 0 {
		t.Fatalf("journal/outbox durable identity mismatch")
	}
	if operationKey != input.OperationKey || operationKind != f.OperationKind || requester == nil || *requester != input.ProfileID || !reflect.DeepEqual(storedHash, input.RequestHash) {
		t.Fatalf("operation metadata does not reproduce trusted input")
	}
	var stored operation.EffectReceipt
	if err := json.Unmarshal(storedResult, &stored); err != nil {
		t.Fatalf("decode operations.result envelope: %v", err)
	}
	if stored.Format != operation.EffectReceiptFormat || stored.OperationID != operationID {
		t.Fatalf("stored D03 envelope=%+v, want format/id", stored)
	}
	assertSemanticJSON(t, stored.Outcome, expectedOutcome(f, input))
	assertSemanticJSON(t, receipt.Operation.Outcome, expectedOutcome(f, input))
	encodedReceipt, err := json.Marshal(receipt.Operation)
	if err != nil {
		t.Fatal(err)
	}
	assertSemanticJSON(t, storedResult, encodedReceipt)
	assertSemanticJSON(t, payload, expectedPayload(f, input))
	if receipt.Operation.Replay != wantReplay || receipt.MatchID != input.MatchID || receipt.EntityID != input.EntityID || receipt.ProfileID != input.ProfileID || receipt.Kind != input.Kind || receipt.Amount != input.Amount || receipt.ClaimedAtMS != input.ClaimedAtMS || receipt.Operation.OperationID != operationID {
		t.Fatalf("public receipt does not reproduce durable claim")
	}
	if len(receipt.Operation.Profiles) != 1 || receipt.Operation.Profiles[0].ProfileID != input.ProfileID || receipt.Operation.Profiles[0].Version != version || len(receipt.Operation.Profiles[0].Outboxes) != 1 {
		t.Fatalf("D03 receipt does not contain one versioned profile/outbox")
	}
	if receipt.Operation.Profiles[0].Outboxes[0].Type != f.OutboxType {
		t.Fatalf("receipt outbox type=%q, want %q", receipt.Operation.Profiles[0].Outboxes[0].Type, f.OutboxType)
	}
	if receipt.Operation.Profiles[0].Outboxes[0].ID == "" || receipt.Operation.Profiles[0].Outboxes[0].ID != outboxID {
		t.Fatal("receipt outbox ID does not match stored outbox")
	}
	assertSemanticJSON(t, receipt.Operation.Profiles[0].Outboxes[0].Payload, payload)
}

func expectedOutcome(f fixture, input loot.ClaimInput) json.RawMessage {
	return json.RawMessage(fmt.Sprintf(`{"match_id":%q,"entity_id":%d,"profile_id":%q,"kind":%q,"amount":%d,"claimed_at_ms":%d}`, input.MatchID, input.EntityID, input.ProfileID, input.Kind, input.Amount, input.ClaimedAtMS))
}

func expectedPayload(f fixture, input loot.ClaimInput) json.RawMessage {
	return json.RawMessage(fmt.Sprintf(`{"currency":%q,"delta":%d,"source":"loot"}`, f.Currency, input.Amount))
}

// calibrationEffect verifies this suite's PostgreSQL and receipt assertions
// against the operation transaction boundary.
type calibrationEffect struct {
	input loot.ClaimInput
	f     fixture
}

func (e calibrationEffect) Apply(ctx context.Context, tx pgx.Tx, effect operation.EffectContext) (operation.EffectResult, error) {
	var balance int64
	if err := tx.QueryRow(ctx, "SELECT balance FROM wallets WHERE profile_id=$1 AND currency=$2 FOR UPDATE", e.input.ProfileID, e.f.Currency).Scan(&balance); err != nil {
		return operation.EffectResult{}, err
	}
	after := balance + e.input.Amount
	if _, err := tx.Exec(ctx, "INSERT INTO loot_claims (match_id,entity_id,profile_id,kind,amount,operation_id,claimed_at_ms) VALUES ($1,$2,$3,$4,$5,$6,$7)", e.input.MatchID, e.input.EntityID, e.input.ProfileID, e.input.Kind, e.input.Amount, effect.OperationID, e.input.ClaimedAtMS); err != nil {
		return operation.EffectResult{}, err
	}
	if _, err := tx.Exec(ctx, "UPDATE wallets SET balance=$1 WHERE profile_id=$2 AND currency=$3", after, e.input.ProfileID, e.f.Currency); err != nil {
		return operation.EffectResult{}, err
	}
	if _, err := tx.Exec(ctx, "INSERT INTO wallet_entries (operation_id,profile_id,currency,delta,balance_after,reason,created_at) VALUES ($1,$2,$3,$4,$5,$6,$7)", effect.OperationID, e.input.ProfileID, e.f.Currency, e.input.Amount, after, e.f.JournalReason, effect.Now); err != nil {
		return operation.EffectResult{}, err
	}
	return operation.EffectResult{Outcome: expectedOutcome(e.f, e.input), VersionWrites: []operation.VersionWrite{{ProfileID: e.input.ProfileID, ExpectedVersion: e.input.ExpectedProfileVersion, Version: e.input.ExpectedProfileVersion + 1}}, Outbox: []operation.OutboxDescriptor{{ProfileID: e.input.ProfileID, ProfileVersion: e.input.ExpectedProfileVersion + 1, Type: e.f.OutboxType, Payload: expectedPayload(e.f, e.input)}}}, nil
}

func assertSameClaim(t *testing.T, first, replay loot.Receipt) {
	t.Helper()
	if first.MatchID != replay.MatchID || first.EntityID != replay.EntityID || first.ProfileID != replay.ProfileID || first.Kind != replay.Kind || first.Amount != replay.Amount || first.ClaimedAtMS != replay.ClaimedAtMS || first.Operation.OperationID != replay.Operation.OperationID {
		t.Fatal("replay claim receipt differs from original")
	}
	assertSemanticJSON(t, first.Operation.Outcome, replay.Operation.Outcome)
}

func assertNoClaim(t *testing.T, ctx context.Context, conn *pgx.Conn, f fixture, seed seedData) {
	t.Helper()
	var claims, operations, journals, outboxes int64
	var balance, version int64
	mustScan(t, ctx, conn, "SELECT count(*) FROM loot_claims", &claims)
	mustScan(t, ctx, conn, "SELECT count(*) FROM operations", &operations)
	mustScan(t, ctx, conn, "SELECT count(*) FROM wallet_entries", &journals)
	mustScan(t, ctx, conn, "SELECT count(*) FROM outbox_events", &outboxes)
	mustScan(t, ctx, conn, "SELECT balance FROM wallets WHERE profile_id=$1 AND currency=$2", []any{&balance}, seed.recipient, f.Currency)
	mustScan(t, ctx, conn, "SELECT version FROM profiles WHERE id=$1", []any{&version}, seed.recipient)
	if claims != 0 || operations != 1 || journals != 0 || outboxes != 0 || balance != f.InitialWalletBalance || version != seed.recipientVersion {
		t.Fatalf("partial durable claim rows=%d/%d/%d/%d balance/version=%d/%d", claims, operations, journals, outboxes, balance, version)
	}
}

func assertNoClaimRows(t *testing.T, ctx context.Context, conn *pgx.Conn, f fixture, seed seedData) {
	t.Helper()
	var claims, operations, journals, outboxes, balance int64
	mustScan(t, ctx, conn, "SELECT count(*) FROM loot_claims", &claims)
	mustScan(t, ctx, conn, "SELECT count(*) FROM operations", &operations)
	mustScan(t, ctx, conn, "SELECT count(*) FROM wallet_entries", &journals)
	mustScan(t, ctx, conn, "SELECT count(*) FROM outbox_events", &outboxes)
	mustScan(t, ctx, conn, "SELECT balance FROM wallets WHERE profile_id=$1 AND currency=$2", []any{&balance}, seed.recipient, f.Currency)
	if claims != 0 || operations != 1 || journals != 0 || outboxes != 0 || balance != f.InitialWalletBalance {
		t.Fatalf("stale-version refusal left durable rows=%d/%d/%d/%d balance=%d", claims, operations, journals, outboxes, balance)
	}
}

func assertRaceLoserUntouched(t *testing.T, ctx context.Context, conn *pgx.Conn, f fixture, seed seedData, first, second, winner loot.ClaimInput) {
	t.Helper()
	loser := first
	if winner.ProfileID == first.ProfileID {
		loser = second
	}
	var claims, operations, journals, outboxes, balance, version int64
	mustScan(t, ctx, conn, "SELECT count(*) FROM loot_claims WHERE match_id=$1 AND entity_id=$2", []any{&claims}, winner.MatchID, winner.EntityID)
	mustScan(t, ctx, conn, "SELECT count(*) FROM operations WHERE operation_key IN ($1,$2)", []any{&operations}, first.OperationKey, second.OperationKey)
	mustScan(t, ctx, conn, "SELECT count(*) FROM wallet_entries WHERE profile_id=$1", []any{&journals}, loser.ProfileID)
	mustScan(t, ctx, conn, "SELECT count(*) FROM outbox_events WHERE profile_id=$1", []any{&outboxes}, loser.ProfileID)
	mustScan(t, ctx, conn, "SELECT balance,version FROM wallets JOIN profiles ON profiles.id=wallets.profile_id WHERE wallets.profile_id=$1 AND currency=$2", []any{&balance, &version}, loser.ProfileID, f.Currency)
	expectedVersion := seed.recipientVersion
	if loser.ProfileID == seed.competitor {
		expectedVersion = seed.competitorVersion
	}
	if claims != 1 || operations != 1 || journals != 0 || outboxes != 0 || balance != f.InitialWalletBalance || version != expectedVersion {
		t.Fatalf("race loser effects claim/op/journal/outbox/balance/version=%d/%d/%d/%d/%d/%d", claims, operations, journals, outboxes, balance, version)
	}
}

// The fixture's values are deliberately decoded as json.Number so a float64
// round-trip cannot hide loss of exact integer wallet/entity values. Object key
// order is irrelevant; arrays remain compared in their stored order.
func assertSemanticJSON(t *testing.T, got, want json.RawMessage) {
	t.Helper()
	decode := func(raw json.RawMessage) any {
		decoder := json.NewDecoder(strings.NewReader(string(raw)))
		decoder.UseNumber()
		var value any
		if err := decoder.Decode(&value); err != nil {
			t.Fatalf("decode JSON: %v", err)
		}
		return value
	}
	if !reflect.DeepEqual(decode(got), decode(want)) {
		t.Fatalf("semantic JSON differs: got=%s want=%s", got, want)
	}
}

func setup(t *testing.T) (fixture, context.Context, *temporaryDatabase, seedData) {
	t.Helper()
	f := loadFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), duration(t, f.Timeout, "timeout"))
	t.Cleanup(cancel)
	db := migratedDB(t, ctx, f)
	return f, ctx, db, seed(t, ctx, db.conn, f)
}

func loadFixture(t *testing.T) fixture {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	data, err := os.ReadFile(filepath.Clean(filepath.Join(filepath.Dir(file), "../../../../tests/fixtures/D10/loot-claim-contract.json")))
	if err != nil {
		t.Fatal(err)
	}
	var f fixture
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	if f.Version != "d10-loot-claim-v1" || f.TemporaryDatabasePrefix != "bombers_d10_" || f.Amount <= 0 || f.InitialProfileVersion < 1 {
		t.Fatalf("invalid D10 fixture")
	}
	return f
}

func migratedDB(t *testing.T, ctx context.Context, f fixture) *temporaryDatabase {
	t.Helper()
	base := os.Getenv(databaseURLEnv)
	if base == "" {
		t.Fatalf("%s is required", databaseURLEnv)
	}
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatalf("connect admin: %v", err)
	}
	name := f.TemporaryDatabasePrefix + randomSuffix(t)
	if _, err = admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		_ = admin.Close(ctx)
		t.Fatalf("create isolated database: %v", err)
	}
	dsn := dbURL(t, base, name)
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		_, _ = admin.Exec(ctx, "DROP DATABASE "+pgx.Identifier{name}.Sanitize())
		_ = admin.Close(ctx)
		t.Fatalf("connect isolated database: %v", err)
	}
	db := &temporaryDatabase{admin: admin, conn: conn, name: name, url: dsn}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), duration(t, f.CleanupTimeout, "cleanup_timeout"))
		defer cancel()
		if err := db.conn.Close(cleanup); err != nil {
			t.Errorf("close isolated database: %v", err)
		}
		if _, err := db.admin.Exec(cleanup, "DROP DATABASE "+pgx.Identifier{db.name}.Sanitize()); err != nil {
			t.Errorf("drop isolated database %s: %v", db.name, err)
		}
		if err := db.admin.Close(cleanup); err != nil {
			t.Errorf("close database admin: %v", err)
		}
	})
	goose := os.Getenv("GOOSE_BIN")
	if goose == "" {
		goose = "goose"
	}
	root := serverRoot(t)
	command := exec.CommandContext(ctx, goose, "-dir", filepath.Join(root, "db/migrations"), "postgres", "up")
	command.Dir, command.Env = root, gooseEnv(dsn)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("apply D01 migrations: %v\n%s", err, redact(string(output), dsn))
	}
	return db
}

func seed(t *testing.T, ctx context.Context, conn *pgx.Conn, f fixture) seedData {
	t.Helper()
	now := time.Now().UTC()
	recipient, competitor, matchID, operationID := uuid(1), uuid(2), uuid(3), uuid(4)
	mustExec(t, ctx, conn, "INSERT INTO catalog_entities (code,kind) VALUES ('joe','character'),('arena','map')")
	mustExec(t, ctx, conn, "INSERT INTO content_releases (id,manifest,sha256,created_at) VALUES ('d10-release','{}'::jsonb,$1,$2)", hash(32, 0x10), now)
	mustExec(t, ctx, conn, "INSERT INTO operations (id,operation_key,kind,request_hash,result,created_at) VALUES ($1,'d10:seed','seed',$2,'{}'::jsonb,$3)", operationID, hash(32, 0x11), now)
	tx := begin(t, ctx, conn)
	for index, profileID := range []string{recipient, competitor} {
		nickname := fmt.Sprintf("d10-%d", index)
		mustExecTx(t, ctx, tx, "INSERT INTO profiles (id,nickname_display,nickname_key,selected_character_code,experience,level,version,created_at,updated_at) VALUES ($1,$2,$2,'joe',0,1,$3,$4,$4)", profileID, nickname, f.InitialProfileVersion, now)
		mustExecTx(t, ctx, tx, "INSERT INTO profile_characters (profile_id,character_code,acquired_operation_id,acquired_at) VALUES ($1,'joe',$2,$3)", profileID, operationID, now)
		mustExecTx(t, ctx, tx, "INSERT INTO wallets (profile_id,currency,balance) VALUES ($1,$2,$3)", profileID, f.Currency, f.InitialWalletBalance)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit profile seed transaction: %v", err)
	}
	mustExec(t, ctx, conn, "INSERT INTO runtime_control (id,generation,instance_id,started_at,state) VALUES (1,$1,$2,$3,'serving')", f.RuntimeGeneration, uuid(5), now)
	mustExec(t, ctx, conn, "INSERT INTO matches (id,room_id,owner_generation,content_release_id,map_code,random_seed,state,started_at) VALUES ($1,$2,$3,'d10-release','arena',$4,'running',$5)", matchID, uuid(6), f.RuntimeGeneration, hash(32, 0x12), now)
	for slot, profileID := range []string{recipient, competitor} {
		mustExec(t, ctx, conn, "INSERT INTO match_participants (match_id,profile_id,slot,state,ready_revision,character_code,loadout_snapshot,entry_energy,awarded_xp) VALUES ($1,$2,$3,'playing',1,'joe','{}'::jsonb,3,0)", matchID, profileID, slot)
	}
	var recipientVersion, competitorVersion int64
	mustScan(t, ctx, conn, "SELECT version FROM profiles WHERE id=$1", []any{&recipientVersion}, recipient)
	mustScan(t, ctx, conn, "SELECT version FROM profiles WHERE id=$1", []any{&competitorVersion}, competitor)
	return seedData{matchID: matchID, recipient: recipient, competitor: competitor, recipientVersion: recipientVersion, competitorVersion: competitorVersion, generation: f.RuntimeGeneration}
}

func openPool(t *testing.T, ctx context.Context, dsn string, f fixture, max int32) *storagepool.Pool {
	t.Helper()
	pool, err := storagepool.Open(ctx, storagepool.Config{ConnectionString: dsn, MaxConns: max, MaxConnIdleTime: duration(t, f.MaxConnIdleTime, "max_conn_idle_time"), MaxConnLifetime: duration(t, f.MaxConnLifetime, "max_conn_lifetime"), MaxConnLifetimeJitter: duration(t, f.MaxConnLifetimeJitter, "max_conn_lifetime_jitter"), AcquireTimeout: duration(t, f.AcquireTimeout, "acquire_timeout"), SQLTimeout: duration(t, f.SQLTimeout, "sql_timeout")})
	if err != nil {
		t.Fatalf("open D02 pool: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}
func begin(t *testing.T, ctx context.Context, conn *pgx.Conn) pgx.Tx {
	t.Helper()
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatalf("begin transaction: %v", err)
	}
	return tx
}
func cancelMatch(t *testing.T, ctx context.Context, tx pgx.Tx, matchID string) {
	t.Helper()
	if _, err := tx.Exec(ctx, "UPDATE matches SET state='canceled', ended_at=now(), finish_reason='d21_controlled' WHERE id=$1", matchID); err != nil {
		t.Fatalf("controlled terminal transition: %v", err)
	}
}
func cancelMatchAsync(ctx context.Context, conn *pgx.Conn, matchID string) error {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(ctx, "UPDATE matches SET state='canceled', ended_at=now(), finish_reason='d21_controlled' WHERE id=$1", matchID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
func openObserver(t *testing.T, ctx context.Context, dsn string) *pgx.Conn {
	t.Helper()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("open observer: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return conn
}
func waitForBlockedClaim(t *testing.T, ctx context.Context, conn *pgx.Conn, pid int32, timeout time.Duration) {
	t.Helper()
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		var blocked bool
		if err := conn.QueryRow(ctx, "SELECT cardinality(pg_blocking_pids($1)) > 0", pid).Scan(&blocked); err != nil {
			t.Fatal(err)
		}
		if blocked {
			return
		}
		select {
		case <-deadline.C:
			t.Fatal("claim did not wait behind real terminal match lock")
		case <-ticker.C:
		}
	}
}
func mustExec(t *testing.T, ctx context.Context, conn *pgx.Conn, query string, args ...any) {
	t.Helper()
	if _, err := conn.Exec(ctx, query, args...); err != nil {
		t.Fatalf("SQL: %v", err)
	}
}
func mustExecTx(t *testing.T, ctx context.Context, tx pgx.Tx, query string, args ...any) {
	t.Helper()
	if _, err := tx.Exec(ctx, query, args...); err != nil {
		t.Fatalf("transaction SQL: %v", err)
	}
}
func mustScan(t *testing.T, ctx context.Context, conn *pgx.Conn, query string, destination any, args ...any) {
	t.Helper()
	if values, ok := destination.([]any); ok {
		if err := conn.QueryRow(ctx, query, args...).Scan(values...); err != nil {
			t.Fatalf("scan: %v", err)
		}
		return
	}
	if err := conn.QueryRow(ctx, query, args...).Scan(destination); err != nil {
		t.Fatalf("scan: %v", err)
	}
}
func mustScanTx(t *testing.T, ctx context.Context, tx pgx.Tx, query string, destination any, args ...any) {
	t.Helper()
	if err := tx.QueryRow(ctx, query, args...).Scan(destination); err != nil {
		t.Fatalf("tx scan: %v", err)
	}
}
func receiveError(t *testing.T, ch <-chan error, timeout time.Duration, name string) error {
	t.Helper()
	select {
	case err := <-ch:
		return err
	case <-time.After(timeout):
		t.Fatalf("%s timeout", name)
		return nil
	}
}
func receiveClaim(t *testing.T, ch <-chan struct {
	receipt loot.Receipt
	err     error
}, timeout time.Duration, name string) struct {
	receipt loot.Receipt
	err     error
} {
	t.Helper()
	select {
	case result := <-ch:
		return result
	case <-time.After(timeout):
		t.Fatalf("%s timeout", name)
		return struct {
			receipt loot.Receipt
			err     error
		}{}
	}
}
func waitSignal(t *testing.T, ch <-chan struct{}, timeout time.Duration, name string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(timeout):
		t.Fatalf("%s timeout", name)
	}
}
func requireBlocked(t *testing.T, ch <-chan error, timeout time.Duration, name string) {
	t.Helper()
	select {
	case err := <-ch:
		t.Fatalf("%s returned early: %v", name, err)
	case <-time.After(timeout):
	}
}
func joinWorker(t *testing.T, done <-chan struct{}, timeout time.Duration, name string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(timeout):
		t.Errorf("%s did not join", name)
	}
}
func duration(t *testing.T, value, name string) time.Duration {
	t.Helper()
	parsed, err := time.ParseDuration(value)
	if err != nil || parsed <= 0 {
		t.Fatalf("duration %s: %v", name, err)
	}
	return parsed
}
func serverRoot(t *testing.T) string {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	return filepath.Clean(filepath.Join(filepath.Dir(file), "../../.."))
}
func gooseEnv(dsn string) []string {
	values := make([]string, 0, len(os.Environ())+1)
	for _, value := range os.Environ() {
		if !strings.HasPrefix(value, "GOOSE_DBSTRING=") {
			values = append(values, value)
		}
	}
	return append(values, "GOOSE_DBSTRING="+dsn)
}
func randomSuffix(t *testing.T) string {
	t.Helper()
	bytes := make([]byte, 8)
	if _, err := rand.Read(bytes); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(bytes)
}
func dbURL(t *testing.T, base, name string) string {
	t.Helper()
	parsed, err := url.Parse(base)
	if err != nil || parsed.Host == "" {
		t.Fatal("invalid TEST_DATABASE_URL")
	}
	parsed.Path, parsed.RawPath = "/"+name, ""
	return parsed.String()
}
func redact(value, dsn string) string { return strings.ReplaceAll(value, dsn, "[TEST_DATABASE_URL]") }
func hash(length int, fill byte) []byte {
	result := make([]byte, length)
	for index := range result {
		result[index] = fill
	}
	return result
}
func uuid(number int) string { return fmt.Sprintf("00000000-0000-0000-0000-%012x", number) }
