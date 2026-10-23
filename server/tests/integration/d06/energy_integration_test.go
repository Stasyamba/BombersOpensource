//go:build integration

package d06_test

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
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	domain "github.com/Stasyamba/BombersOpensource/server/internal/energy"
	storageenergy "github.com/Stasyamba/BombersOpensource/server/internal/storage/energy"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	storagepool "github.com/Stasyamba/BombersOpensource/server/internal/storage/pool"
	"github.com/jackc/pgx/v5"
)

const databaseURLEnv = "TEST_DATABASE_URL"

func TestIntegrationD06K01MaterializeWritesRetainedAnchor(t *testing.T) {
	anchor := fixtureNow().Add(-domain.RegenInterval)
	_, ctx, db, seed := setup(t, 37, anchor)
	store := newStore(t, ctx, db.url)
	command := seed.command("d06:materialize:600", "d06.materialized", fixtureNow())
	receipt, err := store.Materialize(ctx, command)
	if err != nil {
		t.Fatalf("Materialize: %v", err)
	}
	wantAnchor := fixtureNow()
	assertDurable(t, ctx, db.conn, seed, receipt, durableExpectation{
		kind: "d06.materialized", before: domain.State{Units: 37, RegenAnchorAt: &anchor}, after: domain.State{Units: 38, RegenAnchorAt: &wantAnchor},
		reason: "energy.materialized", outboxType: "energy.materialized",
	})
}

func TestIntegrationD06K02ReserveReplayConcurrentAndRollback(t *testing.T) {
	t.Run("same key has one reservation and one durable replay", func(t *testing.T) {
		_, ctx, db, seed := setup(t, 40, time.Time{})
		store := newStore(t, ctx, db.url)
		command := seed.reservationCommand("d06:reserve:replay", "d06.reserved", fixtureNow())
		type result struct {
			receipt storageenergy.Receipt
			err     error
		}
		start, replies := make(chan struct{}), make(chan result, 2)
		var ready sync.WaitGroup
		ready.Add(2)
		for range 2 {
			go func() {
				ready.Done()
				<-start
				r, err := store.Reserve(ctx, command)
				replies <- result{r, err}
			}()
		}
		ready.Wait()
		close(start)
		first, second := <-replies, <-replies
		if first.err != nil || second.err != nil {
			t.Fatalf("concurrent Reserve errors=(%v,%v)", first.err, second.err)
		}
		if first.receipt.Operation.Replay == second.receipt.Operation.Replay {
			t.Fatalf("replays=(%t,%t), want exactly one", first.receipt.Operation.Replay, second.receipt.Operation.Replay)
		}
		committed, replayed := first.receipt, second.receipt
		if committed.Operation.Replay {
			committed, replayed = replayed, committed
		}
		if committed.State != replayed.State || committed.Operation.OperationID != replayed.Operation.OperationID || !replayed.Operation.Replay || !jsonEqual(committed.Operation.Outcome, replayed.Operation.Outcome) || !reflect.DeepEqual(committed.Operation.Profiles, replayed.Operation.Profiles) {
			t.Fatalf("replay receipt differs: %+v %+v", first, second)
		}
		assertDurable(t, ctx, db.conn, seed, committed, durableExpectation{
			kind: "d06.reserved", before: domain.State{Units: 40}, after: domain.State{Units: 40, ReservedUnits: 3},
			reason: "energy.reserved", outboxType: "energy.reserved",
			reservation: &reservationExpectation{state: "reserved", createdByOperation: true},
		})
	})

}

func TestIntegrationD06K02DistinctKeysCannotRepeatLegalTransition(t *testing.T) {
	tests := []struct {
		name        string
		kind        string
		setup       func(*testing.T) (context.Context, *temporaryDatabase, seedData)
		call        func(*storageenergy.Store, context.Context, storageenergy.ReservationCommand) (storageenergy.Receipt, error)
		want        error
		expectation durableExpectation
	}{
		{"reserve", "d06.reserved", func(t *testing.T) (context.Context, *temporaryDatabase, seedData) {
			_, ctx, db, seed := setup(t, 40, time.Time{})
			return ctx, db, seed
		}, (*storageenergy.Store).Reserve, domain.ErrReservationExists, durableExpectation{
			kind: "d06.reserved", before: domain.State{Units: 40}, after: domain.State{Units: 40, ReservedUnits: 3},
			reason: "energy.reserved", outboxType: "energy.reserved", reservation: &reservationExpectation{state: "reserved", createdByOperation: true},
		}},
		{"release", "d06.released", setupReservedTransition, (*storageenergy.Store).ReleaseReservation, domain.ErrNoReservation, durableExpectation{
			kind: "d06.released", before: domain.State{Units: 40, ReservedUnits: 3}, after: domain.State{Units: 40},
			reason: "energy.released", outboxType: "energy.released", reservation: &reservationExpectation{state: "released", closed: true},
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx, db, seed := tc.setup(t)
			store := newStore(t, ctx, db.url)
			first, err := tc.call(store, ctx, seed.reservationCommand("d06:distinct:"+tc.name+":first", tc.kind, fixtureNow()))
			if err != nil {
				t.Fatalf("first %s: %v", tc.name, err)
			}
			assertDurable(t, ctx, db.conn, seed, first, tc.expectation)
			seed.version++
			_, err = tc.call(store, ctx, seed.reservationCommand("d06:distinct:"+tc.name+":second", tc.kind, fixtureNow()))
			if !errors.Is(err, tc.want) {
				t.Fatalf("second %s error=%v, want %v", tc.name, err, tc.want)
			}
			var entries, operations int
			mustScan(t, ctx, db.conn, "SELECT count(*) FROM energy_entries WHERE profile_id=$1", &entries, seed.profileID)
			mustScan(t, ctx, db.conn, "SELECT count(*) FROM operations WHERE operation_key LIKE $1", &operations, "d06:distinct:"+tc.name+":%")
			if entries != 1 || operations != 1 || first.Operation.Replay {
				t.Fatalf("%s cardinality entries/operations/replay=%d/%d/%t", tc.name, entries, operations, first.Operation.Replay)
			}
		})
	}
}

