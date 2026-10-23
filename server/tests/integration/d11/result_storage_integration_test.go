//go:build integration

package d11_test

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	domainprogression "github.com/Stasyamba/BombersOpensource/server/internal/progression"
	storageenergy "github.com/Stasyamba/BombersOpensource/server/internal/storage/energy"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	storagepool "github.com/Stasyamba/BombersOpensource/server/internal/storage/pool"
	storageprogression "github.com/Stasyamba/BombersOpensource/server/internal/storage/progression"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/result"
	"github.com/jackc/pgx/v5"
)

const d11DatabaseURLEnv = "TEST_DATABASE_URL"

type fixture struct {
	Version                 string `json:"version"`
	TemporaryDatabasePrefix string `json:"temporary_database_prefix"`
	Timeout                 string `json:"timeout"`
	CleanupTimeout          string `json:"cleanup_timeout"`
	LockObservationTimeout  string `json:"lock_observation_timeout"`
	AcquireTimeout          string `json:"acquire_timeout"`
	SQLTimeout              string `json:"sql_timeout"`
	MaxConnIdleTime         string `json:"max_conn_idle_time"`
	MaxConnLifetime         string `json:"max_conn_lifetime"`
	MaxConnLifetimeJitter   string `json:"max_conn_lifetime_jitter"`
	RuntimeGeneration       int64  `json:"runtime_generation"`
	InitialProfileVersion   int64  `json:"initial_profile_version"`
	FinishAwardedXP         int64  `json:"finish_awarded_xp"`
	FinishInitialXP         int64  `json:"finish_initial_xp"`
	FinishExpectedXP        int64  `json:"finish_expected_xp"`
	FinishExpectedLevel     int    `json:"finish_expected_level"`
	FinishLevelAwardGold    int64  `json:"finish_level_award_gold"`
	EntryEnergy             int64  `json:"entry_energy"`
}

type temporaryDatabase struct {
	admin *pgx.Conn
	conn  *pgx.Conn
	name  string
	url   string
}

type seedData struct {
	matchID     string
	profiles    []string
	generation  int64
	baselineOps int64
}

func TestIntegrationD11Harness_CalibratesD03MatchLockAndEnvelope(t *testing.T) {
	f, ctx, db, seed := setup(t, "running")
	pool := openPool(t, ctx, db.url, f, 2)
	matchID := seed.matchID
	input := operation.EffectInput{
		OperationKey:       "d11:harness:match-lock-envelope",
		RequestHash:        hash(0x11),
		Kind:               "d11.harness",
		ExpectedGeneration: seed.generation,
		ExistingMatchID:    &matchID,
		ExistingProfiles: []operation.ProfileExpectation{
			{ProfileID: seed.profiles[1], ExpectedVersion: f.InitialProfileVersion},
			{ProfileID: seed.profiles[0], ExpectedVersion: f.InitialProfileVersion},
		},
	}
	receipt, err := operation.New(pool).ExecuteEffect(ctx, input, d11HarnessEffect{matchID: matchID, profiles: seed.profiles, version: f.InitialProfileVersion})
	if err != nil {
		t.Fatalf("D03 calibration effect: %v", err)
	}
	if receipt.Format != operation.EffectReceiptFormat || receipt.Replay || len(receipt.Profiles) != 2 || receipt.Profiles[0].ProfileID >= receipt.Profiles[1].ProfileID {
		t.Fatalf("D03 calibration envelope=%+v, want sorted two-profile operation-effect-v1", receipt)
	}
	var stored json.RawMessage
	mustScan(t, ctx, db.conn, "SELECT result FROM operations WHERE operation_key=$1", []any{&stored}, input.OperationKey)
	assertJSON(t, stored, mustJSON(t, receipt))
	assertCounts(t, ctx, db.conn, seed.baselineOps+1, 0, 0, 0, 0)
}

// D11-K01: opposite terminal operations have different keys, but the shared
// match lock still permits exactly one. Each subtest holds the committing D03
// transaction and observes the second pgx backend as the actual waiter.
func TestIntegrationD11K01_FinishCancelRaceUsesOneTerminalMatchLock(t *testing.T) {
	for _, tc := range []struct {
		name  string
		first string
	}{
		{name: "finish then cancel", first: "finish"},
		{name: "cancel then finish", first: "cancel"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, ctx, db, seed := setup(t, "running")
			entered := make(chan int32, 1)
			release := make(chan struct{})
			firstOps := operation.NewForIntegrationTests(openPool(t, ctx, db.url, f, 2), operation.IntegrationFaults{BeforeCommit: func(ctx context.Context, tx pgx.Tx, _ int) error {
				var pid int32
				if err := tx.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&pid); err != nil {
					return err
				}
				entered <- pid
				<-release
				return nil
			}})
			waiterPID := make(chan int32, 1)
			secondOps := operation.NewForIntegrationTests(openPool(t, ctx, db.url, f, 2), operation.IntegrationFaults{AfterFence: func(ctx context.Context, tx pgx.Tx, _ int64, _ int) error {
				var pid int32
				if err := tx.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&pid); err != nil {
					return err
				}
				waiterPID <- pid
				return nil
			}})
			firstStore := newStore(firstOps)
			secondStore := newStore(secondOps)
			firstInput, secondInput := finishInput(f, seed, "d11:k01:"+tc.first+":first"), cancelInput(seed, "d11:k01:"+tc.first+":second")
			if tc.first == "cancel" {
				firstInput, secondInput = finishInput(f, seed, "d11:k01:cancel:second"), cancelInput(seed, "d11:k01:cancel:first")
			}
			type reply struct {
				receipt result.Receipt
				err     error
			}
			firstDone := make(chan reply, 1)
			go func() {
				if tc.first == "finish" {
					r, err := firstStore.Finish(ctx, firstInput)
					firstDone <- reply{r, err}
					return
				}
				r, err := firstStore.Cancel(ctx, secondInput)
				firstDone <- reply{r, err}
			}()

			select {
			case got := <-firstDone:
				t.Fatalf("first terminal operation returned before D03 staging: %v", got.err)
			case holderPID := <-entered:
				secondDone := make(chan reply, 1)
				go func() {
					if tc.first == "finish" {
						r, err := secondStore.Cancel(ctx, secondInput)
						secondDone <- reply{r, err}
						return
					}
					r, err := secondStore.Finish(ctx, firstInput)
					secondDone <- reply{r, err}
				}()
				var waiter int32
				select {
				case waiter = <-waiterPID:
				case <-time.After(duration(t, f.LockObservationTimeout)):
					t.Fatal("second D03 operation did not reach the pre-match-lock fence")
				}
				if waiter == holderPID {
					t.Fatalf("match lock holder PID %d was reused as waiter", holderPID)
				}
				waitForBlocked(t, ctx, db.conn, waiter, holderPID, duration(t, f.LockObservationTimeout))
				select {
				case got := <-secondDone:
					t.Fatalf("second terminal operation bypassed shared match lock: %v", got.err)
				case <-time.After(25 * time.Millisecond):
				}
				close(release)
				if got := receive(t, firstDone, duration(t, f.SQLTimeout)); got.err != nil {
					t.Fatalf("first terminal operation: %v", got.err)
				}
				if got := receive(t, secondDone, duration(t, f.SQLTimeout)); got.err == nil {
					t.Fatal("finish/cancel race committed two terminal operations")
				}
				assertOneTerminal(t, ctx, db.conn, seed)
			}
		})
	}
}

