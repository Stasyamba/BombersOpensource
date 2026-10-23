//go:build integration

package d06_test

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"testing"
	"time"

	domain "github.com/Stasyamba/BombersOpensource/server/internal/energy"
	storageenergy "github.com/Stasyamba/BombersOpensource/server/internal/storage/energy"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	storagepool "github.com/Stasyamba/BombersOpensource/server/internal/storage/pool"
	"github.com/jackc/pgx/v5"
)

var (
	errD06Rollback      = errors.New("d06 controlled before-commit rollback")
	errD06MatchTerminal = errors.New("d06 test composite match is already terminal")
)

func TestIntegrationD06K02CompositeStartCommitsAllParticipants(t *testing.T) {
	ctx, db, profiles, matchID := setupComposite(t, "start")
	store := newStore(t, ctx, db.url)
	at := fixtureNow()
	input := compositeInput(profiles, matchID, "d06:composite:start")
	receipt, err := operation.New(storeOperations(t, ctx, db.url)).ExecuteEffect(ctx, input, compositeEnergyEffect{
		energy:     store,
		kind:       storageenergy.CommitAction,
		at:         at,
		match:      matchID,
		profiles:   profiles,
		transition: "started",
	})
	if err != nil {
		t.Fatalf("composite start: %v", err)
	}
	assertCompositeReceipt(t, receipt, profiles, "started", 37, 0, "energy.committed", &at, false)
	assertCompositeStartRows(t, ctx, db.conn, profiles, matchID, receipt, at)
}

func TestIntegrationD06K01K02ComposableMaterializeReserveRelease(t *testing.T) {
	t.Run("materialize", func(t *testing.T) {
		anchor := fixtureNow().Add(-domain.RegenInterval - 50*time.Second)
		_, ctx, db, seed := setup(t, 37, anchor)
		profiles := []compositeProfile{{id: seed.profileID, version: seed.version}}
		store := newStore(t, ctx, db.url)
		receipt, err := operation.New(storeOperations(t, ctx, db.url)).ExecuteEffect(
			ctx,
			compositeInputNoMatch(profiles, "d06:composite:materialize", "d06.composite"),
			compositeEnergyEffect{energy: store, kind: storageenergy.MaterializeAction, at: fixtureNow(), profiles: profiles, transition: "materialized"},
		)
		if err != nil {
			t.Fatalf("composable materialize: %v", err)
		}
		wantAnchor := anchor.Add(domain.RegenInterval)
		assertCompositeReceipt(t, receipt, profiles, "materialized", 38, 0, "energy.materialized", &wantAnchor, false)
		assertSingleCompositeEnergyRows(t, ctx, db.conn, profiles[0], receipt, energyRowExpectation{
			kind: "d06.composite", units: 38, reserved: 0, anchor: &wantAnchor, unitsDelta: 1, reservedDelta: 0, reason: "energy.materialized",
		})
	})

	t.Run("reserve after materialization", func(t *testing.T) {
		anchor := fixtureNow().Add(-domain.RegenInterval - 50*time.Second)
		_, ctx, db, seed := setup(t, 37, anchor)
		profiles := []compositeProfile{{id: seed.profileID, version: seed.version}}
		store := newStore(t, ctx, db.url)
		receipt, err := operation.New(storeOperations(t, ctx, db.url)).ExecuteEffect(
			ctx,
			compositeInput(profiles, seed.matchID, "d06:composite:reserve"),
			compositeEnergyEffect{energy: store, kind: storageenergy.ReserveAction, at: fixtureNow(), match: seed.matchID, profiles: profiles, transition: "reserved"},
		)
		if err != nil {
			t.Fatalf("composable reserve: %v", err)
		}
		wantAnchor := anchor.Add(domain.RegenInterval)
		assertCompositeReceipt(t, receipt, profiles, "reserved", 38, 3, "energy.reserved", &wantAnchor, false)
		assertSingleCompositeEnergyRows(t, ctx, db.conn, profiles[0], receipt, energyRowExpectation{
			kind: "d06.composite", units: 38, reserved: 3, anchor: &wantAnchor, unitsDelta: 1, reservedDelta: 3, reason: "energy.reserved",
			reservation: &reservationExpectation{state: "reserved", createdByOperation: true, matchID: seed.matchID, readyRevision: 1},
		})
	})

	t.Run("release after materialization", func(t *testing.T) {
		ctx, db, seed := setupReservedTransition(t)
		anchor := fixtureNow().Add(-domain.RegenInterval - 50*time.Second)
		mustExec(t, ctx, db.conn, "UPDATE profile_energy SET units=37,regen_anchor_at=$1 WHERE profile_id=$2", anchor, seed.profileID)
		profiles := []compositeProfile{{id: seed.profileID, version: seed.version}}
		store := newStore(t, ctx, db.url)
		receipt, err := operation.New(storeOperations(t, ctx, db.url)).ExecuteEffect(
			ctx,
			compositeInput(profiles, seed.matchID, "d06:composite:release"),
			compositeEnergyEffect{energy: store, kind: storageenergy.ReleaseAction, at: fixtureNow(), match: seed.matchID, profiles: profiles, transition: "released"},
		)
		if err != nil {
			t.Fatalf("composable release: %v", err)
		}
		wantAnchor := anchor.Add(domain.RegenInterval)
		assertCompositeReceipt(t, receipt, profiles, "released", 38, 0, "energy.released", &wantAnchor, false)
		assertSingleCompositeEnergyRows(t, ctx, db.conn, profiles[0], receipt, energyRowExpectation{
			kind: "d06.composite", units: 38, reserved: 0, anchor: &wantAnchor, unitsDelta: 1, reservedDelta: -3, reason: "energy.released",
			reservation: &reservationExpectation{state: "released", closed: true, matchID: seed.matchID, readyRevision: 1},
		})
	})
}