func TestIntegrationD06K03StandaloneLevelMinimumDurable(t *testing.T) {
	for _, tc := range []struct {
		name         string
		before, want int64
	}{
		{name: "raise_25_to_40", before: 25, want: 40},
		{name: "preserve_45", before: 45, want: 45},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var anchor time.Time
			var beforeAnchor *time.Time
			if tc.before < domain.FreeCap {
				anchor = fixtureNow()
				beforeAnchor = &anchor
			}
			_, ctx, db, seed := setup(t, tc.before, anchor)
			receipt, err := newStore(t, ctx, db.url).ApplyLevelMinimum(ctx, seed.command("d06:level:"+tc.name, "d06.level_minimum", fixtureNow()))
			if err != nil {
				t.Fatalf("ApplyLevelMinimum: %v", err)
			}
			assertDurable(t, ctx, db.conn, seed, receipt, durableExpectation{
				kind: "d06.level_minimum", before: domain.State{Units: tc.before, RegenAnchorAt: beforeAnchor}, after: domain.State{Units: tc.want},
				reason: "energy.level_minimum", outboxType: "energy.level_minimum",
			})
		})
	}
}

func TestIntegrationD06RegressionC01BigintReceiptPreservesExactUnits(t *testing.T) {
	const aboveJSONSafeInteger = int64(9007199254740993)
	const maximumInt64 = int64(^uint64(0) >> 1)
	for _, tc := range []struct {
		name  string
		units int64
	}{
		{name: "above_2_to_53", units: aboveJSONSafeInteger},
		{name: "maximum_int64", units: maximumInt64},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, ctx, db, seed := setup(t, tc.units, time.Time{})
			key := "d06:regression:precision:" + tc.name
			command := seed.command(key, "d06.materialized.precision", fixtureNow())
			store := newStore(t, ctx, db.url)

			first, firstErr := store.Materialize(ctx, command)
			if firstErr != nil {
				t.Errorf("first exact bigint Materialize: %v", firstErr)
			}
			stored := assertExactBigintDurable(t, ctx, db.conn, seed, key, tc.units)
			if firstErr == nil {
				assertExactBigintReturned(t, first, stored, tc.units, false)
			}

			replayed, replayErr := store.Materialize(ctx, command)
			if replayErr != nil {
				t.Errorf("exact bigint replay: %v", replayErr)
			}
			storedAfterReplay := assertExactBigintDurable(t, ctx, db.conn, seed, key, tc.units)
			if !effectReceiptsEqual(stored, storedAfterReplay) {
				t.Fatal("stored bigint receipt changed on replay")
			}
			if firstErr == nil && replayErr == nil {
				assertExactBigintReturned(t, replayed, stored, tc.units, true)
				if replayed.Operation.OperationID != first.Operation.OperationID || !effectReceiptsEqual(first.Operation, replayed.Operation) {
					t.Fatal("bigint replay changed operation or outbox identity")
				}
			}
		})
	}
}

func TestIntegrationD06RegressionC02StandaloneReservationRequiresDeclaredMatchRoot(t *testing.T) {
	for _, route := range []struct {
		name  string
		setup func(*testing.T) (context.Context, *temporaryDatabase, seedData)
		call  func(*storageenergy.Store, context.Context, storageenergy.ReservationCommand) (storageenergy.Receipt, error)
	}{
		{name: "reserve", setup: func(t *testing.T) (context.Context, *temporaryDatabase, seedData) {
			_, ctx, db, seed := setup(t, 40, time.Time{})
			return ctx, db, seed
		}, call: (*storageenergy.Store).Reserve},
		{name: "release", setup: setupReservedTransition, call: (*storageenergy.Store).ReleaseReservation},
	} {
		for _, root := range []string{"mismatched", "absent"} {
			t.Run(route.name+"_"+root, func(t *testing.T) {
				ctx, db, seed := route.setup(t)
				alternateMatchID := seedAlternateMatch(t, ctx, db.conn)
				key := "d06:regression:match-root:" + route.name + ":" + root
				command := seed.reservationCommand(key, "d06."+route.name+".match_root", fixtureNow())
				if root == "mismatched" {
					command.Operation.ExistingMatchID = &alternateMatchID
				} else {
					command.Operation.ExistingMatchID = nil
				}
				before := standaloneMutationSnapshot(t, ctx, db.conn, seed, alternateMatchID, key)
				_, err := route.call(newStore(t, ctx, db.url), ctx, command)
				if !errors.Is(err, operation.ErrInvalidEffect) {
					t.Errorf("%s %s root error=%v, want operation.ErrInvalidEffect", route.name, root, err)
				}
				after := standaloneMutationSnapshot(t, ctx, db.conn, seed, alternateMatchID, key)
				if !jsonEqual(before, after) {
					t.Fatal("invalid declared match root changed durable resources")
				}
			})
		}
	}
}

