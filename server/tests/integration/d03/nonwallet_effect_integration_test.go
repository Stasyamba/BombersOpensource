//go:build integration

package d03_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type nonwalletFixture struct {
	RuntimeGeneration int64 `json:"runtime_generation"`
	Operation         struct {
		RequestHashBytes int             `json:"request_hash_bytes"`
		RequestHashByte  int             `json:"request_hash_byte"`
		Kind             string          `json:"kind"`
		Outcome          json.RawMessage `json:"outcome"`
	} `json:"operation"`
	Profile struct {
		InitialVersion      int64      `json:"initial_version"`
		VersionAfter        int64      `json:"version_after"`
		EnergyUnits         int64      `json:"energy_units"`
		EnergyReservedUnits int        `json:"energy_reserved_units"`
		EnergyRegenAnchorAt *time.Time `json:"energy_regen_anchor_at"`
	} `json:"profile"`
	Match struct {
		State            string `json:"state"`
		ParticipantState string `json:"participant_state"`
		ReadyRevision    int    `json:"ready_revision"`
		EntryEnergy      int    `json:"entry_energy"`
	} `json:"match"`
	ReserveEffect struct {
		Units                    int        `json:"units"`
		EnergyUnitsAfter         int64      `json:"energy_units_after"`
		EnergyReservedUnitsAfter int        `json:"energy_reserved_units_after"`
		ReservationState         string     `json:"reservation_state"`
		ReservationClosedAt      *time.Time `json:"reservation_closed_at"`
		EnergyEntryUnitsDelta    int64      `json:"energy_entry_units_delta"`
		EnergyEntryReservedDelta int        `json:"energy_entry_reserved_delta"`
		Reason                   string     `json:"reason"`
		WalletRows               int        `json:"wallet_rows"`
		WalletEntryRows          int        `json:"wallet_entry_rows"`
	} `json:"reserve_effect"`
	Outbox struct {
		Type    string          `json:"type"`
		Payload json.RawMessage `json:"payload"`
	} `json:"outbox"`
}

func TestIntegrationD03Effect_NonWalletReservationReplayAndConflict(t *testing.T) {
	f, ctx, db, seed := setupNonWalletReservation(t)
	input, effect := reservationInput(seed, "effect:energy:replay"), reservationEffect(seed)
	store := operation.New(openPool(t, ctx, db.url, f, 2))
	first, err := store.ExecuteEffect(ctx, input, effect)
	if err != nil {
		t.Fatalf("ExecuteEffect reservation: %v", err)
	}
	replayed, err := store.ExecuteEffect(ctx, input, effect)
	if err != nil || !replayed.Replay {
		t.Fatalf("same-key reservation replay = (%+v, %v), want durable replay", replayed, err)
	}
	assertSameEffectReceipt(t, first, replayed)
	changed := input
	changed.RequestHash = append([]byte(nil), input.RequestHash...)
	changed.RequestHash[0] ^= 0xff
	if _, err := store.ExecuteEffect(ctx, changed, effect); !errors.Is(err, operation.ErrConflict) {
		t.Fatalf("changed non-wallet request error=%v, want ErrConflict", err)
	}
	assertReservationDurable(t, ctx, db.conn, seed, input, first)
}

func TestIntegrationD03Effect_NonWalletReservationRollsBack(t *testing.T) {
	f, ctx, db, seed := setupNonWalletReservation(t)
	input := reservationInput(seed, "effect:energy:rollback")
	refusal := errors.New("reserve rejected after staged domain rows")
	effect := reservationEffect(seed)
	effect.errAfterWrite = refusal
	_, err := operation.New(openPool(t, ctx, db.url, f, 2)).ExecuteEffect(ctx, input, effect)
	if !errors.Is(err, refusal) {
		t.Fatalf("reservation rollback error=%v, want refusal", err)
	}
	assertNoReservationEffect(t, ctx, db.conn, seed)
}

func TestIntegrationD03Effect_NonWalletReservationRetriesWholeTransaction(t *testing.T) {
	f, ctx, db, seed := setupNonWalletReservation(t)
	input, effect := reservationInput(seed, "effect:energy:retry"), reservationEffect(seed)
	attempts := 0
	faults := operation.IntegrationFaults{BeforeCommit: func(context.Context, pgx.Tx, int) error {
		attempts++
		if attempts < f.RetryAttemptsTotal {
			return &pgconn.PgError{Code: "40001", Message: "controlled non-wallet retry"}
		}
		return nil
	}}
	result, err := operation.NewForIntegrationTests(openPool(t, ctx, db.url, f, 2), faults).ExecuteEffect(ctx, input, effect)
	if err != nil || attempts != f.RetryAttemptsTotal {
		t.Fatalf("non-wallet retry result=(%+v,%v), attempts=%d, want success/3", result, err, attempts)
	}
	assertReservationDurable(t, ctx, db.conn, seed, input, result)
}

func TestIntegrationD03Effect_NonWalletReservationLostCommitResolves(t *testing.T) {
	f, ctx, db, seed := setupNonWalletReservation(t)
	input, effect := reservationInput(seed, "effect:energy:lost-commit"), reservationEffect(seed)
	afterCommit := 0
	faults := operation.IntegrationFaults{AfterCommit: func(context.Context, int) error {
		afterCommit++
		assertReservationCommittedRows(t, ctx, db.conn, seed, input.OperationKey)
		return operation.ErrCommitResponseLost
	}}
	store := operation.NewForIntegrationTests(openPool(t, ctx, db.url, f, 2), faults)
	if _, err := store.ExecuteEffect(ctx, input, effect); !errors.Is(err, operation.ErrOutcomeUnknown) || afterCommit != 1 {
		t.Fatalf("lost non-wallet COMMIT=(%v,%d), want unknown/1", err, afterCommit)
	}
	result, err := store.ResolveEffect(ctx, input.OperationKey)
	if err != nil {
		t.Fatalf("Resolve non-wallet receipt: %v", err)
	}
	assertReservationDurable(t, ctx, db.conn, seed, input, result)
}

