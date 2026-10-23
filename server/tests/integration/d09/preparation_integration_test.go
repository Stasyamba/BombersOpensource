//go:build integration

package d09_test

import (
	"bytes"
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
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/storage/energy"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	storagepool "github.com/Stasyamba/BombersOpensource/server/internal/storage/pool"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/preparation"
	"github.com/jackc/pgx/v5"
)

const d09DatabaseURLEnv = "TEST_DATABASE_URL"

type d09Fixture struct {
	Version                 string         `json:"version"`
	TemporaryDatabasePrefix string         `json:"temporary_database_prefix"`
	Timeout                 string         `json:"timeout"`
	CleanupTimeout          string         `json:"cleanup_timeout"`
	AcquireTimeout          string         `json:"acquire_timeout"`
	SQLTimeout              string         `json:"sql_timeout"`
	MaxConnIdleTime         string         `json:"max_conn_idle_time"`
	MaxConnLifetime         string         `json:"max_conn_lifetime"`
	MaxConnLifetimeJitter   string         `json:"max_conn_lifetime_jitter"`
	RuntimeGeneration       int64          `json:"runtime_generation"`
	EntryEnergy             int            `json:"entry_energy"`
	ContentReleaseID        string         `json:"content_release_id"`
	MapCode                 string         `json:"map_code"`
	StartedAt               time.Time      `json:"started_at"`
	Loadout                 d09LoadoutJSON `json:"loadout"`
}

type d09LoadoutJSON struct {
	Format        string          `json:"format"`
	CharacterCode string          `json:"character_code"`
	Snapshot      json.RawMessage `json:"snapshot"`
}

type d09Database struct {
	admin, conn *pgx.Conn
	name, url   string
}

type d09Seed struct {
	matchID    string
	profiles   []string
	generation int64
}

func TestIntegrationD09Harness_CalibratesFixtureAndPostgres(t *testing.T) {
	f, ctx, db, seed := d09Setup(t)
	var state, participants, reservations int
	d09Scan(t, ctx, db.conn, "SELECT count(*) FROM matches WHERE id=$1", &state, seed.matchID)
	d09Scan(t, ctx, db.conn, "SELECT count(*) FROM match_participants WHERE match_id=$1", &participants, seed.matchID)
	d09Scan(t, ctx, db.conn, "SELECT count(*) FROM energy_reservations", &reservations)
	if state != 1 || participants != 0 || reservations != 0 || f.EntryEnergy != preparation.EntryEnergy {
		t.Fatalf("D09 seed match/participants/reservations/cost=%d/%d/%d/%d, want 1/0/0/%d", state, participants, reservations, f.EntryEnergy, preparation.EntryEnergy)
	}
	d09JSONEqual(t, f.Loadout.Snapshot, f.Loadout.Snapshot)
}

func TestIntegrationD09K01ReadyRepeatLeaveAndNewRevisionFreezeLoadout(t *testing.T) {
	f, ctx, db, seed := d09Setup(t)
	store := d09Store(t, ctx, db.url, f, operation.IntegrationFaults{})
	firstInput := d09ReadyInput(f, seed, seed.profiles[0], 1, 0, 1)
	first := d09Ready(t, ctx, store, firstInput)
	d09AssertReady(t, ctx, db.conn, f, seed, firstInput, first, false, 1)

	replayed := d09Ready(t, ctx, store, firstInput)
	if !replayed.Operation.Replay || replayed.Operation.OperationID != first.Operation.OperationID {
		t.Fatalf("same-key ready replay=%+v, want original durable operation", replayed.Operation)
	}
	d09AssertReady(t, ctx, db.conn, f, seed, firstInput, first, false, 1)

	// A later durable profile change cannot rewrite the already frozen loadout.
	d09Exec(t, ctx, db.conn, "UPDATE wallets SET balance=9007199254740993 WHERE profile_id=$1 AND currency='gold'", firstInput.ProfileID)
	d09AssertParticipantSnapshot(t, ctx, db.conn, firstInput.MatchID, firstInput.ProfileID, firstInput.Loadout.Snapshot)

	leaveInput := d09LeaveInput(f, seed, firstInput.ProfileID, 1, 2)
	d09Leave(t, ctx, store, leaveInput)
	d09AssertLeft(t, ctx, db.conn, seed, firstInput)

	secondInput := d09ReadyInput(f, seed, firstInput.ProfileID, 2, 0, 3)
	second := d09Ready(t, ctx, store, secondInput)
	d09AssertReady(t, ctx, db.conn, f, seed, secondInput, second, false, 3)
	d09AssertParticipantSnapshot(t, ctx, db.conn, secondInput.MatchID, secondInput.ProfileID, secondInput.Loadout.Snapshot)

	newKeyInput := d09ReadyInput(f, seed, firstInput.ProfileID, 2, 0, 4)
	newKeyInput.Operation = d09EffectInput(seed, "d09:ready:"+firstInput.ProfileID+":2:new-key", "match.ready", firstInput.ProfileID, []operation.ProfileExpectation{{ProfileID: firstInput.ProfileID, ExpectedVersion: 4}})
	newKey := d09Ready(t, ctx, store, newKeyInput)
	if newKey.Operation.Replay || newKey.Loadout.ProfileVersion != secondInput.Loadout.ProfileVersion || newKey.Loadout.ProfileVersion != 3 {
		t.Fatalf("new-key repeat=%+v, want frozen loadout source version 3", newKey)
	}
	d09AssertParticipantSnapshot(t, ctx, db.conn, secondInput.MatchID, secondInput.ProfileID, secondInput.Loadout.Snapshot)
	var units, reserved, entries int
	var version int64
	d09Scan(t, ctx, db.conn, "SELECT units,reserved_units FROM profile_energy WHERE profile_id=$1", []any{&units, &reserved}, firstInput.ProfileID)
	d09Scan(t, ctx, db.conn, "SELECT version FROM profiles WHERE id=$1", &version, firstInput.ProfileID)
	d09Scan(t, ctx, db.conn, "SELECT count(*) FROM energy_entries WHERE profile_id=$1", &entries, firstInput.ProfileID)
	if units != 40 || reserved != preparation.EntryEnergy || version != 5 || entries != 3 {
		t.Fatalf("new-key repeat changed durable energy/version/journal=%d/%d/%d/%d", units, reserved, version, entries)
	}
}