// D11-K02: cancellation is state-sensitive. Preparing releases live reserves;
// running refunds paid entry energy, including already dead participants, and
// leaves confirmed D10 loot intact. Same-key replay must change nothing.
func TestIntegrationD11K02_CancelReleasesOrRefundsOnceWithoutTouchingLoot(t *testing.T) {
	t.Run("preparing releases only active reservations", func(t *testing.T) {
		f, ctx, db, seed := setup(t, "preparing")
		seedPreparingReservation(t, ctx, db.conn, seed, f)
		receipt, err := newStore(operation.New(openPool(t, ctx, db.url, f, 2))).Cancel(ctx, cancelInput(seed, "d11:k02:preparing"))
		if err != nil {
			t.Fatalf("preparing cancel: %v", err)
		}
		assertMatchState(t, ctx, db.conn, seed.matchID, "canceled")
		assertEnergy(t, ctx, db.conn, seed.profiles[0], 40, 0)
		assertEnergy(t, ctx, db.conn, seed.profiles[1], 40, 0)
		assertReservationCounts(t, ctx, db.conn, 0, 1, 0)
		assertReasonCounts(t, ctx, db.conn, "energy.released", 1, "energy.refunded", 0)
		assertTerminalOutboxes(t, ctx, db.conn, seed, receipt, "canceled")
	})
	t.Run("running refunds committed entry for dead player and replays once", func(t *testing.T) {
		f, ctx, db, seed := setup(t, "running")
		seedRunningEntriesAndLoot(t, ctx, db.conn, seed, f)
		store := newStore(operation.New(openPool(t, ctx, db.url, f, 2)))
		input := cancelInput(seed, "d11:k02:running")
		first, err := store.Cancel(ctx, input)
		if err != nil {
			t.Fatalf("running cancel: %v", err)
		}
		assertMatchState(t, ctx, db.conn, seed.matchID, "canceled")
		for _, profileID := range seed.profiles {
			assertEnergy(t, ctx, db.conn, profileID, 40, 0)
		}
		assertReservationCounts(t, ctx, db.conn, 0, 0, 2)
		assertReasonCounts(t, ctx, db.conn, "energy.refunded", 2)
		var loot, positiveXP int64
		mustScan(t, ctx, db.conn, "SELECT count(*) FROM loot_claims WHERE match_id=$1", []any{&loot}, seed.matchID)
		mustScan(t, ctx, db.conn, "SELECT count(*) FROM match_participants WHERE match_id=$1 AND awarded_xp<>0", []any{&positiveXP}, seed.matchID)
		if loot != 1 || positiveXP != 0 {
			t.Fatalf("cancel changed confirmed loot/zero XP=%d/%d", loot, positiveXP)
		}
		assertTerminalOutboxes(t, ctx, db.conn, seed, first, "canceled")
		replay, err := store.Cancel(ctx, input)
		if err != nil || !replay.Operation.Replay || replay.Operation.OperationID != first.Operation.OperationID {
			t.Fatalf("cancel replay=%+v/%v, want original receipt", replay, err)
		}
		assertReasonCounts(t, ctx, db.conn, "energy.refunded", 2)
		assertTerminalOutboxes(t, ctx, db.conn, seed, replay, "canceled")
	})
}

// D11-K03: D08 progression and D03 lost-COMMIT recovery form one terminal
// receipt. The retry must replay the stored envelope and cannot pay again.
func TestIntegrationD11K03_FinishProgressionAndLostCommitRecoveryAreOnceOnly(t *testing.T) {
	f, ctx, db, seed := setup(t, "running")
	seedFinishProgression(t, ctx, db.conn, seed, f)
	input := finishInput(f, seed, "d11:k03:lost-commit")
	lost := operation.NewForIntegrationTests(openPool(t, ctx, db.url, f, 2), operation.IntegrationFaults{AfterCommit: func(context.Context, int) error { return operation.ErrCommitResponseLost }})
	if _, err := newStore(lost).Finish(ctx, input); !errors.Is(err, operation.ErrOutcomeUnknown) {
		t.Fatalf("lost COMMIT finish error=%v, want operation.ErrOutcomeUnknown", err)
	}
	replay, err := newStore(operation.New(openPool(t, ctx, db.url, f, 2))).Finish(ctx, input)
	if err != nil || !replay.Operation.Replay {
		t.Fatalf("lost COMMIT replay=%+v/%v, want durable replay", replay, err)
	}
	assertMatchState(t, ctx, db.conn, seed.matchID, "finished")
	var xp int64
	var level int
	var awards, goldEntries int64
	mustScan(t, ctx, db.conn, "SELECT experience,level FROM profiles WHERE id=$1", []any{&xp, &level}, seed.profiles[0])
	mustScan(t, ctx, db.conn, "SELECT count(*) FROM level_awards WHERE profile_id=$1", []any{&awards}, seed.profiles[0])
	mustScan(t, ctx, db.conn, "SELECT count(*) FROM wallet_entries WHERE profile_id=$1 AND reason='progression.level_award'", []any{&goldEntries}, seed.profiles[0])
	if xp != f.FinishExpectedXP || level != f.FinishExpectedLevel || awards != 1 || goldEntries != 1 {
		t.Fatalf("finish progression xp/level/awards/gold=%d/%d/%d/%d", xp, level, awards, goldEntries)
	}
	assertEnergy(t, ctx, db.conn, seed.profiles[0], 40, 0)
	assertEffectEnvelope(t, ctx, db.conn, input.OperationKey, replay.Operation, seed.profiles)
	assertTerminalOutboxes(t, ctx, db.conn, seed, replay, "finished")
}