func TestIntegrationD03Effect_NonWalletReservationGenerationFence(t *testing.T) {
	f, ctx, db, seed := setupNonWalletReservation(t)
	input, effect := reservationInput(seed, "effect:energy:fenced"), reservationEffect(seed)
	begun, release := make(chan struct{}), make(chan struct{})
	faults := operation.IntegrationFaults{AfterBegin: func(ctx context.Context, tx pgx.Tx, _ int) error {
		assertRealTx(t, ctx, tx, "non-wallet BeginTx")
		close(begun)
		<-release
		return nil
	}}
	result := make(chan error, 1)
	go func() {
		_, err := operation.NewForIntegrationTests(openPool(t, ctx, db.url, f, 2), faults).ExecuteEffect(ctx, input, effect)
		result <- err
	}()
	waitSignal(t, begun, duration(t, f.BeginObservation, "begin_observation_timeout"), "non-wallet BeginTx")
	mustExec(t, ctx, db.conn, "UPDATE runtime_control SET generation=generation+1 WHERE id=1")
	close(release)
	if err := receiveError(t, result, duration(t, f.BeginObservation, "begin_observation_timeout"), "non-wallet stale ExecuteEffect"); !errors.Is(err, operation.ErrStaleGeneration) {
		t.Fatalf("non-wallet changed generation error=%v, want ErrStaleGeneration", err)
	}
	assertNoReservationEffect(t, ctx, db.conn, seed)
}

func TestIntegrationD03Effect_NonWalletReservation40P01Ceiling(t *testing.T) {
	f, ctx, db, seed := setupNonWalletReservation(t)
	input, effect := reservationInput(seed, "effect:energy:40p01-ceiling"), reservationEffect(seed)
	attempts := 0
	faults := operation.IntegrationFaults{BeforeCommit: func(context.Context, pgx.Tx, int) error {
		attempts++
		return &pgconn.PgError{Code: "40P01", Message: "controlled non-wallet deadlock"}
	}}
	_, err := operation.NewForIntegrationTests(openPool(t, ctx, db.url, f, 2), faults).ExecuteEffect(ctx, input, effect)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "40P01" || attempts != f.RetryAttemptsTotal {
		t.Fatalf("40P01 ceiling error=%v attempts=%d, want final 40P01 after %d", err, attempts, f.RetryAttemptsTotal)
	}
	assertNoReservationEffect(t, ctx, db.conn, seed)
}

func TestIntegrationD03Effect_NonWalletReservationCanceledBeginCleansUp(t *testing.T) {
	f, ctx, db, seed := setupNonWalletReservation(t)
	p := openPool(t, ctx, db.url, f, 1)
	begun := make(chan struct{})
	faults := operation.IntegrationFaults{AfterBegin: func(ctx context.Context, tx pgx.Tx, _ int) error {
		assertRealTx(t, ctx, tx, "non-wallet cancel BeginTx")
		close(begun)
		<-ctx.Done()
		return ctx.Err()
	}}
	callCtx, cancel := context.WithCancel(ctx)
	result := make(chan error, 1)
	go func() {
		_, err := operation.NewForIntegrationTests(p, faults).ExecuteEffect(callCtx, reservationInput(seed, "effect:energy:cancel"), reservationEffect(seed))
		result <- err
	}()
	waitSignal(t, begun, duration(t, f.BeginObservation, "begin_observation_timeout"), "non-wallet BeginTx")
	cancel()
	if err := receiveError(t, result, duration(t, f.BeginObservation, "begin_observation_timeout"), "non-wallet canceled effect"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel error=%v", err)
	}
	lease, err := p.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire after non-wallet cancellation: %v", err)
	}
	lease.Release()
}

func TestIntegrationD03Effect_NonWalletReservationFenceBlocksTakeover(t *testing.T) {
	f, ctx, db, seed := setupNonWalletReservation(t)
	fenced, release := make(chan struct{}), make(chan struct{})
	faults := operation.IntegrationFaults{AfterFence: func(ctx context.Context, tx pgx.Tx, generation int64, _ int) error {
		assertRealTx(t, ctx, tx, "non-wallet FOR SHARE")
		if generation != seed.generation {
			t.Fatalf("fence generation=%d, want %d", generation, seed.generation)
		}
		close(fenced)
		<-release
		return nil
	}}
	type response struct {
		receipt operation.EffectReceipt
		err     error
	}
	result := make(chan response, 1)
	go func() {
		receipt, err := operation.NewForIntegrationTests(openPool(t, ctx, db.url, f, 2), faults).ExecuteEffect(ctx, reservationInput(seed, "effect:energy:takeover"), reservationEffect(seed))
		result <- response{receipt, err}
	}()
	waitSignal(t, fenced, duration(t, f.FenceObservation, "fence_observation_timeout"), "non-wallet FOR SHARE")
	observer := openObserver(t, ctx, db.url)
	takeover := make(chan error, 1)
	go func() {
		_, err := observer.Exec(ctx, "UPDATE runtime_control SET generation=generation+1 WHERE id=1")
		takeover <- err
	}()
	requireBlocked(t, takeover, duration(t, f.FenceObservation, "fence_observation_timeout"), "non-wallet generation takeover")
	close(release)
	got := <-result
	if got.err != nil {
		t.Fatalf("fenced non-wallet effect: %v", got.err)
	}
	if err := receiveError(t, takeover, duration(t, f.BeginObservation, "begin_observation_timeout"), "takeover after non-wallet commit"); err != nil {
		t.Fatal(err)
	}
}

func TestIntegrationD03Effect_LegacyAndGenericEntryPointsShareContract(t *testing.T) {
	t.Run("legacy_wallet_adapter", func(t *testing.T) {
		f, ctx, db, seed := setup(t)
		request := requestFor(f, seed, "effect:common-kernel:legacy")
		fences := 0
		store := operation.NewForIntegrationTests(openPool(t, ctx, db.url, f, 2), operation.IntegrationFaults{AfterFence: func(ctx context.Context, tx pgx.Tx, generation int64, _ int) error {
			assertRealTx(t, ctx, tx, "legacy common-kernel fence")
			if generation != seed.generation {
				t.Fatalf("legacy fence generation=%d, want %d", generation, seed.generation)
			}
			fences++
			return nil
		}})
		first, err := store.Execute(ctx, request)
		if err != nil || first.Replay {
			t.Fatalf("legacy first Execute=(%+v,%v), want non-replay success", first, err)
		}
		replayed, err := store.Execute(ctx, request)
		if err != nil || !replayed.Replay {
			t.Fatalf("legacy replay=(%+v,%v), want replay success", replayed, err)
		}
		resolved, err := store.Resolve(ctx, request.OperationKey)
		if err != nil || resolved.Replay {
			t.Fatalf("legacy Resolve=(%+v,%v), want non-replay receipt", resolved, err)
		}
		if fences != 2 {
			t.Fatalf("legacy fenced transaction attempts=%d, want 2", fences)
		}
		assertSameReceipt(t, first, replayed)
		assertSameReceipt(t, first, resolved)
		assertJSON(t, first.Outcome, request.Outcome)
	})

	t.Run("generic_effect_adapter", func(t *testing.T) {
		f, ctx, db, seed := setupNonWalletReservation(t)
		input, effect := reservationInput(seed, "effect:common-kernel:generic"), reservationEffect(seed)
		fences := 0
		store := operation.NewForIntegrationTests(openPool(t, ctx, db.url, f, 2), operation.IntegrationFaults{AfterFence: func(ctx context.Context, tx pgx.Tx, generation int64, _ int) error {
			assertRealTx(t, ctx, tx, "generic common-kernel fence")
			if generation != seed.generation {
				t.Fatalf("generic fence generation=%d, want %d", generation, seed.generation)
			}
			fences++
			return nil
		}})
		first, err := store.ExecuteEffect(ctx, input, effect)
		if err != nil || first.Replay {
			t.Fatalf("generic first ExecuteEffect=(%+v,%v), want non-replay success", first, err)
		}
		replayed, err := store.ExecuteEffect(ctx, input, effect)
		if err != nil || !replayed.Replay {
			t.Fatalf("generic replay=(%+v,%v), want replay success", replayed, err)
		}
		resolved, err := store.ResolveEffect(ctx, input.OperationKey)
		if err != nil || resolved.Replay {
			t.Fatalf("generic ResolveEffect=(%+v,%v), want non-replay receipt", resolved, err)
		}
		if fences != 2 {
			t.Fatalf("generic fenced transaction attempts=%d, want 2", fences)
		}
		assertSameEffectReceipt(t, first, replayed)
		assertSameEffectReceipt(t, first, resolved)
		assertJSON(t, first.Outcome, seed.contract.Operation.Outcome)
	})
}