func TestIntegrationD09K01RejectsReadyDuringOtherUnfinishedPaidMatch(t *testing.T) {
	f, ctx, db, seed := d09Setup(t)
	store := d09Store(t, ctx, db.url, f, operation.IntegrationFaults{})
	d09Ready(t, ctx, store, d09ReadyInput(f, seed, seed.profiles[0], 1, 0, 1))
	d09Ready(t, ctx, store, d09ReadyInput(f, seed, seed.profiles[1], 1, 1, 1))
	d09Start(t, ctx, store, d09StartInput(f, seed, "d09:start:other-paid", []int64{2, 2}))

	secondSeed := seed
	secondSeed.matchID = d09SeedPreparingMatch(t, ctx, db.conn, f, 901)
	input := d09ReadyInput(f, secondSeed, seed.profiles[0], 1, 0, 3)
	input.Operation.OperationKey = "d09:ready:other-paid:" + input.ProfileID
	if _, err := store.Ready(ctx, input); !errors.Is(err, preparation.ErrPaidParticipation) {
		t.Fatalf("ready while another paid match is unfinished error=%v, want preparation.ErrPaidParticipation", err)
	}
	var participants, reservations, operations, units, reserved, entries int
	var version int64
	d09Scan(t, ctx, db.conn, "SELECT count(*) FROM match_participants WHERE match_id=$1", &participants, secondSeed.matchID)
	d09Scan(t, ctx, db.conn, "SELECT count(*) FROM energy_reservations WHERE match_id=$1", &reservations, secondSeed.matchID)
	d09Scan(t, ctx, db.conn, "SELECT count(*) FROM operations WHERE operation_key=$1", &operations, input.Operation.OperationKey)
	d09Scan(t, ctx, db.conn, "SELECT units,reserved_units FROM profile_energy WHERE profile_id=$1", []any{&units, &reserved}, input.ProfileID)
	d09Scan(t, ctx, db.conn, "SELECT version FROM profiles WHERE id=$1", &version, input.ProfileID)
	d09Scan(t, ctx, db.conn, "SELECT count(*) FROM energy_entries WHERE profile_id=$1", &entries, input.ProfileID)
	if participants != 0 || reservations != 0 || operations != 0 || units != 37 || reserved != 0 || version != 3 || entries != 2 {
		t.Fatalf("paid-membership refusal changed B rows/operation/energy/version/journal=%d/%d/%d/%d/%d/%d/%d", participants, reservations, operations, units, reserved, version, entries)
	}
}