func TestIntegrationD06RegressionC03ReserveRequiresCurrentReadyRevision(t *testing.T) {
	t.Run("standalone stale revision is refused", func(t *testing.T) {
		_, ctx, db, seed := setup(t, 40, time.Time{})
		mustExec(t, ctx, db.conn, "UPDATE match_participants SET ready_revision=2 WHERE match_id=$1 AND profile_id=$2", seed.matchID, seed.profileID)
		key := "d06:regression:ready-revision:standalone:stale"
		before := standaloneMutationSnapshot(t, ctx, db.conn, seed, seed.matchID, key)
		_, err := newStore(t, ctx, db.url).Reserve(ctx, seed.reservationCommand(key, "d06.reserved.ready_revision", fixtureNow()))
		if !errors.Is(err, domain.ErrInvalidState) {
			t.Errorf("standalone stale ready revision error=%v, want ErrInvalidState", err)
		}
		after := standaloneMutationSnapshot(t, ctx, db.conn, seed, seed.matchID, key)
		if !jsonEqual(before, after) {
			t.Fatal("standalone stale ready revision changed durable resources")
		}
	})

	t.Run("standalone current revision is accepted", func(t *testing.T) {
		_, ctx, db, seed := setup(t, 40, time.Time{})
		mustExec(t, ctx, db.conn, "UPDATE match_participants SET ready_revision=2 WHERE match_id=$1 AND profile_id=$2", seed.matchID, seed.profileID)
		command := seed.reservationCommand("d06:regression:ready-revision:standalone:current", "d06.reserved.ready_revision", fixtureNow())
		command.ReadyRevision = 2
		receipt, err := newStore(t, ctx, db.url).Reserve(ctx, command)
		if err != nil {
			t.Fatalf("standalone current ready revision: %v", err)
		}
		assertDurable(t, ctx, db.conn, seed, receipt, durableExpectation{
			kind: "d06.reserved.ready_revision", before: domain.State{Units: 40}, after: domain.State{Units: 40, ReservedUnits: 3},
			reason: "energy.reserved", outboxType: "energy.reserved", reservation: &reservationExpectation{state: "reserved", createdByOperation: true, readyRevision: 2},
		})
	})

	t.Run("composable stale revision is refused", func(t *testing.T) {
		_, ctx, db, seed := setup(t, 40, time.Time{})
		mustExec(t, ctx, db.conn, "UPDATE match_participants SET ready_revision=2 WHERE match_id=$1 AND profile_id=$2", seed.matchID, seed.profileID)
		profiles := []compositeProfile{{id: seed.profileID, version: seed.version}}
		key := "d06:regression:ready-revision:composable:stale"
		before := standaloneMutationSnapshot(t, ctx, db.conn, seed, seed.matchID, key)
		_, err := operation.New(storeOperations(t, ctx, db.url)).ExecuteEffect(ctx, compositeInput(profiles, seed.matchID, key), compositeEnergyEffect{
			energy: newStore(t, ctx, db.url), kind: storageenergy.ReserveAction, at: fixtureNow(), match: seed.matchID, profiles: profiles, transition: "reserved", readyRevision: 1,
		})
		if !errors.Is(err, domain.ErrInvalidState) {
			t.Errorf("composable stale ready revision error=%v, want ErrInvalidState", err)
		}
		after := standaloneMutationSnapshot(t, ctx, db.conn, seed, seed.matchID, key)
		if !jsonEqual(before, after) {
			t.Fatal("composable stale ready revision changed durable resources")
		}
	})

	t.Run("composable current revision is accepted", func(t *testing.T) {
		_, ctx, db, seed := setup(t, 40, time.Time{})
		mustExec(t, ctx, db.conn, "UPDATE match_participants SET ready_revision=2 WHERE match_id=$1 AND profile_id=$2", seed.matchID, seed.profileID)
		profiles := []compositeProfile{{id: seed.profileID, version: seed.version}}
		receipt, err := operation.New(storeOperations(t, ctx, db.url)).ExecuteEffect(ctx, compositeInput(profiles, seed.matchID, "d06:regression:ready-revision:composable:current"), compositeEnergyEffect{
			energy: newStore(t, ctx, db.url), kind: storageenergy.ReserveAction, at: fixtureNow(), match: seed.matchID, profiles: profiles, transition: "reserved", readyRevision: 2,
		})
		if err != nil {
			t.Fatalf("composable current ready revision: %v", err)
		}
		assertCompositeReceipt(t, receipt, profiles, "reserved", 40, 3, "energy.reserved", nil, false)
		assertSingleCompositeEnergyRows(t, ctx, db.conn, profiles[0], receipt, energyRowExpectation{
			kind: "d06.composite", units: 40, reserved: 3, unitsDelta: 0, reservedDelta: 3, reason: "energy.reserved",
			reservation: &reservationExpectation{state: "reserved", createdByOperation: true, matchID: seed.matchID, readyRevision: 2},
		})
	})
}