func TestIntegrationD06K03CompositeCancelRefundsRunningParticipantsOnce(t *testing.T) {
	ctx, db, profiles, matchID := setupComposite(t, "cancel")
	store := newStore(t, ctx, db.url)
	at := fixtureNow()
	input := compositeInput(profiles, matchID, "d06:composite:cancel")
	effect := compositeEnergyEffect{energy: store, kind: storageenergy.RefundAction, at: at, match: matchID, profiles: profiles, transition: "canceled"}
	operations := operation.New(storeOperations(t, ctx, db.url))
	first, err := operations.ExecuteEffect(ctx, input, effect)
	if err != nil {
		t.Fatalf("composite cancel: %v", err)
	}
	assertCompositeReceipt(t, first, profiles, "canceled", 41, 0, "energy.refunded", nil, false)
	assertCompositeCancelRows(t, ctx, db.conn, profiles, matchID, first)
	// This alters current state after the original commit; replay must still
	// return the originally stored state and its nil recovery anchor.
	mustExec(t, ctx, db.conn, "UPDATE profile_energy SET units=55,reserved_units=0,regen_anchor_at=NULL WHERE profile_id=$1", profiles[0].id)
	replayed, err := operations.ExecuteEffect(ctx, input, effect)
	if err != nil {
		t.Fatalf("composite cancel replay: %v", err)
	}
	assertCompositeReceipt(t, replayed, profiles, "canceled", 41, 0, "energy.refunded", nil, true)
	if replayed.OperationID != first.OperationID || !effectReceiptsEqual(first, replayed) {
		t.Fatalf("composite cancel replay=(%+v,%v), want exact D03 replay", replayed, err)
	}
	assertCompositeReplayCurrentRows(t, ctx, db.conn, profiles, matchID, first, []int64{55, 41})
}

func TestIntegrationD06K03DifferentKeyCancelIsTerminalBeforeEnergyMutation(t *testing.T) {
	ctx, db, profiles, matchID := setupComposite(t, "cancel")
	store := newStore(t, ctx, db.url)
	at := fixtureNow()
	operations := operation.New(storeOperations(t, ctx, db.url))
	first, err := operations.ExecuteEffect(ctx, compositeInput(profiles, matchID, "d06:composite:terminal:first"), compositeEnergyEffect{energy: store, kind: storageenergy.RefundAction, at: at, match: matchID, profiles: profiles, transition: "canceled"})
	if err != nil {
		t.Fatalf("first cancel: %v", err)
	}
	current := profilesWithVersion(profiles, 2)
	_, err = operations.ExecuteEffect(ctx, compositeInput(current, matchID, "d06:composite:terminal:second"), compositeEnergyEffect{energy: store, kind: storageenergy.RefundAction, at: at, match: matchID, profiles: current, transition: "canceled"})
	if !errors.Is(err, errD06MatchTerminal) {
		t.Fatalf("second current-version cancel error=%v, want terminal sentinel", err)
	}
	assertCompositeCancelRows(t, ctx, db.conn, profiles, matchID, first)
	assertNoOperationKey(t, ctx, db.conn, "d06:composite:terminal:second")
}

func TestIntegrationD06K03CancelRefundMayExceedFreeCap(t *testing.T) {
	ctx, db, profiles, matchID := setupComposite(t, "cancel")
	for _, profile := range profiles {
		mustExec(t, ctx, db.conn, "UPDATE profile_energy SET units=45,reserved_units=0,regen_anchor_at=NULL WHERE profile_id=$1", profile.id)
	}
	store := newStore(t, ctx, db.url)
	receipt, err := operation.New(storeOperations(t, ctx, db.url)).ExecuteEffect(ctx, compositeInput(profiles, matchID, "d06:composite:cancel:above-cap"), compositeEnergyEffect{energy: store, kind: storageenergy.RefundAction, at: fixtureNow(), match: matchID, profiles: profiles, transition: "canceled"})
	if err != nil {
		t.Fatalf("above-cap cancel: %v", err)
	}
	assertCompositeReceipt(t, receipt, profiles, "canceled", 48, 0, "energy.refunded", nil, false)
	assertCompositeEnergyRows(t, ctx, db.conn, profiles, matchID, receipt, 48, 0, nil, 3, 0, "energy.refunded", "committed", true)
}