func TestIntegrationD09K02StartCommitsCurrentReadyCompositionOrRollsBack(t *testing.T) {
	t.Run("two_ready_participants_start_together", func(t *testing.T) {
		f, ctx, db, seed := d09Setup(t)
		store := d09Store(t, ctx, db.url, f, operation.IntegrationFaults{})
		first := d09ReadyInput(f, seed, seed.profiles[0], 1, 0, 1)
		second := d09ReadyInput(f, seed, seed.profiles[1], 1, 1, 1)
		d09Ready(t, ctx, store, first)
		d09Ready(t, ctx, store, second)
		startInput := d09StartInput(f, seed, "d09:start:normal", []int64{2, 2})
		started := d09Start(t, ctx, store, startInput)
		d09AssertStarted(t, ctx, db.conn, f, seed, startInput, started)
	})

	t.Run("one_missing_reserve_rolls_everyone_back", func(t *testing.T) {
		f, ctx, db, seed := d09Setup(t)
		store := d09Store(t, ctx, db.url, f, operation.IntegrationFaults{})
		first := d09ReadyInput(f, seed, seed.profiles[0], 1, 0, 1)
		second := d09ReadyInput(f, seed, seed.profiles[1], 1, 1, 1)
		d09Ready(t, ctx, store, first)
		d09Ready(t, ctx, store, second)
		d09Exec(t, ctx, db.conn, "UPDATE profile_energy SET reserved_units=0 WHERE profile_id=$1", second.ProfileID)
		if _, err := store.Start(ctx, d09StartInput(f, seed, "d09:start:missing-reserve", []int64{2, 2})); err == nil {
			t.Fatal("start with one missing reserve succeeded")
		}
		d09AssertPreparing(t, ctx, db.conn, seed, []int{preparation.EntryEnergy, 0})
	})

	t.Run("one_stale_profile_version_rolls_everyone_back", func(t *testing.T) {
		f, ctx, db, seed := d09Setup(t)
		store := d09Store(t, ctx, db.url, f, operation.IntegrationFaults{})
		d09Ready(t, ctx, store, d09ReadyInput(f, seed, seed.profiles[0], 1, 0, 1))
		d09Ready(t, ctx, store, d09ReadyInput(f, seed, seed.profiles[1], 1, 1, 1))
		if _, err := store.Start(ctx, d09StartInput(f, seed, "d09:start:stale", []int64{2, 1})); err == nil {
			t.Fatal("start with a stale member version succeeded")
		}
		d09AssertPreparing(t, ctx, db.conn, seed, []int{preparation.EntryEnergy, preparation.EntryEnergy})
	})

	t.Run("ended_session_rolls_everyone_back", func(t *testing.T) {
		f, ctx, db, seed := d09Setup(t)
		store := d09Store(t, ctx, db.url, f, operation.IntegrationFaults{})
		d09Ready(t, ctx, store, d09ReadyInput(f, seed, seed.profiles[0], 1, 0, 1))
		d09Ready(t, ctx, store, d09ReadyInput(f, seed, seed.profiles[1], 1, 1, 1))
		d09Exec(t, ctx, db.conn, "UPDATE sessions SET ended_at=$1,end_reason='logout' WHERE profile_id=$2", f.StartedAt, seed.profiles[1])
		if _, err := store.Start(ctx, d09StartInput(f, seed, "d09:start:ended-session", []int64{2, 2})); !errors.Is(err, preparation.ErrSessionInactive) {
			t.Fatalf("start with an ended participant session error=%v, want preparation.ErrSessionInactive", err)
		}
		d09AssertPreparing(t, ctx, db.conn, seed, []int{preparation.EntryEnergy, preparation.EntryEnergy})
	})
}

func TestIntegrationD09K02StartLeaveRaceHasOnePaidOutcome(t *testing.T) {
	f, ctx, db, seed := d09Setup(t)
	readyStore := d09Store(t, ctx, db.url, f, operation.IntegrationFaults{})
	first := d09ReadyInput(f, seed, seed.profiles[0], 1, 0, 1)
	second := d09ReadyInput(f, seed, seed.profiles[1], 1, 1, 1)
	d09Ready(t, ctx, readyStore, first)
	d09Ready(t, ctx, readyStore, second)

	holderReady, releaseHolder := make(chan struct{}), make(chan struct{})
	startStore := d09Store(t, ctx, db.url, f, operation.IntegrationFaults{BeforeCommit: func(context.Context, pgx.Tx, int) error {
		close(holderReady)
		<-releaseHolder
		return nil
	}})
	type startResult struct {
		receipt preparation.StartReceipt
		err     error
	}
	startResultCh, startDone := make(chan startResult, 1), make(chan struct{})
	startInput := d09StartInput(f, seed, "d09:start:race", []int64{2, 2})
	go func() {
		defer close(startDone)
		receipt, err := startStore.Start(ctx, startInput)
		startResultCh <- startResult{receipt: receipt, err: err}
	}()
	d09Wait(t, holderReady, time.Second, "start transaction holding match and profile locks")

	waiterFenced := make(chan struct{})
	leaveStore := d09Store(t, ctx, db.url, f, operation.IntegrationFaults{AfterFence: func(context.Context, pgx.Tx, int64, int) error {
		close(waiterFenced)
		return nil
	}})
	leaveResult, leaveDone := make(chan error, 1), make(chan struct{})
	go func() {
		defer close(leaveDone)
		_, err := leaveStore.Leave(ctx, d09LeaveInput(f, seed, first.ProfileID, 1, 2))
		leaveResult <- err
	}()
	d09Wait(t, waiterFenced, time.Second, "leave transaction reached D03 fence")
	d09RequireBlocked(t, leaveResult, 100*time.Millisecond, "leave while start holds match lock")
	close(releaseHolder)

	started := d09ReceiveStart(t, startResultCh, time.Second, "start after holder release")
	if started.err != nil {
		t.Fatalf("start race result: %v", started.err)
	}
	if err := d09ReceiveError(t, leaveResult, time.Second, "leave after start commit"); err == nil {
		t.Fatal("leave after committed start succeeded")
	}
	d09Wait(t, startDone, time.Second, "start worker completion")
	d09Wait(t, leaveDone, time.Second, "leave worker completion")
	d09AssertStarted(t, ctx, db.conn, f, seed, startInput, started.receipt)
	var leaveOperations int
	d09Scan(t, ctx, db.conn, "SELECT count(*) FROM operations WHERE operation_key=$1", &leaveOperations, "d09:leave:"+first.ProfileID+":1")
	if leaveOperations != 0 {
		t.Fatalf("racing leave persisted operation rows=%d, want 0", leaveOperations)
	}
}