func setupReservedTransition(t *testing.T) (context.Context, *temporaryDatabase, seedData) {
	t.Helper()
	_, ctx, db, seed := setup(t, 40, time.Time{})
	now := fixtureNow()
	mustExec(t, ctx, db.conn, "UPDATE profile_energy SET reserved_units=3 WHERE profile_id=$1", seed.profileID)
	mustExec(t, ctx, db.conn, "INSERT INTO energy_reservations (id,match_id,profile_id,ready_revision,units,state,created_at,closed_at) VALUES ($1,$2,$3,1,3,'reserved',$4,NULL)", uuid(701), seed.matchID, seed.profileID, now)
	return ctx, db, seed
}

func seedAlternateMatch(t *testing.T, ctx context.Context, conn *pgx.Conn) string {
	t.Helper()
	matchID := uuid(702)
	mustExec(t, ctx, conn, `INSERT INTO matches (id,room_id,owner_generation,content_release_id,map_code,random_seed,state,started_at,ended_at,finish_reason,terminal_operation_id)
		VALUES ($1,$2,2,'d06-release',NULL,$3,'preparing',NULL,NULL,NULL,NULL)`, matchID, uuid(703), []byte{2})
	return matchID
}

func standaloneMutationSnapshot(t *testing.T, ctx context.Context, conn *pgx.Conn, seed seedData, otherMatchID, operationKey string) []byte {
	t.Helper()
	var snapshot []byte
	mustScan(t, ctx, conn, `SELECT jsonb_build_object(
		'profile', (SELECT to_jsonb(p) FROM profiles p WHERE p.id=$1),
		'energy', (SELECT to_jsonb(e) FROM profile_energy e WHERE e.profile_id=$1),
		'matches', (SELECT jsonb_agg(to_jsonb(m) ORDER BY m.id) FROM matches m WHERE m.id IN ($2,$3)),
		'participants', (SELECT jsonb_agg(to_jsonb(mp) ORDER BY mp.match_id) FROM match_participants mp WHERE mp.profile_id=$1),
		'reservations', (SELECT jsonb_agg(to_jsonb(r) ORDER BY r.id) FROM energy_reservations r WHERE r.profile_id=$1),
		'operations', (SELECT jsonb_agg(to_jsonb(o) ORDER BY o.id) FROM operations o WHERE o.operation_key=$4),
		'entries', (SELECT jsonb_agg(to_jsonb(ee) ORDER BY ee.operation_id) FROM energy_entries ee JOIN operations o ON o.id=ee.operation_id WHERE o.operation_key=$4),
		'outbox', (SELECT jsonb_agg(to_jsonb(oe) ORDER BY oe.id) FROM outbox_events oe JOIN operations o ON o.id=oe.operation_id WHERE o.operation_key=$4)
	)`, &snapshot, seed.profileID, seed.matchID, otherMatchID, operationKey)
	return snapshot
}

func assertExactBigintDurable(t *testing.T, ctx context.Context, conn *pgx.Conn, seed seedData, operationKey string, wantUnits int64) operation.EffectReceipt {
	t.Helper()
	var currentUnits, version int64
	var currentReserved int
	var currentAnchor *time.Time
	mustScan(t, ctx, conn, "SELECT e.units,e.reserved_units,e.regen_anchor_at,p.version FROM profile_energy e JOIN profiles p ON p.id=e.profile_id WHERE e.profile_id=$1", []any{&currentUnits, &currentReserved, &currentAnchor, &version}, seed.profileID)
	if currentUnits != wantUnits || currentReserved != 0 || currentAnchor != nil || version != seed.version+1 {
		t.Errorf("current bigint state/version=%d/%d/%v/%d, want %d/0/nil/%d", currentUnits, currentReserved, currentAnchor, version, wantUnits, seed.version+1)
	}

	var operationID string
	var resultJSON []byte
	mustScan(t, ctx, conn, "SELECT id,result FROM operations WHERE operation_key=$1", []any{&operationID, &resultJSON}, operationKey)
	var stored operation.EffectReceipt
	if err := json.Unmarshal(resultJSON, &stored); err != nil {
		t.Fatalf("decode stored bigint receipt: %v", err)
	}
	if stored.Format != operation.EffectReceiptFormat || stored.OperationID != operationID || stored.Replay || len(stored.Profiles) != 1 || stored.Profiles[0].ProfileID != seed.profileID || stored.Profiles[0].Version != seed.version+1 || len(stored.Profiles[0].Outboxes) != 1 {
		t.Fatalf("stored bigint receipt header/profile is incomplete")
	}
	assertExactBigintPayload(t, stored.Outcome, seed.profileID, wantUnits, "stored operation outcome")
	if len(stored.Profiles) == 1 && len(stored.Profiles[0].Outboxes) == 1 {
		assertExactBigintPayload(t, stored.Profiles[0].Outboxes[0].Payload, seed.profileID, wantUnits, "stored receipt outbox")
	}

	var unitsDelta, unitsAfter int64
	var reservedDelta, reservedAfter int
	var reason string
	mustScan(t, ctx, conn, "SELECT units_delta,reserved_delta,units_after,reserved_after,reason FROM energy_entries WHERE operation_id=$1 AND profile_id=$2", []any{&unitsDelta, &reservedDelta, &unitsAfter, &reservedAfter, &reason}, operationID, seed.profileID)
	if unitsDelta != 0 || reservedDelta != 0 || unitsAfter != wantUnits || reservedAfter != 0 || reason != "energy.materialized" {
		t.Errorf("bigint journal=%d/%d/%d/%d/%s", unitsDelta, reservedDelta, unitsAfter, reservedAfter, reason)
	}

	var outboxOperationID, outboxProfileID, outboxType string
	var outboxProfileVersion int64
	var outboxPayload []byte
	mustScan(t, ctx, conn, "SELECT operation_id,profile_id,profile_version,type,payload FROM outbox_events WHERE operation_id=$1", []any{&outboxOperationID, &outboxProfileID, &outboxProfileVersion, &outboxType, &outboxPayload}, operationID)
	if outboxOperationID != operationID || outboxProfileID != seed.profileID || outboxProfileVersion != seed.version+1 || outboxType != "energy.materialized" {
		t.Errorf("bigint outbox identity/version/type=%s/%s/%d/%s", outboxOperationID, outboxProfileID, outboxProfileVersion, outboxType)
	}
	assertExactBigintPayload(t, outboxPayload, seed.profileID, wantUnits, "outbox row payload")

	var operations, entries, outboxes, reservations int
	mustScan(t, ctx, conn, "SELECT count(*) FROM operations WHERE operation_key=$1", &operations, operationKey)
	mustScan(t, ctx, conn, "SELECT count(*) FROM energy_entries WHERE operation_id=$1", &entries, operationID)
	mustScan(t, ctx, conn, "SELECT count(*) FROM outbox_events WHERE operation_id=$1", &outboxes, operationID)
	mustScan(t, ctx, conn, "SELECT count(*) FROM energy_reservations WHERE profile_id=$1", &reservations, seed.profileID)
	if operations != 1 || entries != 1 || outboxes != 1 || reservations != 0 {
		t.Errorf("bigint cardinality operations/entries/outboxes/reservations=%d/%d/%d/%d", operations, entries, outboxes, reservations)
	}
	return stored
}