func TestIntegrationD03Effect_NonWalletFreshProfileIsDeclared(t *testing.T) {
	f := loadFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), duration(t, f.Timeout, "timeout"))
	t.Cleanup(cancel)
	db := migratedDB(t, ctx, f)
	profileID := uuid(90)
	now := time.Now().UTC()
	mustExec(t, ctx, db.conn, "INSERT INTO catalog_entities (code,kind) VALUES ('joe','character')")
	mustExec(t, ctx, db.conn, "INSERT INTO runtime_control (id,generation,instance_id,started_at,state) VALUES (1,2,$1,$2,'serving')", uuid(91), now)
	input := operation.EffectInput{OperationKey: "effect:fresh-profile", RequestHash: hash(32, 0x90), Kind: "test.profile.create", ExpectedGeneration: 2, RequestProfileID: &profileID}
	store := operation.New(openPool(t, ctx, db.url, f, 2))
	result, err := store.ExecuteEffect(ctx, input, freshProfileEffect{profileID: profileID})
	if err != nil {
		t.Fatalf("fresh profile effect: %v", err)
	}
	replayed, err := store.ExecuteEffect(ctx, input, freshProfileEffect{profileID: profileID})
	if err != nil || !replayed.Replay {
		t.Fatalf("fresh profile replay=(%+v,%v), want durable replay", replayed, err)
	}
	resolved, err := store.ResolveEffect(ctx, input.OperationKey)
	if err != nil || resolved.Replay {
		t.Fatalf("fresh profile ResolveEffect=(%+v,%v), want non-replay durable receipt", resolved, err)
	}
	assertSameEffectReceipt(t, result, replayed)
	assertSameEffectReceipt(t, result, resolved)

	var storedRequester, characterOperation string
	var envelope json.RawMessage
	var version, outbox int
	mustScan(t, ctx, db.conn, "SELECT request_profile_id,result FROM operations WHERE operation_key=$1", []any{&storedRequester, &envelope}, input.OperationKey)
	mustScan(t, ctx, db.conn, "SELECT version FROM profiles WHERE id=$1", &version, profileID)
	mustScan(t, ctx, db.conn, "SELECT count(*) FROM outbox_events WHERE profile_id=$1 AND profile_version=1", &outbox, profileID)
	mustScan(t, ctx, db.conn, "SELECT acquired_operation_id FROM profile_characters WHERE profile_id=$1 AND character_code='joe'", &characterOperation, profileID)
	var stored operation.EffectReceipt
	if err := json.Unmarshal(envelope, &stored); err != nil {
		t.Fatalf("decode fresh profile envelope: %v", err)
	}
	assertSameEffectReceipt(t, result, stored)
	if storedRequester != profileID || characterOperation != result.OperationID || version != 1 || outbox != 1 || result.Format != operation.EffectReceiptFormat || len(result.Profiles) != 1 || result.Profiles[0].ProfileID != profileID || result.Profiles[0].Version != 1 || len(result.Profiles[0].Outboxes) != 1 || result.Profiles[0].Outboxes[0].Type != "profile.created" {
		t.Fatalf("fresh profile durable receipt/FK is incomplete: %+v", result)
	}
	assertJSON(t, result.Outcome, json.RawMessage(`{"status":"created"}`))
	assertJSON(t, result.Profiles[0].Outboxes[0].Payload, json.RawMessage(`{}`))
}

func TestIntegrationD03Effect_PreexistingProfileCannotBeDeclaredCreated(t *testing.T) {
	f, ctx, db, seed := setupNonWalletReservation(t)
	requester := seed.profileID
	input := operation.EffectInput{
		OperationKey:       "effect:preexisting-created",
		RequestHash:        hash(seed.contract.Operation.RequestHashBytes, 0xa1),
		Kind:               "test.profile.invalid-created",
		ExpectedGeneration: seed.generation,
		RequestProfileID:   &requester,
	}
	_, err := operation.New(openPool(t, ctx, db.url, f, 2)).ExecuteEffect(ctx, input, preexistingCreatedEffect{seed: seed})
	if !errors.Is(err, operation.ErrInvalidEffect) {
		t.Fatalf("preexisting profile Created error=%v, want ErrInvalidEffect", err)
	}
	assertNoReservationEffect(t, ctx, db.conn, seed)
}