func TestIntegrationD09K03LostStartResponseResolvesToCommittedPaidMatch(t *testing.T) {
	f, ctx, db, seed := d09Setup(t)
	readyStore := d09Store(t, ctx, db.url, f, operation.IntegrationFaults{})
	d09Ready(t, ctx, readyStore, d09ReadyInput(f, seed, seed.profiles[0], 1, 0, 1))
	d09Ready(t, ctx, readyStore, d09ReadyInput(f, seed, seed.profiles[1], 1, 1, 1))
	startInput := d09StartInput(f, seed, "d09:start:lost-response", []int64{2, 2})

	lost := true
	operations := d09Operations(t, ctx, db.url, f, operation.IntegrationFaults{AfterCommit: func(context.Context, int) error {
		if lost {
			lost = false
			return operation.ErrCommitResponseLost
		}
		return nil
	}})
	lostStore := preparation.New(operations, energy.New(operations))
	if _, err := lostStore.Start(ctx, startInput); !errors.Is(err, operation.ErrOutcomeUnknown) {
		t.Fatalf("lost start response error=%v, want ErrOutcomeUnknown", err)
	}
	resolved, err := operations.ResolveEffect(ctx, startInput.Operation.OperationKey)
	if err != nil {
		t.Fatalf("resolve lost start: %v", err)
	}
	d09AssertStarted(t, ctx, db.conn, f, seed, startInput, preparation.StartReceipt{MatchID: seed.matchID, MapCode: f.MapCode, StartedAt: f.StartedAt, Operation: resolved})
	replayed := d09Start(t, ctx, lostStore, startInput)
	if !replayed.Operation.Replay || replayed.Operation.OperationID != resolved.OperationID {
		t.Fatalf("replayed lost start=%+v, want resolved durable receipt", replayed.Operation)
	}
}

func d09Ready(t *testing.T, ctx context.Context, store *preparation.Store, input preparation.ReadyInput) preparation.ReadyReceipt {
	t.Helper()
	receipt, err := store.Ready(ctx, input)
	if err != nil {
		t.Fatalf("ready %s revision %d: %v", input.ProfileID, input.ReadyRevision, err)
	}
	return receipt
}

func d09Leave(t *testing.T, ctx context.Context, store *preparation.Store, input preparation.LeaveInput) preparation.LeaveReceipt {
	t.Helper()
	receipt, err := store.Leave(ctx, input)
	if err != nil {
		t.Fatalf("leave %s revision %d: %v", input.ProfileID, input.ReadyRevision, err)
	}
	return receipt
}

func d09Start(t *testing.T, ctx context.Context, store *preparation.Store, input preparation.StartInput) preparation.StartReceipt {
	t.Helper()
	receipt, err := store.Start(ctx, input)
	if err != nil {
		t.Fatalf("start %s: %v", input.MatchID, err)
	}
	return receipt
}

func d09ReadyInput(f d09Fixture, seed d09Seed, profileID string, revision int, slot int16, version int64) preparation.ReadyInput {
	loadout := d09Loadout(f, version)
	return preparation.ReadyInput{
		Operation: d09EffectInput(seed, "d09:ready:"+profileID+fmt.Sprintf(":%d", revision), "match.ready", profileID, []operation.ProfileExpectation{{ProfileID: profileID, ExpectedVersion: version}}),
		MatchID:   seed.matchID, ProfileID: profileID, ReadyRevision: revision, Slot: slot, Loadout: loadout,
	}
}

func d09LeaveInput(f d09Fixture, seed d09Seed, profileID string, revision int, version int64) preparation.LeaveInput {
	return preparation.LeaveInput{
		Operation: d09EffectInput(seed, "d09:leave:"+profileID+fmt.Sprintf(":%d", revision), "match.leave", profileID, []operation.ProfileExpectation{{ProfileID: profileID, ExpectedVersion: version}}),
		MatchID:   seed.matchID, ProfileID: profileID, ReadyRevision: revision,
	}
}

func d09StartInput(f d09Fixture, seed d09Seed, key string, versions []int64) preparation.StartInput {
	profiles := make([]operation.ProfileExpectation, len(seed.profiles))
	for i, profileID := range seed.profiles {
		profiles[i] = operation.ProfileExpectation{ProfileID: profileID, ExpectedVersion: versions[i]}
	}
	return preparation.StartInput{Operation: d09EffectInput(seed, key, "match.start", "", profiles), MatchID: seed.matchID, MapCode: f.MapCode, StartedAt: f.StartedAt}
}