func TestIntegrationD06K03DifferentKeyCancelRaceHasOneRefund(t *testing.T) {
	ctx, db, profiles, matchID := setupComposite(t, "cancel")
	store := newStore(t, ctx, db.url)
	type reply struct {
		key     string
		receipt operation.EffectReceipt
		err     error
	}
	start, replies := make(chan struct{}), make(chan reply, 2)
	stores := []*operation.Store{
		operation.New(storeOperations(t, ctx, db.url)),
		operation.New(storeOperations(t, ctx, db.url)),
	}
	for index, key := range []string{"d06:composite:race:a", "d06:composite:race:b"} {
		input := compositeInput(profiles, matchID, key)
		for i := range input.ExistingProfiles {
			input.ExistingProfiles[i].ExpectedVersion = 0
		}
		go func(key string, operations *operation.Store, input operation.EffectInput) {
			<-start
			r, err := operations.ExecuteEffect(ctx, input, compositeEnergyEffect{energy: store, kind: storageenergy.RefundAction, at: fixtureNow(), match: matchID, profiles: profiles, transition: "canceled"})
			replies <- reply{key: key, receipt: r, err: err}
		}(key, stores[index], input)
	}
	close(start)
	first, second := <-replies, <-replies
	var committed operation.EffectReceipt
	var terminal reply
	for _, got := range []reply{first, second} {
		if got.err == nil {
			if committed.OperationID != "" {
				t.Fatalf("cancel race has two commits: %+v/%+v", first, second)
			}
			committed = got.receipt
		} else {
			if terminal.err != nil {
				t.Fatalf("cancel race has two errors: %+v/%+v", first, second)
			}
			terminal = got
		}
	}
	if committed.OperationID == "" || !errors.Is(terminal.err, errD06MatchTerminal) {
		t.Fatalf("cancel race=%+v/%+v, want one commit and terminal refusal", first, second)
	}
	assertCompositeCancelRows(t, ctx, db.conn, profiles, matchID, committed)
	assertNoOperationKey(t, ctx, db.conn, terminal.key)
	var entries, operations, outboxes int
	mustScan(t, ctx, db.conn, "SELECT count(*) FROM energy_entries", &entries)
	mustScan(t, ctx, db.conn, "SELECT count(*) FROM operations WHERE operation_key IN ('d06:composite:race:a','d06:composite:race:b')", &operations)
	mustScan(t, ctx, db.conn, "SELECT count(*) FROM outbox_events WHERE operation_id=$1", &outboxes, committed.OperationID)
	if entries != len(profiles) || operations != 1 || outboxes != len(profiles) {
		t.Fatalf("cancel race entries/operations/outboxes=%d/%d/%d", entries, operations, outboxes)
	}
}

func TestIntegrationD06K03CompositeLevelMinimumDurable(t *testing.T) {
	for _, tc := range []struct {
		name                string
		before, want, delta int64
		anchor              time.Time
	}{
		{"raise_25_to_40", 25, 40, 15, fixtureNow()},
		{"preserve_45", 45, 45, 0, time.Time{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, ctx, db, seed := setup(t, tc.before, tc.anchor)
			profiles := []compositeProfile{{id: seed.profileID, version: seed.version}}
			store := newStore(t, ctx, db.url)
			receipt, err := operation.New(storeOperations(t, ctx, db.url)).ExecuteEffect(ctx, compositeInputNoMatch(profiles, "d06:composite:level:"+tc.name, "d06.composite.level"), compositeEnergyEffect{energy: store, kind: storageenergy.LevelMinimumAction, at: fixtureNow(), profiles: profiles, transition: "level_minimum"})
			if err != nil {
				t.Fatalf("level composite: %v", err)
			}
			assertCompositeReceipt(t, receipt, profiles, "level_minimum", tc.want, 0, "energy.level_minimum", nil, false)
			assertSingleCompositeEnergyRows(t, ctx, db.conn, profiles[0], receipt, energyRowExpectation{
				kind: "d06.composite.level", units: tc.want, reserved: 0, anchor: nil, unitsDelta: tc.delta, reservedDelta: 0, reason: "energy.level_minimum",
			})
		})
	}
}

func TestIntegrationD06K02BeforeCommitRollbackCoversCompositeRows(t *testing.T) {
	ctx, db, profiles, matchID := setupComposite(t, "start")
	before := compositeRootSnapshot(t, ctx, db.conn, matchID)
	energyStore := newStore(t, ctx, db.url)
	reached := false
	operations := operation.NewForIntegrationTests(storeOperations(t, ctx, db.url), operation.IntegrationFaults{
		BeforeCommit: func(context.Context, pgx.Tx, int) error {
			reached = true
			return errD06Rollback
		},
	})
	_, err := operations.ExecuteEffect(ctx, compositeInput(profiles, matchID, "d06:composite:rollback"), compositeEnergyEffect{
		energy: energyStore, kind: storageenergy.CommitAction, at: fixtureNow(), match: matchID, profiles: profiles, transition: "started",
	})
	if !reached {
		t.Fatal("D03 BeforeCommit hook was not reached after composite D06 staging")
	}
	if !errors.Is(err, errD06Rollback) {
		t.Fatalf("composite rollback error=%v, want sentinel", err)
	}
	assertCompositeInitialRows(t, ctx, db.conn, profiles, matchID)
	after := compositeRootSnapshot(t, ctx, db.conn, matchID)
	if !jsonEqual(before, after) {
		t.Fatalf("rollback changed match/participant/profile/energy/reservation roots\nbefore=%s\nafter=%s", before, after)
	}
}

type compositeProfile struct {
	id      string
	version int64
}

type compositeEnergyEffect struct {
	energy        *storageenergy.Store
	kind          storageenergy.Action
	at            time.Time
	match         string
	profiles      []compositeProfile
	transition    string
	readyRevision int
}