func TestIntegrationEconomy_SurvivalLevelAndQuickMilestoneExactlyOnce(t *testing.T) {
	f, ctx, db, seed := setup(t, "running")
	seedFinishProgression(t, ctx, db.conn, seed, f)
	mustExec(t, ctx, db.conn, "UPDATE matches SET room_kind='quick' WHERE id=$1", seed.matchID)
	mustExec(t, ctx, db.conn, "UPDATE profiles SET quick_matches_completed=99 WHERE id=$1", seed.profiles[0])
	for _, id := range seed.profiles {
		mustExec(t, ctx, db.conn, "INSERT INTO wallets(profile_id,currency,balance) VALUES($1,'crystal',0)", id)
	}
	input := finishInput(f, seed, "economy:100")
	input.Participants[0].AliveCombatUS = 40_000_000
	input.Participants[1].AliveCombatUS = 19_999_999
	store := newStore(operation.New(openPool(t, ctx, db.url, f, 2)))
	receipt, err := store.Finish(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Participants[0].GoldSurvival != 2 || receipt.Participants[0].MilestoneCrystals != 1 {
		t.Fatalf("100th receipt=%+v", receipt.Participants)
	}
	if replay, err := store.Finish(ctx, input); err != nil || !replay.Operation.Replay {
		t.Fatalf("replay=%+v/%v", replay, err)
	}
	var levelGold, survivalGold, milestone, count, crystal, gold int64
	mustScan(t, ctx, db.conn, "SELECT count(*) FROM wallet_entries WHERE profile_id=$1 AND reason='progression.level_award'", []any{&levelGold}, seed.profiles[0])
	mustScan(t, ctx, db.conn, "SELECT count(*) FROM wallet_entries WHERE profile_id=$1 AND reason='match.survival'", []any{&survivalGold}, seed.profiles[0])
	mustScan(t, ctx, db.conn, "SELECT count(*) FROM wallet_entries WHERE profile_id=$1 AND reason='quick.100_matches'", []any{&milestone}, seed.profiles[0])
	mustScan(t, ctx, db.conn, "SELECT quick_matches_completed FROM profiles WHERE id=$1", []any{&count}, seed.profiles[0])
	mustScan(t, ctx, db.conn, "SELECT balance FROM wallets WHERE profile_id=$1 AND currency='crystal'", []any{&crystal}, seed.profiles[0])
	mustScan(t, ctx, db.conn, "SELECT balance FROM wallets WHERE profile_id=$1 AND currency='gold'", []any{&gold}, seed.profiles[0])
	if levelGold != 1 || survivalGold != 1 || milestone != 1 || count != 100 || crystal != 1 || gold != 27 {
		t.Fatalf("level/survival/milestone/count/crystal/gold=%d/%d/%d/%d/%d/%d", levelGold, survivalGold, milestone, count, crystal, gold)
	}
	if err := db.conn.QueryRow(ctx, "SELECT gold_survival,milestone_crystals FROM match_participants WHERE match_id=$1 AND profile_id=$2", seed.matchID, seed.profiles[0]).Scan(&survivalGold, &milestone); err != nil {
		t.Fatal(err)
	}
	if survivalGold != 2 || milestone != 1 {
		t.Fatalf("durable result survival/milestone=%d/%d", survivalGold, milestone)
	}
	secondMatch := uuid(77)
	mustExec(t, ctx, db.conn, "INSERT INTO matches(id,room_id,owner_generation,content_release_id,map_code,random_seed,state,started_at,room_kind) VALUES($1,$2,$3,'content-03','arena',$4,'running',now(),'quick')", secondMatch, uuid(78), seed.generation, hash(0xa1))
	for slot, id := range seed.profiles {
		mustExec(t, ctx, db.conn, "INSERT INTO match_participants(match_id,profile_id,slot,state,ready_revision,character_code,loadout_snapshot,entry_energy,awarded_xp) VALUES($1,$2,$3,'playing',1,'joe','{}',3,0)", secondMatch, id, slot)
	}
	secondSeed := seed
	secondSeed.matchID = secondMatch
	second := finishInput(f, secondSeed, "economy:101")
	for index := range second.Participants {
		mustScan(t, ctx, db.conn, "SELECT version FROM profiles WHERE id=$1", []any{&second.Participants[index].ExpectedProfileVersion}, second.Participants[index].ProfileID)
	}
	second.Participants[0].AliveCombatUS = 20_000_000
	secondReceipt, err := store.Finish(ctx, second)
	if err != nil {
		t.Fatal(err)
	}
	if secondReceipt.Participants[0].MilestoneCrystals != 0 {
		t.Fatalf("101st milestone=%+v", secondReceipt.Participants[0])
	}
	mustScan(t, ctx, db.conn, "SELECT quick_matches_completed FROM profiles WHERE id=$1", []any{&count}, seed.profiles[0])
	mustScan(t, ctx, db.conn, "SELECT balance FROM wallets WHERE profile_id=$1 AND currency='crystal'", []any{&crystal}, seed.profiles[0])
	if count != 101 || crystal != 1 {
		t.Fatalf("101st count/crystal=%d/%d", count, crystal)
	}
}

func TestIntegrationEconomy_QuickEligibilityAndSurvivalExclusions(t *testing.T) {
	for _, tc := range []struct {
		name, roomKind                   string
		kind                             domainprogression.OutcomeKind
		canceled                         bool
		wantGold, wantCount, wantCrystal int64
	}{
		{"friend ordinary", "friend", domainprogression.Ordinary, false, 2, 99, 0},
		{"quick technical", "quick", domainprogression.TechnicalDefeat, false, 0, 99, 0},
		{"quick voluntary", "quick", domainprogression.VoluntaryLeave, false, 0, 99, 0},
		{"quick simultaneous", "quick", domainprogression.SimultaneousFinalDefeat, false, 2, 100, 1},
		{"quick canceled", "quick", domainprogression.UnrecoverableGameFailure, true, 0, 99, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, ctx, db, seed := setup(t, "running")
			mustExec(t, ctx, db.conn, "UPDATE matches SET room_kind=$1 WHERE id=$2", tc.roomKind, seed.matchID)
			mustExec(t, ctx, db.conn, "UPDATE profiles SET quick_matches_completed=99 WHERE id=$1", seed.profiles[0])
			for _, id := range seed.profiles {
				mustExec(t, ctx, db.conn, "INSERT INTO wallets(profile_id,currency,balance) VALUES($1,'crystal',0)", id)
			}
			store := newStore(operation.New(openPool(t, ctx, db.url, f, 2)))
			if tc.canceled {
				if _, err := store.Cancel(ctx, cancelInput(seed, "economy:cancel")); err != nil {
					t.Fatal(err)
				}
			} else {
				input := finishInput(f, seed, "economy:"+tc.name)
				input.Participants[0].Outcome.Kind = tc.kind
				input.Participants[0].AliveCombatUS = 40_000_000
				if _, err := store.Finish(ctx, input); err != nil {
					t.Fatal(err)
				}
			}
			var gold, count, crystal int64
			mustScan(t, ctx, db.conn, "SELECT gold_survival FROM match_participants WHERE match_id=$1 AND profile_id=$2", []any{&gold}, seed.matchID, seed.profiles[0])
			mustScan(t, ctx, db.conn, "SELECT quick_matches_completed FROM profiles WHERE id=$1", []any{&count}, seed.profiles[0])
			mustScan(t, ctx, db.conn, "SELECT balance FROM wallets WHERE profile_id=$1 AND currency='crystal'", []any{&crystal}, seed.profiles[0])
			if gold != tc.wantGold || count != tc.wantCount || crystal != tc.wantCrystal {
				t.Fatalf("gold/count/crystal=%d/%d/%d", gold, count, crystal)
			}
		})
	}
}