func d09EffectInput(seed d09Seed, key, kind, requester string, profiles []operation.ProfileExpectation) operation.EffectInput {
	input := operation.EffectInput{OperationKey: key, RequestHash: d09Hash(0x51), Kind: kind, ExpectedGeneration: seed.generation, ExistingMatchID: &seed.matchID, ExistingProfiles: profiles}
	if requester != "" {
		input.RequestProfileID = &requester
	}
	return input
}

func d09Loadout(f d09Fixture, profileVersion int64) preparation.Loadout {
	snapshot := append(json.RawMessage(nil), f.Loadout.Snapshot...)
	snapshot = bytes.Replace(snapshot, []byte(`"profile_version": 1`), []byte(fmt.Sprintf(`"profile_version": %d`, profileVersion)), 1)
	return preparation.Loadout{Format: f.Loadout.Format, ProfileVersion: profileVersion, CharacterCode: f.Loadout.CharacterCode, Snapshot: snapshot}
}

func d09AssertReady(t *testing.T, ctx context.Context, conn *pgx.Conn, f d09Fixture, seed d09Seed, input preparation.ReadyInput, receipt preparation.ReadyReceipt, replay bool, expectedEntries int) {
	t.Helper()
	var state, reservationState string
	var revision, entryEnergy, reserved, entries int
	var version int64
	d09Scan(t, ctx, conn, "SELECT state,ready_revision,entry_energy,loadout_snapshot FROM match_participants WHERE match_id=$1 AND profile_id=$2", []any{&state, &revision, &entryEnergy, new(json.RawMessage)}, seed.matchID, input.ProfileID)
	d09Scan(t, ctx, conn, "SELECT reserved_units FROM profile_energy WHERE profile_id=$1", &reserved, input.ProfileID)
	d09Scan(t, ctx, conn, "SELECT state FROM energy_reservations WHERE match_id=$1 AND profile_id=$2 AND ready_revision=$3", &reservationState, seed.matchID, input.ProfileID, input.ReadyRevision)
	d09Scan(t, ctx, conn, "SELECT version FROM profiles WHERE id=$1", &version, input.ProfileID)
	d09Scan(t, ctx, conn, "SELECT count(*) FROM energy_entries WHERE profile_id=$1", &entries, input.ProfileID)
	if state != "ready" || revision != input.ReadyRevision || entryEnergy != 0 || reserved != f.EntryEnergy || reservationState != "reserved" || version != input.Loadout.ProfileVersion+1 || entries != expectedEntries || receipt.MatchID != seed.matchID || receipt.ProfileID != input.ProfileID || receipt.ReadyRevision != input.ReadyRevision || receipt.Operation.Format != operation.EffectReceiptFormat || receipt.Operation.Replay != replay {
		t.Fatalf("ready durable state=%q/%d/%d/%d/%q/%d/%d receipt=%+v", state, revision, entryEnergy, reserved, reservationState, version, entries, receipt)
	}
	d09AssertParticipantSnapshot(t, ctx, conn, seed.matchID, input.ProfileID, input.Loadout.Snapshot)
}

func d09AssertLeft(t *testing.T, ctx context.Context, conn *pgx.Conn, seed d09Seed, ready preparation.ReadyInput) {
	t.Helper()
	var state, reservationState string
	var slot *int16
	var reserved, entries int
	d09Scan(t, ctx, conn, "SELECT state,slot FROM match_participants WHERE match_id=$1 AND profile_id=$2", []any{&state, &slot}, seed.matchID, ready.ProfileID)
	d09Scan(t, ctx, conn, "SELECT reserved_units FROM profile_energy WHERE profile_id=$1", &reserved, ready.ProfileID)
	d09Scan(t, ctx, conn, "SELECT state FROM energy_reservations WHERE match_id=$1 AND profile_id=$2 AND ready_revision=$3", &reservationState, seed.matchID, ready.ProfileID, ready.ReadyRevision)
	d09Scan(t, ctx, conn, "SELECT count(*) FROM energy_entries WHERE profile_id=$1", &entries, ready.ProfileID)
	if state != "left" || slot != nil || reserved != 0 || reservationState != "released" || entries != 2 {
		t.Fatalf("left durable state=%q slot=%v reserved=%d reservation=%q entries=%d", state, slot, reserved, reservationState, entries)
	}
}

func d09AssertPreparing(t *testing.T, ctx context.Context, conn *pgx.Conn, seed d09Seed, reserved []int) {
	t.Helper()
	var state string
	d09Scan(t, ctx, conn, "SELECT state FROM matches WHERE id=$1", &state, seed.matchID)
	if state != "preparing" {
		t.Fatalf("match state=%q, want preparing", state)
	}
	for i, profileID := range seed.profiles {
		var units, gotReserved, entries int
		d09Scan(t, ctx, conn, "SELECT units,reserved_units FROM profile_energy WHERE profile_id=$1", []any{&units, &gotReserved}, profileID)
		d09Scan(t, ctx, conn, "SELECT count(*) FROM energy_entries WHERE profile_id=$1", &entries, profileID)
		if units != 40 || gotReserved != reserved[i] || entries != 1 {
			t.Fatalf("rollback profile %s units/reserved/entries=%d/%d/%d, want 40/%d/1", profileID, units, gotReserved, entries, reserved[i])
		}
	}
}