func (e compositeEnergyEffect) Apply(ctx context.Context, tx pgx.Tx, effect operation.EffectContext) (operation.EffectResult, error) {
	if e.transition == "canceled" {
		result, err := tx.Exec(ctx, "UPDATE matches SET state='canceled',ended_at=$1 WHERE id=$2 AND state='running'", effect.Now, e.match)
		if err != nil {
			return operation.EffectResult{}, err
		}
		if result.RowsAffected() != 1 {
			return operation.EffectResult{}, errD06MatchTerminal
		}
	}
	states := make([]compositeOutcomeProfile, 0, len(e.profiles))
	readyRevision := e.readyRevision
	if readyRevision == 0 {
		readyRevision = 1
	}
	for _, profile := range e.profiles {
		applied, err := e.energy.Apply(ctx, tx, effect, storageenergy.Mutation{Action: e.kind, ProfileID: profile.id, MatchID: e.match, ReadyRevision: readyRevision, At: e.at})
		if err != nil {
			return operation.EffectResult{}, err
		}
		states = append(states, compositeOutcomeProfile{ProfileID: profile.id, Units: applied.State.Units, ReservedUnits: applied.State.ReservedUnits, RegenAnchorAt: applied.State.RegenAnchorAt, Reason: applied.Reason})
	}
	switch e.transition {
	case "started":
		if _, err := tx.Exec(ctx, "UPDATE matches SET state='running',map_code='field',started_at=$1 WHERE id=$2 AND state='preparing'", effect.Now, e.match); err != nil {
			return operation.EffectResult{}, err
		}
		if _, err := tx.Exec(ctx, "UPDATE match_participants SET state='playing',entry_energy=3 WHERE match_id=$1 AND state='ready' AND entry_energy=0", e.match); err != nil {
			return operation.EffectResult{}, err
		}
	case "canceled":
		if _, err := tx.Exec(ctx, "UPDATE match_participants SET state='done',outcome='canceled' WHERE match_id=$1 AND state='playing' AND entry_energy=3", e.match); err != nil {
			return operation.EffectResult{}, err
		}
	}
	outcome, err := json.Marshal(compositeOutcome{Transition: e.transition, Profiles: states})
	if err != nil {
		return operation.EffectResult{}, err
	}
	writes := make([]operation.VersionWrite, 0, len(e.profiles))
	outbox := make([]operation.OutboxDescriptor, 0, len(e.profiles))
	for _, profile := range e.profiles {
		writes = append(writes, operation.VersionWrite{ProfileID: profile.id, ExpectedVersion: profile.version, Version: profile.version + 1})
		payload, err := json.Marshal(compositeOutbox{Transition: e.transition, ProfileID: profile.id})
		if err != nil {
			return operation.EffectResult{}, err
		}
		outbox = append(outbox, operation.OutboxDescriptor{ProfileID: profile.id, ProfileVersion: profile.version + 1, Type: "energy." + e.transition, Payload: payload})
	}
	return operation.EffectResult{Outcome: outcome, VersionWrites: writes, Outbox: outbox}, nil
}

type compositeOutcome struct {
	Transition string                    `json:"transition"`
	Profiles   []compositeOutcomeProfile `json:"profiles"`
}

type compositeOutcomeProfile struct {
	ProfileID     string     `json:"profile_id"`
	Units         int64      `json:"units"`
	ReservedUnits int        `json:"reserved_units"`
	RegenAnchorAt *time.Time `json:"regen_anchor_at"`
	Reason        string     `json:"reason"`
}

type compositeOutbox struct {
	Transition string `json:"transition"`
	ProfileID  string `json:"profile_id"`
}

func compositeInput(profiles []compositeProfile, matchID, key string) operation.EffectInput {
	existing := make([]operation.ProfileExpectation, 0, len(profiles))
	for _, profile := range profiles {
		existing = append(existing, operation.ProfileExpectation{ProfileID: profile.id, ExpectedVersion: profile.version})
	}
	match := matchID
	return operation.EffectInput{OperationKey: key, RequestHash: hash(0x79), Kind: "d06.composite", ExpectedGeneration: 2, ExistingMatchID: &match, ExistingProfiles: existing}
}

func compositeInputNoMatch(profiles []compositeProfile, key, kind string) operation.EffectInput {
	existing := make([]operation.ProfileExpectation, 0, len(profiles))
	for _, profile := range profiles {
		existing = append(existing, operation.ProfileExpectation{ProfileID: profile.id, ExpectedVersion: profile.version})
	}
	return operation.EffectInput{OperationKey: key, RequestHash: hash(0x7a), Kind: kind, ExpectedGeneration: 2, ExistingProfiles: existing}
}

func setupComposite(t *testing.T, mode string) (context.Context, *temporaryDatabase, []compositeProfile, string) {
	t.Helper()
	_, ctx, db, first := setup(t, 40, time.Time{})
	now := fixtureNow()
	mustExec(t, ctx, db.conn, "INSERT INTO catalog_entities (code,kind) VALUES ('field','map')")
	profiles := []compositeProfile{{id: first.profileID, version: 1}, {id: uuid(610), version: 1}}
	seedCompositePeer(t, ctx, db.conn, profiles[1], now)
	for index, profile := range profiles {
		if index > 0 {
			mustExec(t, ctx, db.conn, "INSERT INTO match_participants (match_id,profile_id,slot,state,ready_revision,character_code,loadout_snapshot,entry_energy,eliminated_at_ms,elimination_group,death_reason,outcome,place_from,place_to,awarded_xp) VALUES ($1,$2,$3,'ready',1,'joe',NULL,0,NULL,NULL,NULL,NULL,NULL,NULL,0)", first.matchID, profile.id, index)
		}
		mustExec(t, ctx, db.conn, "UPDATE profile_energy SET units=40,reserved_units=3,regen_anchor_at=NULL WHERE profile_id=$1", profile.id)
		mustExec(t, ctx, db.conn, "INSERT INTO energy_reservations (id,match_id,profile_id,ready_revision,units,state,created_at,closed_at) VALUES ($1,$2,$3,1,3,'reserved',$4,NULL)", uuid(620+index), first.matchID, profile.id, now)
	}
	if mode == "cancel" {
		mustExec(t, ctx, db.conn, "UPDATE matches SET state='running',map_code='field',started_at=$1 WHERE id=$2", now, first.matchID)
		mustExec(t, ctx, db.conn, "UPDATE match_participants SET state='playing',entry_energy=3 WHERE match_id=$1", first.matchID)
		mustExec(t, ctx, db.conn, "UPDATE energy_reservations SET state='committed',closed_at=$1 WHERE match_id=$2", now, first.matchID)
		for _, profile := range profiles {
			mustExec(t, ctx, db.conn, "UPDATE profile_energy SET units=38,reserved_units=0,regen_anchor_at=$1 WHERE profile_id=$2", now, profile.id)
		}
	}
	sort.Slice(profiles, func(i, j int) bool { return profiles[i].id < profiles[j].id })
	return ctx, db, profiles, first.matchID
}