func TestIntegrationD03Effect_MultiProfileReceiptIsDeterministic(t *testing.T) {
	f, ctx, db, seed := setupMultiProfileEffect(t)
	input := operation.EffectInput{
		OperationKey:       "effect:multi-profile",
		RequestHash:        hash(32, 0xb1),
		Kind:               "test.energy.multi-profile",
		ExpectedGeneration: seed.generation,
		ExistingProfiles: []operation.ProfileExpectation{
			{ProfileID: seed.high.profileID, ExpectedVersion: seed.high.versionBefore},
			{ProfileID: seed.low.profileID, ExpectedVersion: seed.low.versionBefore},
		},
	}
	store := operation.New(openPool(t, ctx, db.url, f, 2))
	first, err := store.ExecuteEffect(ctx, input, multiProfileEnergyEffect{seed: seed})
	if err != nil {
		t.Fatalf("multi-profile ExecuteEffect: %v", err)
	}
	if input.ExistingProfiles[0].ProfileID != seed.high.profileID || input.ExistingProfiles[1].ProfileID != seed.low.profileID {
		t.Fatal("ExecuteEffect mutated the caller's unsorted ExistingProfiles slice")
	}
	replayed, err := store.ExecuteEffect(ctx, input, multiProfileEnergyEffect{seed: seed})
	if err != nil || !replayed.Replay {
		t.Fatalf("multi-profile replay=(%+v,%v), want durable replay", replayed, err)
	}
	resolved, err := store.ResolveEffect(ctx, input.OperationKey)
	if err != nil || resolved.Replay {
		t.Fatalf("multi-profile ResolveEffect=(%+v,%v), want non-replay durable receipt", resolved, err)
	}
	assertSameEffectReceipt(t, first, replayed)
	assertSameEffectReceipt(t, first, resolved)
	assertMultiProfileDurable(t, ctx, db.conn, input, seed, first)
}

type reservationSeed struct {
	profileID     string
	matchID       string
	reservationID string
	generation    int64
	contract      nonwalletFixture
}

type reserveEnergyEffect struct {
	seed          reservationSeed
	errAfterWrite error
}

type freshProfileEffect struct{ profileID string }

type preexistingCreatedEffect struct{ seed reservationSeed }

type multiProfileMember struct {
	profileID     string
	versionBefore int64
	versionAfter  int64
	energyBefore  int64
	energyAfter   int64
}

type multiProfileSeed struct {
	low, high  multiProfileMember
	generation int64
}

type multiProfileEnergyEffect struct{ seed multiProfileSeed }

func (e freshProfileEffect) Apply(ctx context.Context, tx pgx.Tx, effect operation.EffectContext) (operation.EffectResult, error) {
	if _, err := tx.Exec(ctx, `INSERT INTO profiles (id,nickname_display,nickname_key,selected_character_code,experience,level,version,created_at,updated_at)
		VALUES ($1,'Fresh','fresh','joe',0,1,1,$2,$2)`, e.profileID, effect.Now); err != nil {
		return operation.EffectResult{}, err
	}
	if _, err := tx.Exec(ctx, "INSERT INTO profile_characters (profile_id,character_code,acquired_operation_id,acquired_at) VALUES ($1,'joe',$2,$3)", e.profileID, effect.OperationID, effect.Now); err != nil {
		return operation.EffectResult{}, err
	}
	return operation.EffectResult{Outcome: json.RawMessage(`{"status":"created"}`), VersionWrites: []operation.VersionWrite{{ProfileID: e.profileID, Version: 1, Created: true}}, Outbox: []operation.OutboxDescriptor{{ProfileID: e.profileID, ProfileVersion: 1, Type: "profile.created", Payload: json.RawMessage(`{}`)}}}, nil
}

func (e preexistingCreatedEffect) Apply(ctx context.Context, tx pgx.Tx, effect operation.EffectContext) (operation.EffectResult, error) {
	if _, err := tx.Exec(ctx, "UPDATE profile_energy SET units=units+1 WHERE profile_id=$1", e.seed.profileID); err != nil {
		return operation.EffectResult{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO energy_entries (operation_id,profile_id,units_delta,reserved_delta,units_after,reserved_after,reason,created_at)
		VALUES ($1,$2,1,0,$3,$4,'invalid_created_claim',$5)`, effect.OperationID, e.seed.profileID, e.seed.contract.Profile.EnergyUnits+1, e.seed.contract.Profile.EnergyReservedUnits, effect.Now); err != nil {
		return operation.EffectResult{}, err
	}
	return operation.EffectResult{
		Outcome:       json.RawMessage(`{"status":"invalid"}`),
		VersionWrites: []operation.VersionWrite{{ProfileID: e.seed.profileID, Version: e.seed.contract.Profile.InitialVersion, Created: true}},
	}, nil
}

func (e multiProfileEnergyEffect) Apply(ctx context.Context, tx pgx.Tx, effect operation.EffectContext) (operation.EffectResult, error) {
	for _, member := range []multiProfileMember{e.seed.high, e.seed.low} {
		if _, err := tx.Exec(ctx, "UPDATE profile_energy SET units=$1 WHERE profile_id=$2", member.energyAfter, member.profileID); err != nil {
			return operation.EffectResult{}, err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO energy_entries (operation_id,profile_id,units_delta,reserved_delta,units_after,reserved_after,reason,created_at)
			VALUES ($1,$2,$3,0,$4,0,'d03_multi_profile',$5)`, effect.OperationID, member.profileID, member.energyAfter-member.energyBefore, member.energyAfter, effect.Now); err != nil {
			return operation.EffectResult{}, err
		}
	}
	return operation.EffectResult{
		Outcome: json.RawMessage(`{"status":"applied","profiles":2}`),
		VersionWrites: []operation.VersionWrite{
			{ProfileID: e.seed.high.profileID, ExpectedVersion: e.seed.high.versionBefore, Version: e.seed.high.versionAfter},
			{ProfileID: e.seed.low.profileID, ExpectedVersion: e.seed.low.versionBefore, Version: e.seed.low.versionAfter},
		},
		Outbox: []operation.OutboxDescriptor{
			{ProfileID: e.seed.high.profileID, ProfileVersion: e.seed.high.versionAfter, Type: "profile.energy.zeta", Payload: json.RawMessage(`{"member":"high","order":3}`)},
			{ProfileID: e.seed.low.profileID, ProfileVersion: e.seed.low.versionAfter, Type: "profile.energy.zeta", Payload: json.RawMessage(`{"member":"low","order":2}`)},
			{ProfileID: e.seed.low.profileID, ProfileVersion: e.seed.low.versionAfter, Type: "profile.energy.alpha", Payload: json.RawMessage(`{"member":"low","order":1}`)},
		},
	}, nil
}

func reservationEffect(seed reservationSeed) reserveEnergyEffect {
	return reserveEnergyEffect{seed: seed}
}