func d09AssertStarted(t *testing.T, ctx context.Context, conn *pgx.Conn, f d09Fixture, seed d09Seed, input preparation.StartInput, receipt preparation.StartReceipt) {
	t.Helper()
	var state, mapCode string
	var startedAt time.Time
	d09Scan(t, ctx, conn, "SELECT state,map_code,started_at FROM matches WHERE id=$1", []any{&state, &mapCode, &startedAt}, seed.matchID)
	if state != "running" || mapCode != f.MapCode || !startedAt.Equal(f.StartedAt) || receipt.MatchID != seed.matchID || receipt.MapCode != f.MapCode || !receipt.StartedAt.Equal(f.StartedAt) || receipt.Operation.Format != operation.EffectReceiptFormat || len(receipt.Operation.Profiles) != 2 {
		t.Fatalf("started durable match=%q/%q/%s receipt=%+v", state, mapCode, startedAt, receipt)
	}
	for _, profileID := range seed.profiles {
		var participantState, reservationState string
		var units, reserved, entryEnergy, entries int
		d09Scan(t, ctx, conn, "SELECT state,entry_energy FROM match_participants WHERE match_id=$1 AND profile_id=$2", []any{&participantState, &entryEnergy}, seed.matchID, profileID)
		d09Scan(t, ctx, conn, "SELECT units,reserved_units FROM profile_energy WHERE profile_id=$1", []any{&units, &reserved}, profileID)
		d09Scan(t, ctx, conn, "SELECT state FROM energy_reservations WHERE match_id=$1 AND profile_id=$2", &reservationState, seed.matchID, profileID)
		d09Scan(t, ctx, conn, "SELECT count(*) FROM energy_entries WHERE profile_id=$1", &entries, profileID)
		if participantState != "playing" || entryEnergy != f.EntryEnergy || units != 40-f.EntryEnergy || reserved != 0 || reservationState != "committed" || entries != 2 {
			t.Fatalf("started profile=%s participant/entry/units/reserved/reservation/entries=%q/%d/%d/%d/%q/%d", profileID, participantState, entryEnergy, units, reserved, reservationState, entries)
		}
	}
	d09AssertStartEnvelope(t, ctx, conn, input, receipt.Operation)
}

func d09AssertStartEnvelope(t *testing.T, ctx context.Context, conn *pgx.Conn, input preparation.StartInput, receipt operation.EffectReceipt) {
	t.Helper()
	var stored json.RawMessage
	d09Scan(t, ctx, conn, "SELECT result FROM operations WHERE operation_key=$1", &stored, input.Operation.OperationKey)
	d09JSONEqual(t, stored, mustD09JSON(t, receipt))
}

func d09AssertParticipantSnapshot(t *testing.T, ctx context.Context, conn *pgx.Conn, matchID, profileID string, want json.RawMessage) {
	t.Helper()
	var got json.RawMessage
	d09Scan(t, ctx, conn, "SELECT loadout_snapshot FROM match_participants WHERE match_id=$1 AND profile_id=$2", &got, matchID, profileID)
	d09JSONEqual(t, got, want)
}

func d09Setup(t *testing.T) (d09Fixture, context.Context, *d09Database, d09Seed) {
	t.Helper()
	f := d09Fixture{}
	d09ReadJSON(t, "../../../../tests/fixtures/D09/preparation-contract.json", &f)
	ctx, cancel := context.WithTimeout(t.Context(), d09Duration(t, f.Timeout))
	t.Cleanup(cancel)
	db := d09MigratedDB(t, ctx, f)
	return f, ctx, db, d09SeedDB(t, ctx, db.conn, f)
}

func d09MigratedDB(t *testing.T, ctx context.Context, f d09Fixture) *d09Database {
	t.Helper()
	base := os.Getenv(d09DatabaseURLEnv)
	if base == "" {
		t.Fatalf("%s is required", d09DatabaseURLEnv)
	}
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatalf("connect admin: %v", err)
	}
	name := f.TemporaryDatabasePrefix + d09Suffix(t)
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		_ = admin.Close(ctx)
		t.Fatalf("create D09 database: %v", err)
	}
	dsn := d09URL(t, base, name)
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		_, _ = admin.Exec(ctx, "DROP DATABASE "+pgx.Identifier{name}.Sanitize())
		_ = admin.Close(ctx)
		t.Fatalf("connect D09 database: %v", err)
	}
	db := &d09Database{admin: admin, conn: conn, name: name, url: dsn}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), d09Duration(t, f.CleanupTimeout))
		defer cancel()
		if err := db.conn.Close(cleanup); err != nil {
			t.Errorf("close D09 database: %v", err)
		}
		if _, err := db.admin.Exec(cleanup, "DROP DATABASE "+pgx.Identifier{db.name}.Sanitize()); err != nil {
			t.Errorf("drop D09 database: %v", err)
		}
		if err := db.admin.Close(cleanup); err != nil {
			t.Errorf("close D09 admin: %v", err)
		}
	})
	goose := os.Getenv("GOOSE_BIN")
	if goose == "" {
		goose = "goose"
	}
	cmd := exec.CommandContext(ctx, goose, "-dir", filepath.Join(d09ServerRoot(t), "db/migrations"), "postgres", "up")
	cmd.Dir, cmd.Env = d09ServerRoot(t), d09GooseEnv(dsn)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("apply D01 migrations: %v: %s", err, strings.ReplaceAll(string(output), dsn, "[TEST_DATABASE_URL]"))
	}
	return db
}