func TestIntegrationEconomy_OfflineResetIsOneShotAndPreservesReceipts(t *testing.T) {
	f, ctx, db, seed := setup(t, "running")
	seedFinishProgression(t, ctx, db.conn, seed, f)
	store := newStore(operation.New(openPool(t, ctx, db.url, f, 2)))
	input := finishInput(f, seed, "economy:before-reset")
	input.Participants[0].AliveCombatUS = 40_000_000
	first, err := store.Finish(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, ctx, db.conn, "INSERT INTO catalog_entities(code,kind) VALUES('r2-d3','character')")
	mustExec(t, ctx, db.conn, "INSERT INTO sessions(id,profile_id,token_hash,owner_generation,created_at) VALUES($1,$2,$3,$4,now())", uuid(84), seed.profiles[0], hash(0xc1), seed.generation)
	script, err := os.ReadFile(filepath.Join(serverRoot(t), "db", "reset_economy_mvp.sql"))
	if err != nil {
		t.Fatal(err)
	}
	ownerConn, err := pgx.Connect(ctx, db.url)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ownerConn.Exec(ctx, "SELECT pg_advisory_lock(614784903)"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.conn.Exec(ctx, string(script)); err == nil {
		t.Fatal("reset passed with live owner lock")
	}
	if _, err := db.conn.Exec(ctx, "ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	if _, err := ownerConn.Exec(ctx, "SELECT pg_advisory_unlock(614784903)"); err != nil {
		t.Fatal(err)
	}
	if err := ownerConn.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = db.conn.Exec(ctx, string(script)); err != nil {
		t.Fatalf("offline reset: %v", err)
	}
	var xp, gold, energy, archived, active, owned int64
	mustScan(t, ctx, db.conn, "SELECT experience FROM profiles WHERE id=$1", []any{&xp}, seed.profiles[0])
	mustScan(t, ctx, db.conn, "SELECT balance FROM wallets WHERE profile_id=$1 AND currency='gold'", []any{&gold}, seed.profiles[0])
	mustScan(t, ctx, db.conn, "SELECT units FROM profile_energy WHERE profile_id=$1", []any{&energy}, seed.profiles[0])
	mustScan(t, ctx, db.conn, "SELECT count(*) FROM level_awards_before_economy_reset WHERE profile_id=$1", []any{&archived}, seed.profiles[0])
	mustScan(t, ctx, db.conn, "SELECT count(*) FROM level_awards WHERE profile_id=$1", []any{&active}, seed.profiles[0])
	mustScan(t, ctx, db.conn, "SELECT count(*) FROM profile_characters WHERE profile_id=$1", []any{&owned}, seed.profiles[0])
	if xp != 0 || gold != 0 || energy != 40 || archived != 1 || active != 0 || owned != 2 {
		t.Fatalf("reset xp/gold/energy/archive/active/owned=%d/%d/%d/%d/%d/%d", xp, gold, energy, archived, active, owned)
	}
	var endedAt time.Time
	var endReason, runtimeState string
	var generation int64
	mustScan(t, ctx, db.conn, "SELECT ended_at,end_reason FROM sessions WHERE id=$1", []any{&endedAt, &endReason}, uuid(84))
	mustScan(t, ctx, db.conn, "SELECT generation,state FROM runtime_control WHERE id=1", []any{&generation, &runtimeState})
	if endedAt.IsZero() || endReason != "server_restart" || generation != seed.generation+1 || runtimeState != "draining" {
		t.Fatalf("session/fence=%v/%s/%d/%s", endedAt, endReason, generation, runtimeState)
	}
	mustExec(t, ctx, db.conn, "INSERT INTO sessions(id,profile_id,token_hash,owner_generation,created_at) VALUES($1,$2,$3,$4,now())", uuid(85), seed.profiles[0], hash(0xc2), generation+1)
	if _, err = db.conn.Exec(ctx, string(script)); err == nil {
		t.Fatal("second reset unexpectedly succeeded")
	}
	if _, err = db.conn.Exec(ctx, "ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Finish(ctx, input); !errors.Is(err, operation.ErrStaleGeneration) {
		t.Fatalf("old generation retry=%v", err)
	}
	input.ExpectedGeneration = generation
	replay, err := store.Finish(ctx, input)
	if err != nil || !replay.Operation.Replay || replay.Operation.OperationID != first.Operation.OperationID {
		t.Fatalf("historical replay=%+v/%v", replay, err)
	}
	mustScan(t, ctx, db.conn, "SELECT balance FROM wallets WHERE profile_id=$1 AND currency='gold'", []any{&gold}, seed.profiles[0])
	if gold != 0 {
		t.Fatalf("historical replay credited gold=%d", gold)
	}
}

func TestIntegrationEconomy_LateOldResultPreservesNewParticipation(t *testing.T) {
	f, ctx, db, seed := setup(t, "running")
	newMatch := uuid(81)
	mustExec(t, ctx, db.conn, "INSERT INTO matches(id,room_id,owner_generation,content_release_id,map_code,random_seed,state,started_at,room_kind) VALUES($1,$2,$3,'content-03','arena',$4,'running',now(),'quick')", newMatch, uuid(82), seed.generation, hash(0xb1))
	for slot, id := range seed.profiles {
		mustExec(t, ctx, db.conn, "UPDATE profiles SET version=version+1 WHERE id=$1", id)
		mustExec(t, ctx, db.conn, "INSERT INTO match_participants(match_id,profile_id,slot,state,ready_revision,character_code,loadout_snapshot,entry_energy,awarded_xp) VALUES($1,$2,$3,'playing',1,'joe','{}',3,0)", newMatch, id, slot)
	}
	input := finishInput(f, seed, "economy:late-old-result")
	input.Participants[0].AliveCombatUS = 40_000_000
	for index := range input.Participants {
		mustScan(t, ctx, db.conn, "SELECT version FROM profiles WHERE id=$1", []any{&input.Participants[index].ExpectedProfileVersion}, input.Participants[index].ProfileID)
	}
	store := newStore(operation.New(openPool(t, ctx, db.url, f, 2)))
	if _, err := store.Finish(ctx, input); err != nil {
		t.Fatalf("late old finish: %v", err)
	}
	assertMatchState(t, ctx, db.conn, seed.matchID, "finished")
	assertMatchState(t, ctx, db.conn, newMatch, "running")
	var state string
	mustScan(t, ctx, db.conn, "SELECT state FROM match_participants WHERE match_id=$1 AND profile_id=$2", []any{&state}, newMatch, seed.profiles[0])
	if state != "playing" {
		t.Fatalf("new participant state=%s", state)
	}
}

// A D09 pre-start departure remains an audit row. It must not make D11 treat a
// later two-player start as an invalid three-player terminal composition.
func TestIntegrationD11_LeavesAreHistoricalAndDoNotBlockRemainingFinish(t *testing.T) {
	f, ctx, db, seed := setup(t, "running")
	leftID := uuid(99)
	now := time.Now().UTC()
	tx, err := db.conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	mustExecTx(t, ctx, tx, "INSERT INTO profiles (id,nickname_display,nickname_key,selected_character_code,experience,level,version,created_at,updated_at) VALUES ($1,'d11-left','d11-left','joe',0,1,$2,$3,$3)", leftID, f.InitialProfileVersion, now)
	mustExecTx(t, ctx, tx, "INSERT INTO profile_characters (profile_id,character_code,acquired_operation_id,acquired_at) VALUES ($1,'joe',$2,$3)", leftID, uuid(4), now)
	mustExecTx(t, ctx, tx, "INSERT INTO profile_energy (profile_id,units,reserved_units,regen_anchor_at) VALUES ($1,40,0,NULL)", leftID)
	mustExecTx(t, ctx, tx, "INSERT INTO wallets (profile_id,currency,balance) VALUES ($1,'gold',0)", leftID)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	// This is the durable post-D09 Leave shape: released energy and a retained
	// left participant with no slot. The two playing rows are the actual start.
	mustExec(t, ctx, db.conn, "INSERT INTO match_participants (match_id,profile_id,slot,state,ready_revision,character_code,loadout_snapshot,entry_energy,awarded_xp) VALUES ($1,$2,NULL,'left',1,'joe','{}'::jsonb,0,0)", seed.matchID, leftID)

	if _, err := newStore(operation.New(openPool(t, ctx, db.url, f, 2))).Finish(ctx, finishInput(f, seed, "d11:left-history:finish")); err != nil {
		t.Fatalf("finish remaining two after D09 leave: %v", err)
	}
	assertMatchState(t, ctx, db.conn, seed.matchID, "finished")
	var state string
	mustScan(t, ctx, db.conn, "SELECT state FROM match_participants WHERE match_id=$1 AND profile_id=$2", []any{&state}, seed.matchID, leftID)
	if state != "left" {
		t.Fatalf("historical leaver state=%q, want left audit row", state)
	}
}

type d11HarnessEffect struct {
	matchID  string
	profiles []string
	version  int64
}

func (e d11HarnessEffect) Apply(ctx context.Context, tx pgx.Tx, effect operation.EffectContext) (operation.EffectResult, error) {
	var state string
	if err := tx.QueryRow(ctx, "SELECT state FROM matches WHERE id=$1", e.matchID).Scan(&state); err != nil {
		return operation.EffectResult{}, err
	}
	outcome, err := json.Marshal(map[string]any{"match_id": e.matchID, "state": state, "calibration": true})
	if err != nil {
		return operation.EffectResult{}, err
	}
	writes := make([]operation.VersionWrite, 0, len(e.profiles))
	for _, profileID := range e.profiles {
		writes = append(writes, operation.VersionWrite{ProfileID: profileID, ExpectedVersion: e.version, Version: e.version + 1})
	}
	return operation.EffectResult{Outcome: outcome, VersionWrites: writes}, nil
}

func newStore(ops *operation.Store) *result.Store {
	energy := storageenergy.New(ops)
	return result.New(ops, energy, storageprogression.New(energy))
}

func finishInput(f fixture, seed seedData, key string) result.FinishInput {
	return result.FinishInput{OperationKey: key, RequestHash: hash(byte(len(key))), ExpectedGeneration: seed.generation, MatchID: seed.matchID, FinishedAt: time.Now().UTC(), FinishReason: "last_player", Participants: []result.Participant{
		{ProfileID: seed.profiles[0], ExpectedProfileVersion: f.InitialProfileVersion, ReadyRevision: 1, Outcome: domainprogression.MatchOutcome{Kind: domainprogression.Ordinary, From: 1, To: 1}},
		{ProfileID: seed.profiles[1], ExpectedProfileVersion: f.InitialProfileVersion, ReadyRevision: 1, Outcome: domainprogression.MatchOutcome{Kind: domainprogression.Ordinary, From: 2, To: 2}},
	}}
}

func cancelInput(seed seedData, key string) result.CancelInput {
	return result.CancelInput{OperationKey: key, RequestHash: hash(byte(len(key))), ExpectedGeneration: seed.generation, MatchID: seed.matchID, CanceledAt: time.Now().UTC(), FinishReason: "unrecoverable_game_failure", Participants: []result.Participant{
		{ProfileID: seed.profiles[0], ExpectedProfileVersion: 0, ReadyRevision: 1, Outcome: domainprogression.MatchOutcome{Kind: domainprogression.UnrecoverableGameFailure}},
		{ProfileID: seed.profiles[1], ExpectedProfileVersion: 0, ReadyRevision: 1, Outcome: domainprogression.MatchOutcome{Kind: domainprogression.UnrecoverableGameFailure}},
	}}
}

func setup(t *testing.T, state string) (fixture, context.Context, *temporaryDatabase, seedData) {
	t.Helper()
	f := loadFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), duration(t, f.Timeout))
	t.Cleanup(cancel)
	db := migratedDB(t, ctx, f)
	return f, ctx, db, seed(t, ctx, db.conn, f, state)
}