func (e reserveEnergyEffect) Apply(ctx context.Context, tx pgx.Tx, effect operation.EffectContext) (operation.EffectResult, error) {
	if _, err := tx.Exec(ctx, `INSERT INTO energy_reservations (id,match_id,profile_id,ready_revision,units,state,created_at,closed_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, e.seed.reservationID, e.seed.matchID, e.seed.profileID, e.seed.contract.Match.ReadyRevision, e.seed.contract.ReserveEffect.Units, e.seed.contract.ReserveEffect.ReservationState, effect.Now, e.seed.contract.ReserveEffect.ReservationClosedAt); err != nil {
		return operation.EffectResult{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO energy_entries (operation_id,profile_id,units_delta,reserved_delta,units_after,reserved_after,reason,created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, effect.OperationID, e.seed.profileID, e.seed.contract.ReserveEffect.EnergyEntryUnitsDelta, e.seed.contract.ReserveEffect.EnergyEntryReservedDelta, e.seed.contract.ReserveEffect.EnergyUnitsAfter, e.seed.contract.ReserveEffect.EnergyReservedUnitsAfter, e.seed.contract.ReserveEffect.Reason, effect.Now); err != nil {
		return operation.EffectResult{}, err
	}
	if _, err := tx.Exec(ctx, "UPDATE profile_energy SET units=$1,reserved_units=$2 WHERE profile_id=$3", e.seed.contract.ReserveEffect.EnergyUnitsAfter, e.seed.contract.ReserveEffect.EnergyReservedUnitsAfter, e.seed.profileID); err != nil {
		return operation.EffectResult{}, err
	}
	if e.errAfterWrite != nil {
		return operation.EffectResult{}, e.errAfterWrite
	}
	return operation.EffectResult{
		Outcome:       append(json.RawMessage(nil), e.seed.contract.Operation.Outcome...),
		VersionWrites: []operation.VersionWrite{{ProfileID: e.seed.profileID, ExpectedVersion: e.seed.contract.Profile.InitialVersion, Version: e.seed.contract.Profile.VersionAfter}},
		Outbox:        []operation.OutboxDescriptor{{ProfileID: e.seed.profileID, ProfileVersion: e.seed.contract.Profile.VersionAfter, Type: e.seed.contract.Outbox.Type, Payload: append(json.RawMessage(nil), e.seed.contract.Outbox.Payload...)}},
	}, nil
}

func reservationInput(seed reservationSeed, key string) operation.EffectInput {
	return operation.EffectInput{
		OperationKey: key, RequestHash: hash(seed.contract.Operation.RequestHashBytes, byte(seed.contract.Operation.RequestHashByte)), Kind: seed.contract.Operation.Kind, ExpectedGeneration: seed.generation,
		RequestProfileID: &seed.profileID,
		ExistingProfiles: []operation.ProfileExpectation{{ProfileID: seed.profileID, ExpectedVersion: seed.contract.Profile.InitialVersion}},
	}
}

func setupNonWalletReservation(t *testing.T) (fixture, context.Context, *temporaryDatabase, reservationSeed) {
	t.Helper()
	f := loadFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), duration(t, f.Timeout, "timeout"))
	t.Cleanup(cancel)
	nonwallet := loadNonwalletFixture(t)
	db := migratedDB(t, ctx, f)
	return f, ctx, db, seedNonWalletReservation(t, ctx, db.conn, nonwallet)
}

func seedNonWalletReservation(t *testing.T, ctx context.Context, conn *pgx.Conn, fixture nonwalletFixture) reservationSeed {
	t.Helper()
	profileID, seedOperation, instanceID, matchID := uuid(60), uuid(61), uuid(62), uuid(63)
	now := time.Now().UTC()
	mustExec(t, ctx, conn, "INSERT INTO catalog_entities (code,kind) VALUES ('joe','character')")
	mustExec(t, ctx, conn, "INSERT INTO content_releases (id,manifest,sha256,created_at) VALUES ('d03-release','{}'::jsonb,$1,$2)", hash(32, 0x62), now)
	mustExec(t, ctx, conn, "INSERT INTO operations (id,operation_key,kind,request_hash,result,created_at) VALUES ($1,'seed:nonwallet','seed',$2,'{}'::jsonb,$3)", seedOperation, hash(32, 0x63), now)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatalf("begin non-wallet seed: %v", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO profiles (id,nickname_display,nickname_key,selected_character_code,experience,level,version,created_at,updated_at)
		VALUES ($1,'Nonwallet','nonwallet','joe',0,1,$2,$3,$3)`, profileID, fixture.Profile.InitialVersion, now); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO profile_characters (profile_id,character_code,acquired_operation_id,acquired_at) VALUES ($1,'joe',$2,$3)", profileID, seedOperation, now); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	mustExec(t, ctx, conn, "INSERT INTO profile_energy (profile_id,units,reserved_units,regen_anchor_at) VALUES ($1,$2,$3,$4)", profileID, fixture.Profile.EnergyUnits, fixture.Profile.EnergyReservedUnits, fixture.Profile.EnergyRegenAnchorAt)
	mustExec(t, ctx, conn, "INSERT INTO runtime_control (id,generation,instance_id,started_at,state) VALUES (1,$1,$2,$3,'serving')", fixture.RuntimeGeneration, instanceID, now)
	mustExec(t, ctx, conn, `INSERT INTO matches (id,room_id,owner_generation,content_release_id,map_code,random_seed,state,started_at,ended_at,finish_reason,terminal_operation_id)
		VALUES ($1,$2,$3,'d03-release',NULL,$4,$5,NULL,NULL,NULL,NULL)`, matchID, uuid(64), fixture.RuntimeGeneration, []byte{1}, fixture.Match.State)
	mustExec(t, ctx, conn, `INSERT INTO match_participants (match_id,profile_id,slot,state,ready_revision,character_code,loadout_snapshot,entry_energy,eliminated_at_ms,elimination_group,death_reason,outcome,place_from,place_to,awarded_xp)
		VALUES ($1,$2,0,$3,$4,'joe',NULL,$5,NULL,NULL,NULL,NULL,NULL,NULL,0)`, matchID, profileID, fixture.Match.ParticipantState, fixture.Match.ReadyRevision, fixture.Match.EntryEnergy)
	return reservationSeed{profileID: profileID, matchID: matchID, reservationID: uuid(50), generation: fixture.RuntimeGeneration, contract: fixture}
}