func seedCompositePeer(t *testing.T, ctx context.Context, conn *pgx.Conn, profile compositeProfile, now time.Time) {
	t.Helper()
	var operationID string
	mustScan(t, ctx, conn, "SELECT id FROM operations WHERE operation_key='seed:d06'", &operationID)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO profiles (id,nickname_display,nickname_key,selected_character_code,experience,level,version,created_at,updated_at) VALUES ($1,'D06 Peer','d06-peer','joe',0,1,$2,$3,$3)", profile.id, profile.version, now); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO profile_characters (profile_id,character_code,acquired_operation_id,acquired_at) VALUES ($1,'joe',$2,$3)", profile.id, operationID, now); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	mustExec(t, ctx, conn, "INSERT INTO profile_energy (profile_id,units,reserved_units,regen_anchor_at) VALUES ($1,40,0,NULL)", profile.id)
}

func storeOperations(t *testing.T, ctx context.Context, dsn string) *storagepool.Pool {
	t.Helper()
	p, err := storagepool.Open(ctx, storagepool.Config{ConnectionString: dsn, MaxConns: 4, MaxConnIdleTime: time.Minute, MaxConnLifetime: 2 * time.Minute, MaxConnLifetimeJitter: time.Second, AcquireTimeout: time.Second, SQLTimeout: 2 * time.Second})
	if err != nil {
		t.Fatalf("open D02 pool for composite effect: %v", err)
	}
	t.Cleanup(p.Close)
	return p
}

func assertCompositeReceipt(t *testing.T, receipt operation.EffectReceipt, profiles []compositeProfile, transition string, units int64, reserved int, reason string, anchor *time.Time, replay bool) {
	t.Helper()
	if receipt.Format != operation.EffectReceiptFormat || receipt.Replay != replay || len(receipt.Profiles) != len(profiles) {
		t.Fatalf("composite receipt header=%+v", receipt)
	}
	var outcome compositeOutcome
	if err := json.Unmarshal(receipt.Outcome, &outcome); err != nil {
		t.Fatalf("decode composite outcome: %v", err)
	}
	if outcome.Transition != transition || len(outcome.Profiles) != len(profiles) {
		t.Fatalf("outcome=%+v", outcome)
	}
	for index, profile := range profiles {
		got := receipt.Profiles[index]
		if got.ProfileID != profile.id || got.Version != profile.version+1 || len(got.Outboxes) != 1 || got.Outboxes[0].Type != "energy."+transition {
			t.Fatalf("receipt profile[%d]=%+v", index, got)
		}
		var payload compositeOutbox
		if err := json.Unmarshal(got.Outboxes[0].Payload, &payload); err != nil || payload != (compositeOutbox{Transition: transition, ProfileID: profile.id}) {
			t.Fatalf("outbox payload[%d]=%s err=%v", index, got.Outboxes[0].Payload, err)
		}
		state := outcome.Profiles[index]
		if state.ProfileID != profile.id || state.Units != units || state.ReservedUnits != reserved || state.Reason != reason || !sameAnchor(state.RegenAnchorAt, anchor) {
			t.Fatalf("outcome profile[%d]=%+v", index, state)
		}
	}
}

type energyRowExpectation struct {
	kind          string
	units         int64
	reserved      int
	anchor        *time.Time
	unitsDelta    int64
	reservedDelta int
	reason        string
	reservation   *reservationExpectation
}