func d09SeedDB(t *testing.T, ctx context.Context, conn *pgx.Conn, f d09Fixture) d09Seed {
	t.Helper()
	now := f.StartedAt.Add(-time.Hour)
	matchID := d09UUID(1)
	profiles := []string{d09UUID(11), d09UUID(12)}
	d09Exec(t, ctx, conn, "INSERT INTO catalog_entities (code,kind) VALUES ('joe','character'),('field-a','map')")
	d09Exec(t, ctx, conn, "INSERT INTO content_releases (id,manifest,sha256,created_at) VALUES ($1,'{}'::jsonb,$2,$3)", f.ContentReleaseID, d09Hash(0x19), now)
	d09Exec(t, ctx, conn, "INSERT INTO runtime_control (id,generation,instance_id,started_at,state) VALUES (1,$1,$2,$3,'serving')", f.RuntimeGeneration, d09UUID(2), now)
	d09Exec(t, ctx, conn, "INSERT INTO matches (id,room_id,owner_generation,content_release_id,map_code,random_seed,state,started_at,ended_at,finish_reason,terminal_operation_id) VALUES ($1,$2,$3,$4,NULL,$5,'preparing',NULL,NULL,NULL,NULL)", matchID, d09UUID(3), f.RuntimeGeneration, f.ContentReleaseID, d09Hash(0x20))
	for i, profileID := range profiles {
		operationID := d09UUID(100 + i)
		d09Exec(t, ctx, conn, "INSERT INTO operations (id,operation_key,kind,request_hash,result,created_at) VALUES ($1,$2,'seed',$3,'{}'::jsonb,$4)", operationID, fmt.Sprintf("d09:seed:%d", i), d09Hash(byte(30+i)), now)
		tx, err := conn.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, "INSERT INTO profiles (id,nickname_display,nickname_key,selected_character_code,experience,level,version,created_at,updated_at) VALUES ($1,$2,$3,'joe',0,1,1,$4,$4)", profileID, fmt.Sprintf("D09 %d", i), fmt.Sprintf("d09-%d", i), now); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, "INSERT INTO profile_characters (profile_id,character_code,acquired_operation_id,acquired_at) VALUES ($1,'joe',$2,$3)", profileID, operationID, now); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		d09Exec(t, ctx, conn, "INSERT INTO wallets (profile_id,currency,balance) VALUES ($1,'gold',0),($1,'crystal',0),($1,'premium',100)", profileID)
		d09Exec(t, ctx, conn, "INSERT INTO profile_energy (profile_id,units,reserved_units,regen_anchor_at) VALUES ($1,40,0,NULL)", profileID)
		d09Exec(t, ctx, conn, "INSERT INTO sessions (id,profile_id,token_hash,owner_generation,created_at,ended_at,end_reason) VALUES ($1,$2,$3,$4,$5,NULL,NULL)", d09UUID(200+i), profileID, d09Hash(byte(40+i)), f.RuntimeGeneration, now)
	}
	return d09Seed{matchID: matchID, profiles: profiles, generation: f.RuntimeGeneration}
}

func d09SeedPreparingMatch(t *testing.T, ctx context.Context, conn *pgx.Conn, f d09Fixture, id int) string {
	t.Helper()
	matchID := d09UUID(id)
	d09Exec(t, ctx, conn, "INSERT INTO matches (id,room_id,owner_generation,content_release_id,map_code,random_seed,state,started_at,ended_at,finish_reason,terminal_operation_id) VALUES ($1,$2,$3,$4,NULL,$5,'preparing',NULL,NULL,NULL,NULL)", matchID, d09UUID(id+1), f.RuntimeGeneration, f.ContentReleaseID, d09Hash(byte(id)))
	return matchID
}

func d09Store(t *testing.T, ctx context.Context, dsn string, f d09Fixture, faults operation.IntegrationFaults) *preparation.Store {
	t.Helper()
	operations := d09Operations(t, ctx, dsn, f, faults)
	return preparation.New(operations, energy.New(operations))
}