func setupMultiProfileEffect(t *testing.T) (fixture, context.Context, *temporaryDatabase, multiProfileSeed) {
	t.Helper()
	f := loadFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), duration(t, f.Timeout, "timeout"))
	t.Cleanup(cancel)
	db := migratedDB(t, ctx, f)
	seed := multiProfileSeed{
		low:        multiProfileMember{profileID: uuid(110), versionBefore: 3, versionAfter: 4, energyBefore: 40, energyAfter: 42},
		high:       multiProfileMember{profileID: uuid(111), versionBefore: 5, versionAfter: 6, energyBefore: 50, energyAfter: 53},
		generation: 2,
	}
	now, seedOperation := time.Now().UTC(), uuid(112)
	mustExec(t, ctx, db.conn, "INSERT INTO catalog_entities (code,kind) VALUES ('joe','character')")
	mustExec(t, ctx, db.conn, "INSERT INTO operations (id,operation_key,kind,request_hash,result,created_at) VALUES ($1,'seed:multi-profile','seed',$2,'{}'::jsonb,$3)", seedOperation, hash(32, 0xb0), now)
	tx, err := db.conn.Begin(ctx)
	if err != nil {
		t.Fatalf("begin multi-profile seed: %v", err)
	}
	for index, member := range []multiProfileMember{seed.low, seed.high} {
		if _, err := tx.Exec(ctx, `INSERT INTO profiles (id,nickname_display,nickname_key,selected_character_code,experience,level,version,created_at,updated_at)
			VALUES ($1,$2,$3,'joe',0,1,$4,$5,$5)`, member.profileID, fmt.Sprintf("Multi %d", index), fmt.Sprintf("multi-%d", index), member.versionBefore, now); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, "INSERT INTO profile_characters (profile_id,character_code,acquired_operation_id,acquired_at) VALUES ($1,'joe',$2,$3)", member.profileID, seedOperation, now); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	for _, member := range []multiProfileMember{seed.low, seed.high} {
		mustExec(t, ctx, db.conn, "INSERT INTO profile_energy (profile_id,units,reserved_units,regen_anchor_at) VALUES ($1,$2,0,NULL)", member.profileID, member.energyBefore)
	}
	mustExec(t, ctx, db.conn, "INSERT INTO runtime_control (id,generation,instance_id,started_at,state) VALUES (1,$1,$2,$3,'serving')", seed.generation, uuid(113), now)
	return f, ctx, db, seed
}

func assertMultiProfileDurable(t *testing.T, ctx context.Context, conn *pgx.Conn, input operation.EffectInput, seed multiProfileSeed, receipt operation.EffectReceipt) {
	t.Helper()
	if receipt.Format != operation.EffectReceiptFormat || receipt.Replay || len(receipt.Profiles) != 2 {
		t.Fatalf("multi-profile receipt header=%+v, want format/non-replay/two profiles", receipt)
	}
	if receipt.Profiles[0].ProfileID != seed.low.profileID || receipt.Profiles[0].Version != seed.low.versionAfter || receipt.Profiles[1].ProfileID != seed.high.profileID || receipt.Profiles[1].Version != seed.high.versionAfter {
		t.Fatalf("profile receipt order/versions=%+v, want low then high", receipt.Profiles)
	}
	if len(receipt.Profiles[0].Outboxes) != 2 || receipt.Profiles[0].Outboxes[0].Type != "profile.energy.alpha" || receipt.Profiles[0].Outboxes[1].Type != "profile.energy.zeta" || len(receipt.Profiles[1].Outboxes) != 1 || receipt.Profiles[1].Outboxes[0].Type != "profile.energy.zeta" {
		t.Fatalf("outbox receipt order=%+v, want profile/type/id order", receipt.Profiles)
	}
	assertJSON(t, receipt.Outcome, json.RawMessage(`{"status":"applied","profiles":2}`))

	var requester *string
	var kind string
	var requestHash []byte
	var envelope json.RawMessage
	mustScan(t, ctx, conn, "SELECT request_profile_id,kind,request_hash,result FROM operations WHERE id=$1 AND operation_key=$2", []any{&requester, &kind, &requestHash, &envelope}, receipt.OperationID, input.OperationKey)
	if requester != nil || kind != input.Kind || !bytes.Equal(requestHash, input.RequestHash) {
		t.Fatalf("multi-profile operation requester/kind/hash=%v/%q/%x", requester, kind, requestHash)
	}
	var stored operation.EffectReceipt
	if err := json.Unmarshal(envelope, &stored); err != nil {
		t.Fatalf("decode multi-profile envelope: %v", err)
	}
	assertSameEffectReceipt(t, receipt, stored)
	encodedReceipt, err := json.Marshal(receipt)
	if err != nil {
		t.Fatalf("encode multi-profile receipt: %v", err)
	}
	assertJSON(t, envelope, encodedReceipt)

	for _, member := range []multiProfileMember{seed.low, seed.high} {
		var version, energy, entries int64
		var entryOperation, reason string
		var unitsDelta, unitsAfter int64
		var reservedDelta, reservedAfter int
		mustScan(t, ctx, conn, "SELECT version FROM profiles WHERE id=$1", &version, member.profileID)
		mustScan(t, ctx, conn, "SELECT units FROM profile_energy WHERE profile_id=$1", &energy, member.profileID)
		mustScan(t, ctx, conn, "SELECT count(*) FROM energy_entries WHERE profile_id=$1", &entries, member.profileID)
		mustScan(t, ctx, conn, "SELECT operation_id,units_delta,reserved_delta,units_after,reserved_after,reason FROM energy_entries WHERE profile_id=$1", []any{&entryOperation, &unitsDelta, &reservedDelta, &unitsAfter, &reservedAfter, &reason}, member.profileID)
		if version != member.versionAfter || energy != member.energyAfter || entries != 1 || entryOperation != receipt.OperationID || unitsDelta != member.energyAfter-member.energyBefore || reservedDelta != 0 || unitsAfter != member.energyAfter || reservedAfter != 0 || reason != "d03_multi_profile" {
			t.Fatalf("multi-profile durable member %s differs from exact effect", member.profileID)
		}
	}

	type durableOutbox struct {
		id, profileID, eventType string
		profileVersion           int64
		payload                  json.RawMessage
	}
	var expected []durableOutbox
	for _, profile := range receipt.Profiles {
		for _, outbox := range profile.Outboxes {
			expected = append(expected, durableOutbox{outbox.ID, profile.ProfileID, outbox.Type, profile.Version, outbox.Payload})
		}
	}
	rows, err := conn.Query(ctx, "SELECT id,profile_id,profile_version,type,payload FROM outbox_events WHERE operation_id=$1 ORDER BY profile_id,type,id", receipt.OperationID)
	if err != nil {
		t.Fatalf("query multi-profile outboxes: %v", err)
	}
	defer rows.Close()
	index := 0
	for rows.Next() {
		if index >= len(expected) {
			t.Fatal("durable outbox has more rows than receipt")
		}
		var got durableOutbox
		if err := rows.Scan(&got.id, &got.profileID, &got.profileVersion, &got.eventType, &got.payload); err != nil {
			t.Fatalf("scan multi-profile outbox: %v", err)
		}
		want := expected[index]
		if got.id != want.id || got.profileID != want.profileID || got.profileVersion != want.profileVersion || got.eventType != want.eventType {
			t.Fatalf("durable outbox[%d]=%+v, want %+v", index, got, want)
		}
		assertJSON(t, got.payload, want.payload)
		index++
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate multi-profile outboxes: %v", err)
	}
	if index != len(expected) {
		t.Fatalf("durable outbox rows=%d, want %d", index, len(expected))
	}
}