func assertExactBigintReturned(t *testing.T, receipt storageenergy.Receipt, stored operation.EffectReceipt, wantUnits int64, replay bool) {
	t.Helper()
	if receipt.State.Units != wantUnits || receipt.State.ReservedUnits != 0 || receipt.State.RegenAnchorAt != nil {
		t.Errorf("returned bigint state=%d/%d/%v, want %d/0/nil", receipt.State.Units, receipt.State.ReservedUnits, receipt.State.RegenAnchorAt, wantUnits)
	}
	if receipt.Operation.Replay != replay {
		t.Errorf("returned bigint replay=%t, want %t", receipt.Operation.Replay, replay)
	}
	if !effectReceiptsEqual(stored, receipt.Operation) {
		t.Error("returned bigint receipt changed stored operation/outbox identity or exact JSON")
	}
	assertExactBigintPayload(t, receipt.Operation.Outcome, stored.Profiles[0].ProfileID, wantUnits, "returned operation outcome")
	if len(receipt.Operation.Profiles) == 1 && len(receipt.Operation.Profiles[0].Outboxes) == 1 {
		assertExactBigintPayload(t, receipt.Operation.Profiles[0].Outboxes[0].Payload, stored.Profiles[0].ProfileID, wantUnits, "returned outbox payload")
	}
}

func assertExactBigintPayload(t *testing.T, payload []byte, profileID string, wantUnits int64, label string) {
	t.Helper()
	var got durableEnergyPayload
	if err := json.Unmarshal(payload, &got); err != nil {
		t.Errorf("decode %s with typed integers: %v", label, err)
		return
	}
	if got.ProfileID != profileID || got.Units != wantUnits || got.ReservedUnits != 0 || got.RegenAnchorAt != nil || got.Reason != "energy.materialized" {
		t.Errorf("%s=%+v, want profile=%s units=%d", label, got, profileID, wantUnits)
	}
}

type reservationExpectation struct {
	state              string
	closed             bool
	createdByOperation bool
	matchID            string
	readyRevision      int
}

type temporaryDatabase struct {
	admin, conn *pgx.Conn
	name, url   string
}

type seedData struct {
	profileID  string
	matchID    string
	generation int64
	version    int64
}

func (s seedData) command(key, kind string, at time.Time) storageenergy.Command {
	profile := s.profileID
	return storageenergy.Command{
		Operation: operation.EffectInput{OperationKey: key, RequestHash: hash(0x61), Kind: kind, ExpectedGeneration: s.generation, RequestProfileID: &profile, ExistingProfiles: []operation.ProfileExpectation{{ProfileID: profile, ExpectedVersion: s.version}}},
		ProfileID: profile,
		At:        at,
	}
}

func (s seedData) reservationCommand(key, kind string, at time.Time) storageenergy.ReservationCommand {
	command := s.command(key, kind, at)
	match := s.matchID
	command.Operation.ExistingMatchID = &match
	return storageenergy.ReservationCommand{Command: command, MatchID: match, ReadyRevision: 1}
}

func setup(t *testing.T, units int64, anchor time.Time) (struct{}, context.Context, *temporaryDatabase, seedData) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	t.Cleanup(cancel)
	db := migratedDB(t, ctx)
	return struct{}{}, ctx, db, seed(t, ctx, db.conn, units, anchor)
}