func loadFixture(t *testing.T) fixture {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	data, err := os.ReadFile(filepath.Clean(filepath.Join(filepath.Dir(file), "../../../../tests/fixtures/D11/result-storage-contract.json")))
	if err != nil {
		t.Fatal(err)
	}
	var f fixture
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	if f.Version != "d11-result-storage-v1" || f.TemporaryDatabasePrefix != "bombers_d11_" || f.EntryEnergy != 3 {
		t.Fatalf("invalid D11 fixture")
	}
	return f
}

func migratedDB(t *testing.T, ctx context.Context, f fixture) *temporaryDatabase {
	t.Helper()
	base := os.Getenv(d11DatabaseURLEnv)
	if base == "" {
		t.Fatalf("%s is required", d11DatabaseURLEnv)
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
	dsn := databaseURL(t, base, name)
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		_, _ = admin.Exec(ctx, "DROP DATABASE "+pgx.Identifier{name}.Sanitize())
		_ = admin.Close(ctx)
		t.Fatalf("connect isolated database: %v", err)
	}
	db := &temporaryDatabase{admin: admin, conn: conn, name: name, url: dsn}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), duration(t, f.CleanupTimeout))
		defer cancel()
		_ = db.conn.Close(cleanup)
		if _, err := db.admin.Exec(cleanup, "DROP DATABASE "+pgx.Identifier{db.name}.Sanitize()); err != nil {
			t.Errorf("drop own temporary database: %v", err)
		}
		_ = db.admin.Close(cleanup)
	})
	goose := os.Getenv("GOOSE_BIN")
	if goose == "" {
		goose = "goose"
	}
	root := serverRoot(t)
	command := exec.CommandContext(ctx, goose, "-dir", filepath.Join(root, "db/migrations"), "postgres", "up")
	command.Dir, command.Env = root, append(os.Environ(), "GOOSE_DBSTRING="+dsn)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("apply migrations: %v: %s", err, redact(string(output), dsn))
	}
	return db
}