func loadNonwalletFixture(t *testing.T) nonwalletFixture {
	t.Helper()
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("locate nonwallet fixture")
	}
	path := filepath.Clean(filepath.Join(filepath.Dir(source), "../../../../tests/fixtures/D03/nonwallet-energy-reservation.json"))
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read nonwallet fixture: %v", err)
	}
	var fixture nonwalletFixture
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatalf("decode nonwallet fixture: %v", err)
	}
	if fixture.RuntimeGeneration < 1 ||
		fixture.Operation.RequestHashBytes != 32 || fixture.Operation.RequestHashByte < 0 || fixture.Operation.RequestHashByte > 255 || fixture.Operation.Kind == "" || !json.Valid(fixture.Operation.Outcome) ||
		fixture.Profile.InitialVersion < 1 || fixture.Profile.VersionAfter != fixture.Profile.InitialVersion+1 || fixture.Profile.EnergyUnits < 0 || fixture.Profile.EnergyReservedUnits != 0 || fixture.Profile.EnergyRegenAnchorAt != nil ||
		fixture.Match.State == "" || fixture.Match.ParticipantState == "" || fixture.Match.ReadyRevision < 0 || fixture.Match.EntryEnergy < 0 ||
		fixture.ReserveEffect.Units != 3 || fixture.ReserveEffect.EnergyUnitsAfter < 0 || fixture.ReserveEffect.EnergyReservedUnitsAfter != fixture.ReserveEffect.Units || fixture.ReserveEffect.ReservationState == "" || fixture.ReserveEffect.ReservationClosedAt != nil || fixture.ReserveEffect.EnergyEntryReservedDelta != fixture.ReserveEffect.Units || fixture.ReserveEffect.Reason == "" || fixture.ReserveEffect.WalletRows != 0 || fixture.ReserveEffect.WalletEntryRows != 0 ||
		fixture.Outbox.Type == "" || !json.Valid(fixture.Outbox.Payload) {
		t.Fatalf("invalid nonwallet fixture: %#v", fixture)
	}
	return fixture
}

func assertReservationDurable(t *testing.T, ctx context.Context, conn *pgx.Conn, seed reservationSeed, input operation.EffectInput, result operation.EffectReceipt) {
	t.Helper()
	assertReservationCommittedRows(t, ctx, conn, seed, input.OperationKey)
	var operationID, kind, requester string
	var requestHash []byte
	var envelope json.RawMessage
	var operationCreatedAt time.Time
	mustScan(t, ctx, conn, "SELECT id,kind,request_profile_id,request_hash,result,created_at FROM operations WHERE operation_key=$1", []any{&operationID, &kind, &requester, &requestHash, &envelope, &operationCreatedAt}, input.OperationKey)
	if kind != input.Kind || requester != seed.profileID || !bytes.Equal(requestHash, input.RequestHash) {
		t.Fatalf("operation requester/kind/hash = %s/%s/%x, want %s/%s/%x", requester, kind, requestHash, seed.profileID, input.Kind, input.RequestHash)
	}

	var stored operation.EffectReceipt
	if err := json.Unmarshal(envelope, &stored); err != nil {
		t.Fatalf("decode durable effect envelope: %v", err)
	}
	assertSameEffectReceipt(t, result, stored)
	encodedResult, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("encode effect receipt: %v", err)
	}
	assertJSON(t, envelope, encodedResult)
	if result.Format != operation.EffectReceiptFormat || result.OperationID != operationID || len(result.Profiles) != 1 || result.Profiles[0].ProfileID != seed.profileID || result.Profiles[0].Version != seed.contract.Profile.VersionAfter || len(result.Profiles[0].Outboxes) != 1 {
		t.Fatalf("non-wallet receipt identity/profile = %+v", result)
	}
	assertJSON(t, result.Outcome, seed.contract.Operation.Outcome)

	outbox := result.Profiles[0].Outboxes[0]
	var outboxOperation, outboxProfile, outboxType string
	var outboxVersion int64
	var outboxPayload json.RawMessage
	var outboxCreatedAt time.Time
	var deliveredAt *time.Time
	var attempts int
	mustScan(t, ctx, conn, "SELECT operation_id,profile_id,profile_version,type,payload,created_at,delivered_at,attempts FROM outbox_events WHERE id=$1", []any{&outboxOperation, &outboxProfile, &outboxVersion, &outboxType, &outboxPayload, &outboxCreatedAt, &deliveredAt, &attempts}, outbox.ID)
	if outboxOperation != operationID || outboxProfile != seed.profileID || outboxVersion != seed.contract.Profile.VersionAfter || outboxType != seed.contract.Outbox.Type || !outboxCreatedAt.Equal(operationCreatedAt) || deliveredAt != nil || attempts != 0 {
		t.Fatalf("outbox durable fields differ from fixture/receipt")
	}
	if outbox.Type != outboxType {
		t.Fatalf("receipt outbox type=%q, want %q", outbox.Type, outboxType)
	}
	assertJSON(t, outbox.Payload, seed.contract.Outbox.Payload)
	assertJSON(t, outboxPayload, seed.contract.Outbox.Payload)
}