func newStore(t *testing.T, ctx context.Context, dsn string) *storageenergy.Store {
	t.Helper()
	p, err := storagepool.Open(ctx, storagepool.Config{ConnectionString: dsn, MaxConns: 4, MaxConnIdleTime: time.Minute, MaxConnLifetime: 2 * time.Minute, MaxConnLifetimeJitter: time.Second, AcquireTimeout: time.Second, SQLTimeout: 2 * time.Second})
	if err != nil {
		t.Fatalf("open D02 pool: %v", err)
	}
	t.Cleanup(p.Close)
	return storageenergy.New(operation.New(p))
}

func migratedDB(t *testing.T, ctx context.Context) *temporaryDatabase {
	t.Helper()
	base := os.Getenv(databaseURLEnv)
	if base == "" {
		t.Fatalf("%s is required", databaseURLEnv)
	}
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatalf("connect test database administrator: %v", err)
	}
	name := "bombers_d06_" + randomSuffix(t)
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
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
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := db.conn.Close(cleanup); err != nil {
			t.Errorf("close isolated connection: %v", err)
		}
		if _, err := db.admin.Exec(cleanup, "DROP DATABASE "+pgx.Identifier{db.name}.Sanitize()); err != nil {
			t.Errorf("drop isolated database: %v", err)
		}
		if err := db.admin.Close(cleanup); err != nil {
			t.Errorf("close test database administrator: %v", err)
		}
	})
	root := serverRoot(t)
	gooseBinary := os.Getenv("GOOSE_BIN")
	if gooseBinary == "" {
		gooseBinary = "goose"
	}
	cmd := exec.CommandContext(ctx, gooseBinary, "-dir", filepath.Join(root, "db/migrations"), "postgres", "up")
	cmd.Dir, cmd.Env = root, gooseEnv(dsn)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("apply D01 migrations: %v\n%s", err, redact(string(output), dsn))
	}
	return db
}