func seed(t *testing.T, ctx context.Context, conn *pgx.Conn, f fixture, state string) seedData {
	t.Helper()
	now := time.Now().UTC()
	profiles := []string{uuid(1), uuid(2)}
	matchID, seedOperation := uuid(3), uuid(4)
	mustExec(t, ctx, conn, "INSERT INTO catalog_entities (code,kind) VALUES ('joe','character'),('arena','map')")
	releaseRaw, err := os.ReadFile(filepath.Join(filepath.Dir(serverRoot(t)), "content/releases/content-03.json"))
	if err != nil {
		t.Fatal(err)
	}
	legacyRelease, err := catalog.LoadRelease(releaseRaw)
	if err != nil || legacyRelease.ID() != "content-03" {
		t.Fatalf("load historical result release=%q/%v", legacyRelease.ID(), err)
	}
	manifest, err := json.Marshal(legacyRelease.Manifest())
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(releaseRaw)
	mustExec(t, ctx, conn, "INSERT INTO content_releases (id,manifest,sha256,created_at) VALUES ('content-03',$1::jsonb,$2,$3)", string(manifest), digest[:], now)
	mustExec(t, ctx, conn, "INSERT INTO operations (id,operation_key,kind,request_hash,result,created_at) VALUES ($1,'d11:seed','seed',$2,'{}'::jsonb,$3)", seedOperation, hash(0x92), now)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for i, profileID := range profiles {
		nick := fmt.Sprintf("d11-%d", i)
		mustExecTx(t, ctx, tx, "INSERT INTO profiles (id,nickname_display,nickname_key,selected_character_code,experience,level,version,created_at,updated_at) VALUES ($1,$2,$2,'joe',0,1,$3,$4,$4)", profileID, nick, f.InitialProfileVersion, now)
		mustExecTx(t, ctx, tx, "INSERT INTO profile_characters (profile_id,character_code,acquired_operation_id,acquired_at) VALUES ($1,'joe',$2,$3)", profileID, seedOperation, now)
		mustExecTx(t, ctx, tx, "INSERT INTO wallets (profile_id,currency,balance) VALUES ($1,'gold',0)", profileID)
		mustExecTx(t, ctx, tx, "INSERT INTO profile_energy (profile_id,units,reserved_units,regen_anchor_at) VALUES ($1,40,0,NULL)", profileID)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	mustExec(t, ctx, conn, "INSERT INTO runtime_control (id,generation,instance_id,started_at,state) VALUES (1,$1,$2,$3,'serving')", f.RuntimeGeneration, uuid(5), now)
	if state == "running" {
		mustExec(t, ctx, conn, "INSERT INTO matches (id,room_id,owner_generation,content_release_id,map_code,random_seed,state,started_at) VALUES ($1,$2,$3,'content-03','arena',$4,'running',$5)", matchID, uuid(6), f.RuntimeGeneration, hash(0x93), now)
	} else {
		mustExec(t, ctx, conn, "INSERT INTO matches (id,room_id,owner_generation,content_release_id,random_seed,state) VALUES ($1,$2,$3,'content-03',$4,'preparing')", matchID, uuid(6), f.RuntimeGeneration, hash(0x93))
	}
	for slot, profileID := range profiles {
		participantState := "playing"
		if state == "preparing" {
			participantState = "ready"
		}
		mustExec(t, ctx, conn, "INSERT INTO match_participants (match_id,profile_id,slot,state,ready_revision,character_code,loadout_snapshot,entry_energy,awarded_xp) VALUES ($1,$2,$3,$4,1,'joe','{}'::jsonb,3,0)", matchID, profileID, slot, participantState)
	}
	return seedData{matchID: matchID, profiles: profiles, generation: f.RuntimeGeneration, baselineOps: 1}
}

func seedPreparingReservation(t *testing.T, ctx context.Context, conn *pgx.Conn, seed seedData, f fixture) {
	t.Helper()
	now := time.Now().UTC()
	mustExec(t, ctx, conn, "UPDATE profile_energy SET reserved_units=3 WHERE profile_id=$1", seed.profiles[0])
	mustExec(t, ctx, conn, "INSERT INTO energy_reservations (id,match_id,profile_id,ready_revision,units,state,created_at) VALUES ($1,$2,$3,1,3,'reserved',$4)", uuid(20), seed.matchID, seed.profiles[0], now)
}
func seedRunningEntriesAndLoot(t *testing.T, ctx context.Context, conn *pgx.Conn, seed seedData, f fixture) {
	t.Helper()
	now := time.Now().UTC()
	for i, profileID := range seed.profiles {
		mustExec(t, ctx, conn, "UPDATE profile_energy SET units=37,reserved_units=0,regen_anchor_at=$2 WHERE profile_id=$1", profileID, now)
		mustExec(t, ctx, conn, "INSERT INTO energy_reservations (id,match_id,profile_id,ready_revision,units,state,created_at,closed_at) VALUES ($1,$2,$3,1,3,'committed',$4,$4)", uuid(30+i), seed.matchID, profileID, now)
	}
	mustExec(t, ctx, conn, "UPDATE match_participants SET state='dead' WHERE match_id=$1 AND profile_id=$2", seed.matchID, seed.profiles[1])
	lootOperation := uuid(40)
	mustExec(t, ctx, conn, "INSERT INTO operations (id,operation_key,kind,request_hash,result,created_at) VALUES ($1,'d11:seed:loot','loot.claim',$2,'{}'::jsonb,$3)", lootOperation, hash(0x94), now)
	mustExec(t, ctx, conn, "INSERT INTO loot_claims (match_id,entity_id,profile_id,kind,amount,operation_id,claimed_at_ms) VALUES ($1,1,$2,'resource.gold',7,$3,100)", seed.matchID, seed.profiles[0], lootOperation)
}
func seedFinishProgression(t *testing.T, ctx context.Context, conn *pgx.Conn, seed seedData, f fixture) {
	t.Helper()
	now := time.Now().UTC()
	mustExec(t, ctx, conn, "UPDATE profiles SET experience=$1,level=1 WHERE id=$2", f.FinishInitialXP, seed.profiles[0])
	mustExec(t, ctx, conn, "UPDATE profile_energy SET units=37,reserved_units=0,regen_anchor_at=$2 WHERE profile_id=$1", seed.profiles[0], now)
}

func openPool(t *testing.T, ctx context.Context, dsn string, f fixture, max int32) *storagepool.Pool {
	t.Helper()
	pool, err := storagepool.Open(ctx, storagepool.Config{ConnectionString: dsn, MaxConns: max, MaxConnIdleTime: duration(t, f.MaxConnIdleTime), MaxConnLifetime: duration(t, f.MaxConnLifetime), MaxConnLifetimeJitter: duration(t, f.MaxConnLifetimeJitter), AcquireTimeout: duration(t, f.AcquireTimeout), SQLTimeout: duration(t, f.SQLTimeout)})
	if err != nil {
		t.Fatalf("open D02 pool: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}
func assertOneTerminal(t *testing.T, ctx context.Context, conn *pgx.Conn, seed seedData) {
	t.Helper()
	var state string
	var operations int64
	mustScan(t, ctx, conn, "SELECT state FROM matches WHERE id=$1", []any{&state}, seed.matchID)
	mustScan(t, ctx, conn, "SELECT count(*) FROM operations WHERE operation_key LIKE 'd11:k01:%'", []any{&operations})
	if (state != "finished" && state != "canceled") || operations != 1 {
		t.Fatalf("terminal state/operations=%s/%d, want one finished or canceled", state, operations)
	}
}
func assertMatchState(t *testing.T, ctx context.Context, conn *pgx.Conn, matchID, want string) {
	t.Helper()
	var got string
	mustScan(t, ctx, conn, "SELECT state FROM matches WHERE id=$1", []any{&got}, matchID)
	if got != want {
		t.Fatalf("match state=%q, want %q", got, want)
	}
}
func assertEnergy(t *testing.T, ctx context.Context, conn *pgx.Conn, profileID string, units int64, reserved int) {
	t.Helper()
	var gotUnits int64
	var gotReserved int
	mustScan(t, ctx, conn, "SELECT units,reserved_units FROM profile_energy WHERE profile_id=$1", []any{&gotUnits, &gotReserved}, profileID)
	if gotUnits != units || gotReserved != reserved {
		t.Fatalf("energy %s=%d/%d, want %d/%d", profileID, gotUnits, gotReserved, units, reserved)
	}
}
func assertReservationCounts(t *testing.T, ctx context.Context, conn *pgx.Conn, reserved, released, committed int64) {
	t.Helper()
	var r, l, c int64
	mustScan(t, ctx, conn, "SELECT count(*) FILTER (WHERE state='reserved'),count(*) FILTER (WHERE state='released'),count(*) FILTER (WHERE state='committed') FROM energy_reservations", &r, &l, &c)
	if r != reserved || l != released || c != committed {
		t.Fatalf("reservations reserved/released/committed=%d/%d/%d, want %d/%d/%d", r, l, c, reserved, released, committed)
	}
}
func assertReasonCounts(t *testing.T, ctx context.Context, conn *pgx.Conn, pairs ...any) {
	t.Helper()
	for i := 0; i < len(pairs); i += 2 {
		reason, want := pairs[i].(string), pairs[i+1].(int)
		var got int
		mustScan(t, ctx, conn, "SELECT count(*) FROM energy_entries WHERE reason=$1", []any{&got}, reason)
		if got != want {
			t.Fatalf("energy entries %s=%d, want %d", reason, got, want)
		}
	}
}
func assertEffectEnvelope(t *testing.T, ctx context.Context, conn *pgx.Conn, key string, receipt operation.EffectReceipt, profiles []string) {
	t.Helper()
	var raw json.RawMessage
	mustScan(t, ctx, conn, "SELECT result FROM operations WHERE operation_key=$1", []any{&raw}, key)
	assertJSON(t, raw, mustJSON(t, receipt))
	if receipt.Format != operation.EffectReceiptFormat || len(receipt.Profiles) != len(profiles) {
		t.Fatalf("D03 effect receipt lacks exact envelope/profiles: %+v", receipt)
	}
	got := make([]string, 0, len(receipt.Profiles))
	for _, profile := range receipt.Profiles {
		got = append(got, profile.ProfileID)
		if profile.Version < 3 {
			t.Fatalf("terminal profile version=%d, want >=3", profile.Version)
		}
	}
	sort.Strings(profiles)
	if strings.Join(got, ",") != strings.Join(profiles, ",") {
		t.Fatalf("receipt profiles=%v, want %v", got, profiles)
	}
}
func assertTerminalOutboxes(t *testing.T, ctx context.Context, conn *pgx.Conn, seed seedData, receipt result.Receipt, state string) {
	t.Helper()
	if len(receipt.Operation.Profiles) != len(seed.profiles) {
		t.Fatalf("terminal receipt profiles=%d, want %d", len(receipt.Operation.Profiles), len(seed.profiles))
	}
	wantType := "match." + state
	wantPayload := mustJSON(t, map[string]string{"match_id": seed.matchID, "state": state})
	seen := make(map[string]struct{}, len(seed.profiles))
	for _, profile := range receipt.Operation.Profiles {
		if _, duplicate := seen[profile.ProfileID]; duplicate {
			t.Fatalf("terminal receipt duplicates profile %s", profile.ProfileID)
		}
		seen[profile.ProfileID] = struct{}{}
		if len(profile.Outboxes) != 1 {
			t.Fatalf("terminal receipt outboxes for %s=%d, want 1", profile.ProfileID, len(profile.Outboxes))
		}
		outbox := profile.Outboxes[0]
		if outbox.ID == "" || outbox.Type != wantType {
			t.Fatalf("terminal receipt outbox=%+v, want generated %s", outbox, wantType)
		}
		assertJSON(t, outbox.Payload, wantPayload)

		var storedProfile, storedType, storedOperation string
		var storedVersion int64
		var storedPayload json.RawMessage
		mustScan(t, ctx, conn, "SELECT profile_id,profile_version,type,payload,operation_id FROM outbox_events WHERE id=$1", []any{&storedProfile, &storedVersion, &storedType, &storedPayload, &storedOperation}, outbox.ID)
		if storedProfile != profile.ProfileID || storedVersion != profile.Version || storedType != wantType || storedOperation != receipt.Operation.OperationID {
			t.Fatalf("terminal stored outbox identity=%s/%d/%s/%s, want %s/%d/%s/%s", storedProfile, storedVersion, storedType, storedOperation, profile.ProfileID, profile.Version, wantType, receipt.Operation.OperationID)
		}
		assertJSON(t, storedPayload, wantPayload)
	}
	for _, profileID := range seed.profiles {
		if _, ok := seen[profileID]; !ok {
			t.Fatalf("terminal receipt missing profile %s", profileID)
		}
	}
	var count int64
	mustScan(t, ctx, conn, "SELECT count(*) FROM outbox_events WHERE operation_id=$1", []any{&count}, receipt.Operation.OperationID)
	if count != int64(len(seed.profiles)) {
		t.Fatalf("terminal stored outboxes=%d, want %d", count, len(seed.profiles))
	}
}
func assertCounts(t *testing.T, ctx context.Context, conn *pgx.Conn, operations, energy, awards, wallet, outbox int64) {
	t.Helper()
	var gotOps, gotEnergy, gotAwards, gotWallet, gotOutbox int64
	mustScan(t, ctx, conn, "SELECT count(*) FROM operations", &gotOps)
	mustScan(t, ctx, conn, "SELECT count(*) FROM energy_entries", &gotEnergy)
	mustScan(t, ctx, conn, "SELECT count(*) FROM level_awards", &gotAwards)
	mustScan(t, ctx, conn, "SELECT count(*) FROM wallet_entries", &gotWallet)
	mustScan(t, ctx, conn, "SELECT count(*) FROM outbox_events", &gotOutbox)
	if gotOps != operations || gotEnergy != energy || gotAwards != awards || gotWallet != wallet || gotOutbox != outbox {
		t.Fatalf("baseline counts ops/energy/awards/wallet/outbox=%d/%d/%d/%d/%d", gotOps, gotEnergy, gotAwards, gotWallet, gotOutbox)
	}
}
func waitForBlocked(t *testing.T, ctx context.Context, conn *pgx.Conn, waiter, holder int32, timeout time.Duration) {
	t.Helper()
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		var blockers []int32
		if err := conn.QueryRow(ctx, "SELECT pg_blocking_pids($1)", waiter).Scan(&blockers); err != nil {
			t.Fatal(err)
		}
		for _, pid := range blockers {
			if pid == holder {
				return
			}
		}
		select {
		case <-deadline.C:
			t.Fatalf("backend %d did not wait on holder %d", waiter, holder)
		case <-ticker.C:
		}
	}
}
func receive[T any](t *testing.T, ch <-chan T, timeout time.Duration) T {
	t.Helper()
	select {
	case got := <-ch:
		return got
	case <-time.After(timeout):
		t.Fatal("timed out waiting for operation")
		var zero T
		return zero
	}
}
func mustExec(t *testing.T, ctx context.Context, conn *pgx.Conn, query string, args ...any) {
	t.Helper()
	if _, err := conn.Exec(ctx, query, args...); err != nil {
		t.Fatalf("exec %q: %v", query, err)
	}
}
func mustExecTx(t *testing.T, ctx context.Context, tx pgx.Tx, query string, args ...any) {
	t.Helper()
	if _, err := tx.Exec(ctx, query, args...); err != nil {
		t.Fatalf("exec tx %q: %v", query, err)
	}
}
func mustScan(t *testing.T, ctx context.Context, conn *pgx.Conn, query string, values ...any) {
	t.Helper()
	destinations, params := values, []any(nil)
	if len(values) > 0 {
		if listed, ok := values[0].([]any); ok {
			destinations, params = listed, values[1:]
		}
	}
	if err := conn.QueryRow(ctx, query, params...).Scan(destinations...); err != nil {
		t.Fatalf("scan %q: %v", query, err)
	}
}
func hash(seed byte) []byte {
	out := make([]byte, 32)
	for i := range out {
		out[i] = seed + byte(i)
	}
	return out
}
func uuid(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012x", n) }
func randomSuffix(t *testing.T) string {
	t.Helper()
	raw := make([]byte, 6)
	if _, err := rand.Read(raw); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(raw)
}
func duration(t *testing.T, raw string) time.Duration {
	t.Helper()
	value, err := time.ParseDuration(raw)
	if err != nil || value <= 0 {
		t.Fatalf("duration %q: %v", raw, err)
	}
	return value
}
func databaseURL(t *testing.T, base, name string) string {
	t.Helper()
	parsed, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	parsed.Path = "/" + name
	return parsed.String()
}
func serverRoot(t *testing.T) string {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	return filepath.Clean(filepath.Join(filepath.Dir(file), "../../.."))
}
func redact(value, secret string) string {
	return strings.ReplaceAll(value, secret, "<TEST_DATABASE_URL>")
}
func mustJSON(t *testing.T, value any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
func assertJSON(t *testing.T, got, want json.RawMessage) {
	t.Helper()
	var a, b any
	if err := json.Unmarshal(got, &a); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(want, &b); err != nil {
		t.Fatal(err)
	}
	encodedA, _ := json.Marshal(a)
	encodedB, _ := json.Marshal(b)
	if string(encodedA) != string(encodedB) {
		t.Fatalf("JSON differs: got=%s want=%s", got, want)
	}
}