func d09Operations(t *testing.T, ctx context.Context, dsn string, f d09Fixture, faults operation.IntegrationFaults) *operation.Store {
	t.Helper()
	pool, err := storagepool.Open(ctx, storagepool.Config{ConnectionString: dsn, MaxConns: 4, MaxConnIdleTime: d09Duration(t, f.MaxConnIdleTime), MaxConnLifetime: d09Duration(t, f.MaxConnLifetime), MaxConnLifetimeJitter: d09Duration(t, f.MaxConnLifetimeJitter), AcquireTimeout: d09Duration(t, f.AcquireTimeout), SQLTimeout: d09Duration(t, f.SQLTimeout)})
	if err != nil {
		t.Fatalf("open D02 pool: %v", err)
	}
	t.Cleanup(pool.Close)
	return operation.NewForIntegrationTests(pool, faults)
}

func d09ReadJSON(t *testing.T, relative string, dst any) {
	t.Helper()
	_, source, _, _ := runtime.Caller(0)
	data, err := os.ReadFile(filepath.Clean(filepath.Join(filepath.Dir(source), relative)))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, dst); err != nil {
		t.Fatal(err)
	}
}

func d09ServerRoot(t *testing.T) string {
	t.Helper()
	_, source, _, _ := runtime.Caller(0)
	return filepath.Clean(filepath.Join(filepath.Dir(source), "../../.."))
}

func d09GooseEnv(dsn string) []string {
	env := make([]string, 0, len(os.Environ())+1)
	for _, value := range os.Environ() {
		if !strings.HasPrefix(value, "GOOSE_DBSTRING=") {
			env = append(env, value)
		}
	}
	return append(env, "GOOSE_DBSTRING="+dsn)
}

func d09Duration(t *testing.T, value string) time.Duration {
	t.Helper()
	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		t.Fatalf("invalid duration %q: %v", value, err)
	}
	return duration
}

func d09Suffix(t *testing.T) string {
	t.Helper()
	data := make([]byte, 8)
	if _, err := rand.Read(data); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(data)
}

func d09URL(t *testing.T, base, name string) string {
	t.Helper()
	parsed, err := url.Parse(base)
	if err != nil || parsed.Host == "" {
		t.Fatal("invalid TEST_DATABASE_URL")
	}
	parsed.Path, parsed.RawPath = "/"+name, ""
	return parsed.String()
}

func d09Hash(value byte) []byte {
	result := make([]byte, 32)
	for i := range result {
		result[i] = value
	}
	return result
}

func d09UUID(value int) string { return fmt.Sprintf("00000000-0000-0000-0000-%012x", value) }

func d09Exec(t *testing.T, ctx context.Context, conn *pgx.Conn, query string, args ...any) {
	t.Helper()
	if _, err := conn.Exec(ctx, query, args...); err != nil {
		t.Fatalf("SQL exec: %v", err)
	}
}

func d09Scan(t *testing.T, ctx context.Context, conn *pgx.Conn, query string, destination any, args ...any) {
	t.Helper()
	if destinations, ok := destination.([]any); ok {
		if err := conn.QueryRow(ctx, query, args...).Scan(destinations...); err != nil {
			t.Fatalf("SQL scan: %v", err)
		}
		return
	}
	if err := conn.QueryRow(ctx, query, args...).Scan(destination); err != nil {
		t.Fatalf("SQL scan: %v", err)
	}
}

func d09JSONEqual(t *testing.T, got, want json.RawMessage) {
	t.Helper()
	decode := func(value json.RawMessage) any {
		decoder := json.NewDecoder(bytes.NewReader(value))
		decoder.UseNumber()
		var decoded any
		if err := decoder.Decode(&decoded); err != nil {
			t.Fatal(err)
		}
		return decoded
	}
	gotEncoded, err := json.Marshal(decode(got))
	if err != nil {
		t.Fatal(err)
	}
	wantEncoded, err := json.Marshal(decode(want))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotEncoded, wantEncoded) {
		t.Fatalf("semantic JSON differs: got %s want %s", gotEncoded, wantEncoded)
	}
}

func mustD09JSON(t *testing.T, value any) json.RawMessage {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}

func d09Wait(t *testing.T, signal <-chan struct{}, timeout time.Duration, name string) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(timeout):
		t.Fatalf("%s timed out", name)
	}
}

func d09RequireBlocked(t *testing.T, result <-chan error, timeout time.Duration, name string) {
	t.Helper()
	select {
	case err := <-result:
		t.Fatalf("%s completed before holder release: %v", name, err)
	case <-time.After(timeout):
	}
}

func d09ReceiveStart[T any](t *testing.T, result <-chan T, timeout time.Duration, name string) T {
	t.Helper()
	select {
	case value := <-result:
		return value
	case <-time.After(timeout):
		t.Fatalf("%s timed out", name)
		var zero T
		return zero
	}
}

func d09ReceiveError(t *testing.T, result <-chan error, timeout time.Duration, name string) error {
	t.Helper()
	select {
	case err := <-result:
		return err
	case <-time.After(timeout):
		t.Fatalf("%s timed out", name)
		return nil
	}
}