func assertSingleCompositeEnergyRows(t *testing.T, ctx context.Context, conn *pgx.Conn, profile compositeProfile, receipt operation.EffectReceipt, want energyRowExpectation) {
	t.Helper()
	operationCreated := assertStoredCompositeReceipt(t, ctx, conn, receipt, want.kind)
	var version, units, unitsDelta, unitsAfter int64
	var reserved, reservedDelta, reservedAfter int
	var anchor *time.Time
	var journalCreated time.Time
	var reason string
	mustScan(t, ctx, conn, "SELECT p.version,e.units,e.reserved_units,e.regen_anchor_at FROM profiles p JOIN profile_energy e ON e.profile_id=p.id WHERE p.id=$1", []any{&version, &units, &reserved, &anchor}, profile.id)
	mustScan(t, ctx, conn, "SELECT units_delta,reserved_delta,units_after,reserved_after,reason,created_at FROM energy_entries WHERE operation_id=$1 AND profile_id=$2", []any{&unitsDelta, &reservedDelta, &unitsAfter, &reservedAfter, &reason, &journalCreated}, receipt.OperationID, profile.id)
	if version != profile.version+1 || units != want.units || reserved != want.reserved || !sameAnchor(anchor, want.anchor) || unitsDelta != want.unitsDelta || reservedDelta != want.reservedDelta || unitsAfter != want.units || reservedAfter != want.reserved || reason != want.reason || !journalCreated.Equal(operationCreated) {
		t.Fatalf("composable row version/state/journal=%d %d/%d/%v %d/%d/%d/%d/%s", version, units, reserved, anchor, unitsDelta, reservedDelta, unitsAfter, reservedAfter, reason)
	}
	if want.reservation != nil {
		var matchID, state string
		var readyRevision, reservationUnits int
		var createdAt time.Time
		var closedAt *time.Time
		mustScan(t, ctx, conn, "SELECT match_id,ready_revision,units,state,created_at,closed_at FROM energy_reservations WHERE profile_id=$1", []any{&matchID, &readyRevision, &reservationUnits, &state, &createdAt, &closedAt}, profile.id)
		if matchID != want.reservation.matchID || readyRevision != want.reservation.readyRevision || reservationUnits != domain.EntryCost || state != want.reservation.state || (closedAt != nil) != want.reservation.closed {
			t.Fatalf("composable reservation=%s/%v, want %s/closed=%t", state, closedAt, want.reservation.state, want.reservation.closed)
		}
		if want.reservation.createdByOperation && !createdAt.Equal(operationCreated) {
			t.Fatalf("composable reservation created_at=%v, want %v", createdAt, operationCreated)
		}
		if want.reservation.closed && (closedAt == nil || !closedAt.Equal(operationCreated)) {
			t.Fatalf("composable reservation closed_at=%v, want %v", closedAt, operationCreated)
		}
	} else {
		var reservations int
		mustScan(t, ctx, conn, "SELECT count(*) FROM energy_reservations WHERE profile_id=$1", &reservations, profile.id)
		if reservations != 0 {
			t.Fatalf("composable reservation rows=%d, want 0", reservations)
		}
	}
	assertCompositeOutboxRow(t, ctx, conn, receipt, 0, operationCreated)
	var entries, operations, outboxes int
	mustScan(t, ctx, conn, "SELECT count(*) FROM energy_entries WHERE operation_id=$1", &entries, receipt.OperationID)
	mustScan(t, ctx, conn, "SELECT count(*) FROM operations WHERE id=$1", &operations, receipt.OperationID)
	mustScan(t, ctx, conn, "SELECT count(*) FROM outbox_events WHERE operation_id=$1", &outboxes, receipt.OperationID)
	if entries != 1 || operations != 1 || outboxes != 1 {
		t.Fatalf("composable cardinality entries/operations/outboxes=%d/%d/%d", entries, operations, outboxes)
	}
}

func assertStoredCompositeReceipt(t *testing.T, ctx context.Context, conn *pgx.Conn, receipt operation.EffectReceipt, kind string) time.Time {
	t.Helper()
	var gotKind string
	var storedJSON []byte
	var createdAt time.Time
	mustScan(t, ctx, conn, "SELECT kind,result,created_at FROM operations WHERE id=$1", []any{&gotKind, &storedJSON, &createdAt}, receipt.OperationID)
	var stored operation.EffectReceipt
	if err := json.Unmarshal(storedJSON, &stored); err != nil || gotKind != kind || !effectReceiptsEqual(stored, receipt) {
		t.Fatalf("stored composite receipt/kind differs: kind=%s err=%v", gotKind, err)
	}
	return createdAt
}

func assertCompositeOutboxRow(t *testing.T, ctx context.Context, conn *pgx.Conn, receipt operation.EffectReceipt, profileIndex int, operationCreated time.Time) {
	t.Helper()
	got := receipt.Profiles[profileIndex]
	if len(got.Outboxes) != 1 {
		t.Fatalf("receipt outboxes[%d]=%d, want 1", profileIndex, len(got.Outboxes))
	}
	want := got.Outboxes[0]
	var operationID, profileID, eventType string
	var profileVersion int64
	var payload []byte
	var createdAt time.Time
	var deliveredAt *time.Time
	var attempts int
	mustScan(t, ctx, conn, "SELECT operation_id,profile_id,profile_version,type,payload,created_at,delivered_at,attempts FROM outbox_events WHERE id=$1", []any{&operationID, &profileID, &profileVersion, &eventType, &payload, &createdAt, &deliveredAt, &attempts}, want.ID)
	if operationID != receipt.OperationID || profileID != got.ProfileID || profileVersion != got.Version || eventType != want.Type || !jsonEqual(payload, want.Payload) || !createdAt.Equal(operationCreated) || deliveredAt != nil || attempts != 0 {
		t.Fatalf("stored composite outbox differs from receipt for %s", got.ProfileID)
	}
}

func sameAnchor(got, want *time.Time) bool {
	return (got == nil && want == nil) || (got != nil && want != nil && got.Equal(*want))
}

func profilesWithVersion(profiles []compositeProfile, version int64) []compositeProfile {
	result := append([]compositeProfile(nil), profiles...)
	for index := range result {
		result[index].version = version
	}
	return result
}

func assertNoOperationKey(t *testing.T, ctx context.Context, conn *pgx.Conn, key string) {
	t.Helper()
	var operations, entries, outbox int
	mustScan(t, ctx, conn, "SELECT count(*) FROM operations WHERE operation_key=$1", &operations, key)
	mustScan(t, ctx, conn, "SELECT count(*) FROM energy_entries WHERE operation_id IN (SELECT id FROM operations WHERE operation_key=$1)", &entries, key)
	mustScan(t, ctx, conn, "SELECT count(*) FROM outbox_events WHERE operation_id IN (SELECT id FROM operations WHERE operation_key=$1)", &outbox, key)
	if operations != 0 || entries != 0 || outbox != 0 {
		t.Fatalf("terminal refusal left rows=%d/%d/%d", operations, entries, outbox)
	}
}