func assertReservationCommittedRows(t *testing.T, ctx context.Context, conn *pgx.Conn, seed reservationSeed, key string) {
	t.Helper()
	var operationID string
	mustScan(t, ctx, conn, "SELECT id FROM operations WHERE operation_key=$1", &operationID, key)
	var operations, entries, reservations, outbox, wallets, walletEntries int
	mustScan(t, ctx, conn, "SELECT count(*) FROM operations WHERE operation_key=$1", &operations, key)
	mustScan(t, ctx, conn, "SELECT count(*) FROM energy_entries WHERE profile_id=$1", &entries, seed.profileID)
	mustScan(t, ctx, conn, "SELECT count(*) FROM energy_reservations WHERE profile_id=$1", &reservations, seed.profileID)
	mustScan(t, ctx, conn, "SELECT count(*) FROM outbox_events WHERE profile_id=$1", &outbox, seed.profileID)
	mustScan(t, ctx, conn, "SELECT count(*) FROM wallets WHERE profile_id=$1", &wallets, seed.profileID)
	mustScan(t, ctx, conn, "SELECT count(*) FROM wallet_entries WHERE profile_id=$1", &walletEntries, seed.profileID)
	if operations != 1 || entries != 1 || reservations != 1 || outbox != 1 || wallets != seed.contract.ReserveEffect.WalletRows || walletEntries != seed.contract.ReserveEffect.WalletEntryRows {
		t.Fatalf("non-wallet row counts operations/entries/reservations/outbox/wallets/wallet_entries=%d/%d/%d/%d/%d/%d", operations, entries, reservations, outbox, wallets, walletEntries)
	}

	var version, units int64
	var reserved int
	var regenAnchor *time.Time
	mustScan(t, ctx, conn, "SELECT p.version,e.units,e.reserved_units,e.regen_anchor_at FROM profiles p JOIN profile_energy e ON e.profile_id=p.id WHERE p.id=$1", []any{&version, &units, &reserved, &regenAnchor}, seed.profileID)
	if version != seed.contract.Profile.VersionAfter || units != seed.contract.ReserveEffect.EnergyUnitsAfter || reserved != seed.contract.ReserveEffect.EnergyReservedUnitsAfter || regenAnchor != seed.contract.Profile.EnergyRegenAnchorAt {
		t.Fatalf("profile version/energy=%d/%d/%d/%v, want %d/%d/%d/%v", version, units, reserved, regenAnchor, seed.contract.Profile.VersionAfter, seed.contract.ReserveEffect.EnergyUnitsAfter, seed.contract.ReserveEffect.EnergyReservedUnitsAfter, seed.contract.Profile.EnergyRegenAnchorAt)
	}

	var entryOperation, entryProfile, entryReason string
	var entryUnitsDelta, entryUnitsAfter int64
	var entryReservedDelta, entryReservedAfter int
	var entryCreatedAt, operationCreatedAt time.Time
	mustScan(t, ctx, conn, "SELECT operation_id,profile_id,units_delta,reserved_delta,units_after,reserved_after,reason,created_at FROM energy_entries WHERE operation_id=$1 AND profile_id=$2", []any{&entryOperation, &entryProfile, &entryUnitsDelta, &entryReservedDelta, &entryUnitsAfter, &entryReservedAfter, &entryReason, &entryCreatedAt}, operationID, seed.profileID)
	mustScan(t, ctx, conn, "SELECT created_at FROM operations WHERE id=$1", &operationCreatedAt, operationID)
	if entryOperation != operationID || entryProfile != seed.profileID || entryUnitsDelta != seed.contract.ReserveEffect.EnergyEntryUnitsDelta || entryReservedDelta != seed.contract.ReserveEffect.EnergyEntryReservedDelta || entryUnitsAfter != seed.contract.ReserveEffect.EnergyUnitsAfter || entryReservedAfter != seed.contract.ReserveEffect.EnergyReservedUnitsAfter || entryReason != seed.contract.ReserveEffect.Reason || !entryCreatedAt.Equal(operationCreatedAt) {
		t.Fatalf("energy journal differs from fixture and operation")
	}

	var reservationID, matchID, profileID, reservationState string
	var readyRevision, reservationUnits int
	var reservationCreatedAt time.Time
	var reservationClosedAt *time.Time
	mustScan(t, ctx, conn, "SELECT id,match_id,profile_id,ready_revision,units,state,created_at,closed_at FROM energy_reservations WHERE id=$1", []any{&reservationID, &matchID, &profileID, &readyRevision, &reservationUnits, &reservationState, &reservationCreatedAt, &reservationClosedAt}, seed.reservationID)
	if reservationID != seed.reservationID || matchID != seed.matchID || profileID != seed.profileID || readyRevision != seed.contract.Match.ReadyRevision || reservationUnits != seed.contract.ReserveEffect.Units || reservationState != seed.contract.ReserveEffect.ReservationState || !reservationCreatedAt.Equal(operationCreatedAt) || reservationClosedAt != seed.contract.ReserveEffect.ReservationClosedAt {
		t.Fatalf("energy reservation differs from fixture and operation")
	}
}

func assertNoReservationEffect(t *testing.T, ctx context.Context, conn *pgx.Conn, seed reservationSeed) {
	t.Helper()
	var operations, entries, reservations, outbox, version, units, reserved int
	mustScan(t, ctx, conn, "SELECT count(*) FROM operations WHERE operation_key <> 'seed:nonwallet'", &operations)
	mustScan(t, ctx, conn, "SELECT count(*) FROM energy_entries", &entries)
	mustScan(t, ctx, conn, "SELECT count(*) FROM energy_reservations", &reservations)
	mustScan(t, ctx, conn, "SELECT count(*) FROM outbox_events", &outbox)
	mustScan(t, ctx, conn, "SELECT version FROM profiles WHERE id=$1", &version, seed.profileID)
	mustScan(t, ctx, conn, "SELECT units,reserved_units FROM profile_energy WHERE profile_id=$1", []any{&units, &reserved}, seed.profileID)
	if operations != 0 || entries != 0 || reservations != 0 || outbox != 0 || version != int(seed.contract.Profile.InitialVersion) || units != int(seed.contract.Profile.EnergyUnits) || reserved != seed.contract.Profile.EnergyReservedUnits {
		t.Fatalf("rollback left non-wallet state operations/entries/reservations/outbox/version/energy=%d/%d/%d/%d/%d/%d/%d", operations, entries, reservations, outbox, version, units, reserved)
	}
}

func assertSameEffectReceipt(t *testing.T, a, b operation.EffectReceipt) {
	t.Helper()
	if a.Format != b.Format || a.OperationID != b.OperationID || len(a.Profiles) != len(b.Profiles) {
		t.Fatalf("effect receipts differ: %+v / %+v", a, b)
	}
	assertJSON(t, a.Outcome, b.Outcome)
	for i := range a.Profiles {
		ap, bp := a.Profiles[i], b.Profiles[i]
		if ap.ProfileID != bp.ProfileID || ap.Version != bp.Version || len(ap.Outboxes) != len(bp.Outboxes) {
			t.Fatalf("effect profile receipts differ: %+v / %+v", ap, bp)
		}
		for j := range ap.Outboxes {
			ao, bo := ap.Outboxes[j], bp.Outboxes[j]
			if ao.ID != bo.ID || ao.Type != bo.Type {
				t.Fatalf("effect outbox receipts differ: %+v / %+v", ao, bo)
			}
			assertJSON(t, ao.Payload, bo.Payload)
		}
	}
}