func seed(t *testing.T, ctx context.Context, conn *pgx.Conn, units int64, anchor time.Time) seedData {
	t.Helper()
	profileID, matchID, operationID := uuid(601), uuid(602), uuid(603)
	now := fixtureNow()
	mustExec(t, ctx, conn, "INSERT INTO catalog_entities (code,kind) VALUES ('joe','character')")
	mustExec(t, ctx, conn, "INSERT INTO content_releases (id,manifest,sha256,created_at) VALUES ('d06-release','{}'::jsonb,$1,$2)", hash(0x62), now)
	mustExec(t, ctx, conn, "INSERT INTO operations (id,operation_key,kind,request_hash,result,created_at) VALUES ($1,'seed:d06','seed',$2,'{}'::jsonb,$3)", operationID, hash(0x63), now)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO profiles (id,nickname_display,nickname_key,selected_character_code,experience,level,version,created_at,updated_at)
		VALUES ($1,'D06 Test','d06-test','joe',0,1,1,$2,$2)`, profileID, now); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO profile_characters (profile_id,character_code,acquired_operation_id,acquired_at) VALUES ($1,'joe',$2,$3)", profileID, operationID, now); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	var persistedAnchor any
	if !anchor.IsZero() {
		persistedAnchor = anchor
	}
	mustExec(t, ctx, conn, "INSERT INTO profile_energy (profile_id,units,reserved_units,regen_anchor_at) VALUES ($1,$2,0,$3)", profileID, units, persistedAnchor)
	mustExec(t, ctx, conn, "INSERT INTO runtime_control (id,generation,instance_id,started_at,state) VALUES (1,2,$1,$2,'serving')", uuid(604), now)
	mustExec(t, ctx, conn, `INSERT INTO matches (id,room_id,owner_generation,content_release_id,map_code,random_seed,state,started_at,ended_at,finish_reason,terminal_operation_id)
		VALUES ($1,$2,2,'d06-release',NULL,$3,'preparing',NULL,NULL,NULL,NULL)`, matchID, uuid(605), []byte{1})
	mustExec(t, ctx, conn, `INSERT INTO match_participants (match_id,profile_id,slot,state,ready_revision,character_code,loadout_snapshot,entry_energy,eliminated_at_ms,elimination_group,death_reason,outcome,place_from,place_to,awarded_xp)
		VALUES ($1,$2,0,'ready',1,'joe',NULL,0,NULL,NULL,NULL,NULL,NULL,NULL,0)`, matchID, profileID)
	return seedData{profileID: profileID, matchID: matchID, generation: 2, version: 1}
}

func assertState(t *testing.T, got domain.State, units int64, reserved int, anchor *time.Time) {
	t.Helper()
	if got.Units != units || got.ReservedUnits != reserved {
		t.Fatalf("state=%+v, want units/reserved=%d/%d", got, units, reserved)
	}
	if anchor == nil {
		if got.RegenAnchorAt != nil {
			t.Fatalf("state anchor=%v, want nil", got.RegenAnchorAt)
		}
	} else if got.RegenAnchorAt == nil || !got.RegenAnchorAt.Equal(*anchor) {
		t.Fatalf("state anchor=%v, want %v", got.RegenAnchorAt, *anchor)
	}
}

type durableExpectation struct {
	kind        string
	before      domain.State
	after       domain.State
	reason      string
	outboxType  string
	reservation *reservationExpectation
}

type durableEnergyPayload struct {
	ProfileID     string     `json:"profile_id"`
	Units         int64      `json:"units"`
	ReservedUnits int        `json:"reserved_units"`
	RegenAnchorAt *time.Time `json:"regen_anchor_at"`
	Reason        string     `json:"reason"`
}

func assertDurable(t *testing.T, ctx context.Context, conn *pgx.Conn, seed seedData, receipt storageenergy.Receipt, want durableExpectation) {
	t.Helper()
	assertState(t, receipt.State, want.after.Units, want.after.ReservedUnits, want.after.RegenAnchorAt)
	var gotUnits int64
	var gotReserved int
	var gotAnchor *time.Time
	mustScan(t, ctx, conn, "SELECT units,reserved_units,regen_anchor_at FROM profile_energy WHERE profile_id=$1", []any{&gotUnits, &gotReserved, &gotAnchor}, seed.profileID)
	assertState(t, domain.State{Units: gotUnits, ReservedUnits: gotReserved, RegenAnchorAt: gotAnchor}, want.after.Units, want.after.ReservedUnits, want.after.RegenAnchorAt)
	var version int64
	var operationKind string
	var operationResult []byte
	var operationCreated time.Time
	mustScan(t, ctx, conn, "SELECT version FROM profiles WHERE id=$1", &version, seed.profileID)
	mustScan(t, ctx, conn, "SELECT kind,result,created_at FROM operations WHERE id=$1", []any{&operationKind, &operationResult, &operationCreated}, receipt.Operation.OperationID)
	if operationKind != want.kind || receipt.Operation.Format != operation.EffectReceiptFormat || version != seed.version+1 || receipt.Operation.Replay || len(receipt.Operation.Profiles) != 1 || receipt.Operation.Profiles[0].ProfileID != seed.profileID || receipt.Operation.Profiles[0].Version != version || len(receipt.Operation.Profiles[0].Outboxes) != 1 || receipt.Operation.Profiles[0].Outboxes[0].Type != want.outboxType {
		t.Fatalf("D03 receipt/version is incomplete: %+v version=%d", receipt.Operation, version)
	}
	wantPayload := durableEnergyPayload{ProfileID: seed.profileID, Units: want.after.Units, ReservedUnits: want.after.ReservedUnits, RegenAnchorAt: want.after.RegenAnchorAt, Reason: want.reason}
	wantJSON, err := json.Marshal(wantPayload)
	if err != nil {
		t.Fatalf("marshal expected energy payload: %v", err)
	}
	if !jsonEqual(receipt.Operation.Outcome, wantJSON) {
		t.Fatalf("operation outcome=%s, want %s", receipt.Operation.Outcome, wantJSON)
	}
	var decoded durableEnergyPayload
	if err := json.Unmarshal(receipt.Operation.Outcome, &decoded); err != nil || decoded.ProfileID != seed.profileID || decoded.Units != receipt.State.Units || decoded.ReservedUnits != receipt.State.ReservedUnits || !sameAnchor(decoded.RegenAnchorAt, receipt.State.RegenAnchorAt) || decoded.Reason != want.reason {
		t.Fatalf("outcome does not encode Receipt.State: %+v err=%v", decoded, err)
	}
	var stored operation.EffectReceipt
	if err := json.Unmarshal(operationResult, &stored); err != nil || !effectReceiptsEqual(stored, receipt.Operation) {
		t.Fatalf("stored D03 outcome differs: %v", err)
	}
	var journalReason string
	var journalCreated time.Time
	var entries, reservations int
	mustScan(t, ctx, conn, "SELECT count(*) FROM energy_entries WHERE operation_id=$1 AND profile_id=$2", &entries, receipt.Operation.OperationID, seed.profileID)
	mustScan(t, ctx, conn, "SELECT count(*) FROM energy_reservations WHERE profile_id=$1", &reservations, seed.profileID)
	if entries != 1 || (want.reservation == nil && reservations != 0) || (want.reservation != nil && reservations != 1) {
		t.Fatalf("durable rows kind/entries/reservations=%q/%d/%d", operationKind, entries, reservations)
	}
	if want.reservation != nil {
		var matchID, state string
		var readyRevision, units int
		var createdAt time.Time
		var closedAt *time.Time
		mustScan(t, ctx, conn, "SELECT match_id,ready_revision,units,state,created_at,closed_at FROM energy_reservations WHERE profile_id=$1", []any{&matchID, &readyRevision, &units, &state, &createdAt, &closedAt}, seed.profileID)
		wantMatchID := want.reservation.matchID
		if wantMatchID == "" {
			wantMatchID = seed.matchID
		}
		wantReadyRevision := want.reservation.readyRevision
		if wantReadyRevision == 0 {
			wantReadyRevision = 1
		}
		if matchID != wantMatchID || readyRevision != wantReadyRevision || units != domain.EntryCost || state != want.reservation.state || (closedAt != nil) != want.reservation.closed {
			t.Fatalf("reservation=%s/%d/%d/%s/%v", matchID, readyRevision, units, state, closedAt)
		}
		if want.reservation.createdByOperation && !createdAt.Equal(operationCreated) {
			t.Fatalf("reservation created_at=%v, want operation time %v", createdAt, operationCreated)
		}
		if want.reservation.closed && (closedAt == nil || !closedAt.Equal(operationCreated)) {
			t.Fatalf("reservation closed_at=%v, want operation time %v", closedAt, operationCreated)
		}
	}
	var unitsDelta, unitsAfter int64
	var reservedDelta, reservedAfter int
	mustScan(t, ctx, conn, "SELECT units_delta,reserved_delta,units_after,reserved_after,reason,created_at FROM energy_entries WHERE operation_id=$1 AND profile_id=$2", []any{&unitsDelta, &reservedDelta, &unitsAfter, &reservedAfter, &journalReason, &journalCreated}, receipt.Operation.OperationID, seed.profileID)
	if unitsDelta != want.after.Units-want.before.Units || reservedDelta != want.after.ReservedUnits-want.before.ReservedUnits || unitsAfter != want.after.Units || reservedAfter != want.after.ReservedUnits || journalReason != want.reason || !journalCreated.Equal(operationCreated) {
		t.Fatalf("journal delta/after/reason=%d/%d/%d/%d/%s", unitsDelta, reservedDelta, unitsAfter, reservedAfter, journalReason)
	}
	outbox := receipt.Operation.Profiles[0].Outboxes[0]
	var outboxOperationID, outboxProfileID, outboxType string
	var outboxVersion int64
	var outboxPayload []byte
	var outboxCreated time.Time
	var deliveredAt *time.Time
	var attempts int
	mustScan(t, ctx, conn, "SELECT operation_id,profile_id,profile_version,type,payload,created_at,delivered_at,attempts FROM outbox_events WHERE id=$1", []any{&outboxOperationID, &outboxProfileID, &outboxVersion, &outboxType, &outboxPayload, &outboxCreated, &deliveredAt, &attempts}, outbox.ID)
	if outboxOperationID != receipt.Operation.OperationID || outboxProfileID != seed.profileID || outboxVersion != version || outboxType != want.outboxType || !jsonEqual(outboxPayload, wantJSON) || !jsonEqual(outbox.Payload, wantJSON) || !outboxCreated.Equal(operationCreated) || deliveredAt != nil || attempts != 0 {
		t.Fatal("stored outbox identity/version/type/payload/time differs from durable receipt")
	}
}

func effectReceiptsEqual(stored, returned operation.EffectReceipt) bool {
	if stored.Format != returned.Format || stored.OperationID != returned.OperationID || stored.Replay || !jsonEqual(stored.Outcome, returned.Outcome) || len(stored.Profiles) != len(returned.Profiles) {
		return false
	}
	for index := range stored.Profiles {
		left, right := stored.Profiles[index], returned.Profiles[index]
		if left.ProfileID != right.ProfileID || left.Version != right.Version || len(left.Outboxes) != len(right.Outboxes) {
			return false
		}
		for outboxIndex := range left.Outboxes {
			leftOutbox, rightOutbox := left.Outboxes[outboxIndex], right.Outboxes[outboxIndex]
			if leftOutbox.ID != rightOutbox.ID || leftOutbox.Type != rightOutbox.Type || !jsonEqual(leftOutbox.Payload, rightOutbox.Payload) {
				return false
			}
		}
	}
	return true
}

func jsonEqual(a, b []byte) bool {
	var av, bv any
	return decodeJSONNumberPreserving(a, &av) == nil && decodeJSONNumberPreserving(b, &bv) == nil && reflect.DeepEqual(av, bv)
}

func decodeJSONNumberPreserving(data []byte, value any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	return decoder.Decode(value)
}

func mustExec(t *testing.T, ctx context.Context, conn *pgx.Conn, query string, args ...any) {
	t.Helper()
	if _, err := conn.Exec(ctx, query, args...); err != nil {
		t.Fatalf("SQL: %v", err)
	}
}

func mustScan(t *testing.T, ctx context.Context, conn *pgx.Conn, query string, dst any, args ...any) {
	t.Helper()
	if values, ok := dst.([]any); ok {
		if err := conn.QueryRow(ctx, query, args...).Scan(values...); err != nil {
			t.Fatalf("scan: %v", err)
		}
		return
	}
	if err := conn.QueryRow(ctx, query, args...).Scan(dst); err != nil {
		t.Fatalf("scan: %v", err)
	}
}

func fixtureNow() time.Time { return time.Date(2030, 1, 1, 0, 10, 0, 0, time.UTC) }

func hash(value byte) []byte { return bytesOf(32, value) }
func bytesOf(n int, value byte) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = value
	}
	return b
}
func uuid(n int) string { return fmt.Sprintf("00000000-0000-0000-0000-%012x", n) }

func randomSuffix(t *testing.T) string {
	t.Helper()
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

func dbURL(t *testing.T, base, name string) string {
	t.Helper()
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		t.Fatal("invalid TEST_DATABASE_URL")
	}
	u.Path, u.RawPath = "/"+name, ""
	return u.String()
}

func serverRoot(t *testing.T) string {
	t.Helper()
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("locate server root")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(source), "../../.."))
}

func gooseEnv(dsn string) []string {
	env := make([]string, 0, len(os.Environ())+1)
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "GOOSE_DBSTRING=") {
			env = append(env, entry)
		}
	}
	return append(env, "GOOSE_DBSTRING="+dsn)
}

func redact(value, dsn string) string { return strings.ReplaceAll(value, dsn, "[TEST_DATABASE_URL]") }