func assertCompositeStartRows(t *testing.T, ctx context.Context, conn *pgx.Conn, profiles []compositeProfile, matchID string, receipt operation.EffectReceipt, anchor time.Time) {
	t.Helper()
	var state, mapCode string
	var started *time.Time
	mustScan(t, ctx, conn, "SELECT state,map_code,started_at FROM matches WHERE id=$1", []any{&state, &mapCode, &started}, matchID)
	if state != "running" || mapCode != "field" || started == nil {
		t.Fatalf("match start=%s/%s/%v", state, mapCode, started)
	}
	assertCompositeEnergyRows(t, ctx, conn, profiles, matchID, receipt, 37, 0, &anchor, -3, -3, "energy.committed", "committed", true)
	for _, profile := range profiles {
		var participantState string
		var entry int
		mustScan(t, ctx, conn, "SELECT state,entry_energy FROM match_participants WHERE match_id=$1 AND profile_id=$2", []any{&participantState, &entry}, matchID, profile.id)
		if participantState != "playing" || entry != 3 {
			t.Fatalf("start participant %s=%s/%d", profile.id, participantState, entry)
		}
	}
}

func assertCompositeCancelRows(t *testing.T, ctx context.Context, conn *pgx.Conn, profiles []compositeProfile, matchID string, receipt operation.EffectReceipt) {
	t.Helper()
	var state string
	var ended *time.Time
	mustScan(t, ctx, conn, "SELECT state,ended_at FROM matches WHERE id=$1", []any{&state, &ended}, matchID)
	if state != "canceled" || ended == nil {
		t.Fatalf("match cancel=%s/%v", state, ended)
	}
	assertCompositeEnergyRows(t, ctx, conn, profiles, matchID, receipt, 41, 0, nil, 3, 0, "energy.refunded", "committed", true)
	for _, profile := range profiles {
		var participantState, outcome string
		var entry int
		mustScan(t, ctx, conn, "SELECT state,outcome,entry_energy FROM match_participants WHERE match_id=$1 AND profile_id=$2", []any{&participantState, &outcome, &entry}, matchID, profile.id)
		if participantState != "done" || outcome != "canceled" || entry != 3 {
			t.Fatalf("cancel participant %s=%s/%s/%d", profile.id, participantState, outcome, entry)
		}
	}
}

func assertCompositeReplayCurrentRows(t *testing.T, ctx context.Context, conn *pgx.Conn, profiles []compositeProfile, matchID string, receipt operation.EffectReceipt, currentUnits []int64) {
	t.Helper()
	if len(currentUnits) != len(profiles) {
		t.Fatalf("current unit expectations=%d, want %d", len(currentUnits), len(profiles))
	}
	var matchState string
	var endedAt *time.Time
	mustScan(t, ctx, conn, "SELECT state,ended_at FROM matches WHERE id=$1", []any{&matchState, &endedAt}, matchID)
	if matchState != "canceled" || endedAt == nil {
		t.Fatalf("replay changed match=%s/%v", matchState, endedAt)
	}
	for index, profile := range profiles {
		var version, units int64
		var reserved int
		var anchor *time.Time
		var participantState, outcome string
		mustScan(t, ctx, conn, "SELECT p.version,e.units,e.reserved_units,e.regen_anchor_at FROM profiles p JOIN profile_energy e ON e.profile_id=p.id WHERE p.id=$1", []any{&version, &units, &reserved, &anchor}, profile.id)
		mustScan(t, ctx, conn, "SELECT state,outcome FROM match_participants WHERE match_id=$1 AND profile_id=$2", []any{&participantState, &outcome}, matchID, profile.id)
		if version != profile.version+1 || units != currentUnits[index] || reserved != 0 || anchor != nil || participantState != "done" || outcome != "canceled" {
			t.Fatalf("replay current profile %s=%d %d/%d/%v %s/%s", profile.id, version, units, reserved, anchor, participantState, outcome)
		}
	}
	var operations, entries, outboxes int
	mustScan(t, ctx, conn, "SELECT count(*) FROM operations WHERE id=$1", &operations, receipt.OperationID)
	mustScan(t, ctx, conn, "SELECT count(*) FROM energy_entries WHERE operation_id=$1", &entries, receipt.OperationID)
	mustScan(t, ctx, conn, "SELECT count(*) FROM outbox_events WHERE operation_id=$1", &outboxes, receipt.OperationID)
	if operations != 1 || entries != len(profiles) || outboxes != len(profiles) {
		t.Fatalf("replay cardinality operations/entries/outboxes=%d/%d/%d", operations, entries, outboxes)
	}
}

func assertCompositeEnergyRows(t *testing.T, ctx context.Context, conn *pgx.Conn, profiles []compositeProfile, matchID string, receipt operation.EffectReceipt, units int64, reserved int, anchor *time.Time, delta int64, reservedDelta int, reason, reservationState string, closed bool) {
	t.Helper()
	operationCreated := assertStoredCompositeReceipt(t, ctx, conn, receipt, "d06.composite")
	for _, profile := range profiles {
		var version, gotUnits, entryDelta, entryAfter int64
		var gotReserved, entryReservedDelta, entryReservedAfter int
		var gotAnchor *time.Time
		var entryReason, reservation string
		var entryCreated time.Time
		var closedAt *time.Time
		mustScan(t, ctx, conn, "SELECT p.version,e.units,e.reserved_units,e.regen_anchor_at FROM profiles p JOIN profile_energy e ON e.profile_id=p.id WHERE p.id=$1", []any{&version, &gotUnits, &gotReserved, &gotAnchor}, profile.id)
		mustScan(t, ctx, conn, "SELECT units_delta,reserved_delta,units_after,reserved_after,reason,created_at FROM energy_entries WHERE operation_id=$1 AND profile_id=$2", []any{&entryDelta, &entryReservedDelta, &entryAfter, &entryReservedAfter, &entryReason, &entryCreated}, receipt.OperationID, profile.id)
		mustScan(t, ctx, conn, "SELECT state,closed_at FROM energy_reservations WHERE match_id=$1 AND profile_id=$2", []any{&reservation, &closedAt}, matchID, profile.id)
		if version != profile.version+1 || gotUnits != units || gotReserved != reserved || entryDelta != delta || entryReservedDelta != reservedDelta || entryAfter != units || entryReservedAfter != reserved || entryReason != reason || !entryCreated.Equal(operationCreated) || reservation != reservationState || (closedAt != nil) != closed {
			t.Fatalf("durable energy %s version/state/journal/reservation differs", profile.id)
		}
		if anchor == nil {
			if gotAnchor != nil {
				t.Fatalf("energy %s anchor=%v, want nil", profile.id, gotAnchor)
			}
		} else if gotAnchor == nil || !gotAnchor.Equal(*anchor) {
			t.Fatalf("energy %s anchor=%v want=%v", profile.id, gotAnchor, *anchor)
		}
	}
	for index := range profiles {
		assertCompositeOutboxRow(t, ctx, conn, receipt, index, operationCreated)
	}
	var entries, operations, outboxes int
	mustScan(t, ctx, conn, "SELECT count(*) FROM energy_entries WHERE operation_id=$1", &entries, receipt.OperationID)
	mustScan(t, ctx, conn, "SELECT count(*) FROM operations WHERE id=$1", &operations, receipt.OperationID)
	mustScan(t, ctx, conn, "SELECT count(*) FROM outbox_events WHERE operation_id=$1", &outboxes, receipt.OperationID)
	if entries != len(profiles) || operations != 1 || outboxes != len(profiles) {
		t.Fatalf("composite cardinality entries/operations/outbox=%d/%d/%d", entries, operations, outboxes)
	}
}

func assertCompositeInitialRows(t *testing.T, ctx context.Context, conn *pgx.Conn, profiles []compositeProfile, matchID string) {
	t.Helper()
	var matchState string
	var mapCode, finishReason, terminalOperationID *string
	var startedAt, endedAt *time.Time
	mustScan(t, ctx, conn, "SELECT state,map_code,started_at,ended_at,finish_reason,terminal_operation_id FROM matches WHERE id=$1", []any{&matchState, &mapCode, &startedAt, &endedAt, &finishReason, &terminalOperationID}, matchID)
	if matchState != "preparing" || mapCode != nil || startedAt != nil || endedAt != nil || finishReason != nil || terminalOperationID != nil {
		t.Fatalf("rolled-back match=%s/%v/%v/%v/%v/%v", matchState, mapCode, startedAt, endedAt, finishReason, terminalOperationID)
	}
	for _, profile := range profiles {
		var version, units int64
		var reserved, entry int
		var anchor, closed *time.Time
		var participant, reservation string
		var outcome *string
		mustScan(t, ctx, conn, "SELECT p.version,e.units,e.reserved_units,e.regen_anchor_at FROM profiles p JOIN profile_energy e ON e.profile_id=p.id WHERE p.id=$1", []any{&version, &units, &reserved, &anchor}, profile.id)
		mustScan(t, ctx, conn, "SELECT state,entry_energy,outcome FROM match_participants WHERE match_id=$1 AND profile_id=$2", []any{&participant, &entry, &outcome}, matchID, profile.id)
		mustScan(t, ctx, conn, "SELECT state,closed_at FROM energy_reservations WHERE match_id=$1 AND profile_id=$2", []any{&reservation, &closed}, matchID, profile.id)
		if version != profile.version || units != 40 || reserved != 3 || anchor != nil || participant != "ready" || entry != 0 || outcome != nil || reservation != "reserved" || closed != nil {
			t.Fatalf("rollback profile %s changed", profile.id)
		}
	}
	var operations, entries, outbox int
	mustScan(t, ctx, conn, "SELECT count(*) FROM operations WHERE operation_key LIKE 'd06:composite:%'", &operations)
	mustScan(t, ctx, conn, "SELECT count(*) FROM energy_entries", &entries)
	mustScan(t, ctx, conn, "SELECT count(*) FROM outbox_events", &outbox)
	if operations != 0 || entries != 0 || outbox != 0 {
		t.Fatalf("rollback durable residue=%d/%d/%d", operations, entries, outbox)
	}
}

func compositeRootSnapshot(t *testing.T, ctx context.Context, conn *pgx.Conn, matchID string) []byte {
	t.Helper()
	var snapshot []byte
	mustScan(t, ctx, conn, `SELECT jsonb_build_object(
		'match', (SELECT to_jsonb(m) FROM matches m WHERE m.id=$1),
		'participants', (SELECT jsonb_agg(to_jsonb(mp) ORDER BY mp.profile_id) FROM match_participants mp WHERE mp.match_id=$1),
		'profiles', (SELECT jsonb_agg(to_jsonb(p) ORDER BY p.id) FROM profiles p JOIN match_participants mp ON mp.profile_id=p.id WHERE mp.match_id=$1),
		'energy', (SELECT jsonb_agg(to_jsonb(e) ORDER BY e.profile_id) FROM profile_energy e JOIN match_participants mp ON mp.profile_id=e.profile_id WHERE mp.match_id=$1),
		'reservations', (SELECT jsonb_agg(to_jsonb(r) ORDER BY r.profile_id) FROM energy_reservations r WHERE r.match_id=$1)
	)`, &snapshot, matchID)
	return snapshot
}
