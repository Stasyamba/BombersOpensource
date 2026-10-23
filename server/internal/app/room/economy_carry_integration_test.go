//go:build integration

package room

import (
	"context"
	"errors"
	"math"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	"github.com/Stasyamba/BombersOpensource/server/internal/progression"
	catalogstore "github.com/Stasyamba/BombersOpensource/server/internal/storage/catalog"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/energy"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	storageprogression "github.com/Stasyamba/BombersOpensource/server/internal/storage/progression"
	resultstore "github.com/Stasyamba/BombersOpensource/server/internal/storage/result"
	"github.com/google/uuid"
)

func TestIntegrationContent04CarriesEligibleTimeAcrossMatchesAndKeepsOldReleaseFrozen(t *testing.T) {
	ctx, db, app := resultsApp(t)
	first := resultsLogin(t, app, "Carry First")
	second := resultsLogin(t, app, "Carry Second")
	for _, tc := range []struct {
		name, release              string
		alive, gold, before, after int64
	}{
		{"new-19", "content-04", 19_000_000, 0, 0, 19_000_000},
		{"old-15-does-not-consume", "content-03", 15_000_000, 0, 0, 0},
		{"new-1-pays-carried", "content-04", 1_000_000, 1, 19_000_000, 0},
		{"new-15", "content-04", 15_000_000, 0, 0, 15_000_000},
		{"new-15-pays-one", "content-04", 15_000_000, 1, 15_000_000, 10_000_000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := carryFinishInput(t, ctx, db, app, tc.release, first.id, second.id, tc.alive,
				progression.MatchOutcome{Kind: progression.Ordinary, From: 1, To: 1},
				progression.MatchOutcome{Kind: progression.Ordinary, From: 2, To: 2})
			receipt, err := app.results.Finish(ctx, input)
			if err != nil {
				t.Fatal(err)
			}
			own := carryParticipant(t, receipt, first.id)
			if own.GoldSurvival != tc.gold || own.SurvivalCarryUSBefore != tc.before || own.SurvivalCarryUSAfter != tc.after {
				t.Fatalf("receipt=%+v, want gold/carry=%d/%d/%d", own, tc.gold, tc.before, tc.after)
			}
			var stored int64
			wantStored := tc.after
			if tc.release == "content-03" {
				// Old release must leave the prior carry untouched; its result projection is 0/0.
				wantStored = 19_000_000
			}
			if err := db.conn.QueryRow(ctx, "SELECT survival_carry_us FROM profiles WHERE id=$1", first.id).Scan(&stored); err != nil || stored != wantStored {
				t.Fatalf("stored carry=%d/%v, want %d after %s", stored, err, wantStored, tc.name)
			}
			if tc.name == "new-1-pays-carried" {
				var goldEntries int64
				if err := db.conn.QueryRow(ctx, "SELECT count(*) FROM wallet_entries WHERE operation_id=$1 AND profile_id=$2 AND currency='gold'", receipt.Operation.OperationID, first.id).Scan(&goldEntries); err != nil || goldEntries != 2 {
					t.Fatalf("same finish must journal level and survival gold separately: %d/%v", goldEntries, err)
				}
				before := receipt
				replay, err := app.results.Finish(ctx, input)
				if err != nil || !replay.Operation.Replay || carryParticipant(t, replay, first.id) != carryParticipant(t, before, first.id) {
					t.Fatalf("same-key replay=%+v/%v", replay, err)
				}
				var replayEntries int64
				if err := db.conn.QueryRow(ctx, "SELECT count(*) FROM wallet_entries WHERE operation_id=$1 AND profile_id=$2 AND currency='gold'", receipt.Operation.OperationID, first.id).Scan(&replayEntries); err != nil || replayEntries != goldEntries {
					t.Fatalf("replay journal count=%d/%v, want %d", replayEntries, err, goldEntries)
				}
			}
		})
	}
	last := resultsState(t, app, first.cookie)
	if last.Last == nil || last.Last.SurvivalCarryUSBefore != 15_000_000 || last.Last.SurvivalCarryUSAfter != 10_000_000 || last.Last.GoldSurvival != 1 {
		t.Fatalf("HTTP result carry=%+v", last.Last)
	}
}

func TestIntegrationResultRelease01Through04KeepTheirOwnTimeRules(t *testing.T) {
	ctx, db, app := resultsApp(t)
	first := resultsLogin(t, app, "Release Matrix First")
	second := resultsLogin(t, app, "Release Matrix Second")
	for _, id := range []string{"content-01", "content-02"} {
		raw, err := os.ReadFile("../../../../content/releases/" + id + ".json")
		if err != nil {
			t.Fatal(err)
		}
		release, err := catalog.LoadRelease(raw)
		if err != nil || release.ID() != id {
			t.Fatalf("load %s=%+v/%v", id, release, err)
		}
		if err := catalogstore.Seed(ctx, app.pool, release, raw); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.conn.Exec(ctx, "UPDATE profiles SET survival_carry_us=19000000 WHERE id=$1", first.id); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		release                                     string
		aliveUS, gold, before, after, stored, quick int64
	}{
		{"content-01", 21_000_000, 0, 0, 0, 19_000_000, 0},
		{"content-02", 21_000_000, 1, 0, 0, 19_000_000, 1},
		{"content-03", 21_000_000, 1, 0, 0, 19_000_000, 2},
		{"content-04", 1_000_000, 1, 19_000_000, 0, 0, 3},
	} {
		t.Run(tc.release, func(t *testing.T) {
			input := carryFinishInput(t, ctx, db, app, tc.release, first.id, second.id, tc.aliveUS,
				progression.MatchOutcome{Kind: progression.Ordinary, From: 1, To: 1},
				progression.MatchOutcome{Kind: progression.Ordinary, From: 2, To: 2})
			receipt, err := app.results.Finish(ctx, input)
			if err != nil {
				t.Fatal(err)
			}
			own := carryParticipant(t, receipt, first.id)
			var stored int64
			if err := db.conn.QueryRow(ctx, "SELECT survival_carry_us FROM profiles WHERE id=$1", first.id).Scan(&stored); err != nil ||
				own.AwardedXP != 20 || own.GoldSurvival != tc.gold || own.SurvivalCarryUSBefore != tc.before ||
				own.SurvivalCarryUSAfter != tc.after || own.QuickMatchesCompleted != tc.quick || stored != tc.stored {
				t.Fatalf("%s receipt=%+v stored=%d/%v", tc.release, own, stored, err)
			}
		})
	}
}

func TestIntegrationContent04FriendMatchesCarryWithoutQuickProgress(t *testing.T) {
	ctx, db, app := resultsApp(t)
	first := resultsLogin(t, app, "Friend Carry First")
	second := resultsLogin(t, app, "Friend Carry Second")
	for _, tc := range []struct{ aliveUS, gold, after int64 }{{19_000_000, 0, 19_000_000}, {1_000_000, 1, 0}} {
		input := carryFinishInput(t, ctx, db, app, "content-04", first.id, second.id, tc.aliveUS,
			progression.MatchOutcome{Kind: progression.Ordinary, From: 1, To: 1},
			progression.MatchOutcome{Kind: progression.Ordinary, From: 2, To: 2})
		if _, err := db.conn.Exec(ctx, "UPDATE matches SET room_kind='friend' WHERE id=$1", input.MatchID); err != nil {
			t.Fatal(err)
		}
		receipt, err := app.results.Finish(ctx, input)
		if err != nil {
			t.Fatal(err)
		}
		own := carryParticipant(t, receipt, first.id)
		if own.GoldSurvival != tc.gold || own.SurvivalCarryUSAfter != tc.after || own.QuickMatchesCompleted != 0 {
			t.Fatalf("friend carry=%+v", own)
		}
	}
}

func TestIntegrationContent05LateOldXPWaitsForPositiveNewOutcome(t *testing.T) {
	ctx, db, app := resultsApp(t)
	first := resultsLogin(t, app, "Late Old XP")
	second := resultsLogin(t, app, "Late Old XP Other")
	if _, err := db.conn.Exec(ctx, "UPDATE profiles SET experience=29,level=1,version=version+1 WHERE id=$1", first.id); err != nil {
		t.Fatal(err)
	}
	old := carryFinishInput(t, ctx, db, app, "content-04", first.id, second.id, 0,
		progression.MatchOutcome{Kind: progression.Ordinary, From: 1, To: 1},
		progression.MatchOutcome{Kind: progression.Ordinary, From: 2, To: 2})
	if receipt, err := app.results.Finish(ctx, old); err != nil || carryParticipant(t, receipt, first.id).Level != 1 {
		t.Fatalf("old result must keep old threshold: %+v/%v", receipt, err)
	}
	excluded := carryFinishInput(t, ctx, db, app, "content-05", first.id, second.id, 21_000_000,
		progression.MatchOutcome{Kind: progression.TechnicalDefeat, From: 2, To: 2},
		progression.MatchOutcome{Kind: progression.Ordinary, From: 1, To: 1})
	receipt, err := app.results.Finish(ctx, excluded)
	if err != nil {
		t.Fatal(err)
	}
	if own := carryParticipant(t, receipt, first.id); own.AwardedXP != 0 || own.Experience != 49 || own.Level != 1 || own.GoldSurvival != 0 {
		t.Fatalf("excluded zero-XP outcome caught up a level: %+v", own)
	}
	eligible := carryFinishInput(t, ctx, db, app, "content-05", first.id, second.id, 0,
		progression.MatchOutcome{Kind: progression.Ordinary, From: 2, To: 2},
		progression.MatchOutcome{Kind: progression.Ordinary, From: 1, To: 1})
	receipt, err = app.results.Finish(ctx, eligible)
	if err != nil {
		t.Fatal(err)
	}
	if own := carryParticipant(t, receipt, first.id); own.AwardedXP != 10 || own.Experience != 59 || own.Level != 2 {
		t.Fatalf("first positive new XP failed to cross level2: %+v", own)
	}
	var awards, gold int64
	if err := db.conn.QueryRow(ctx, "SELECT count(*) FROM level_awards WHERE profile_id=$1 AND level=2", first.id).Scan(&awards); err != nil {
		t.Fatal(err)
	}
	if err := db.conn.QueryRow(ctx, "SELECT balance FROM wallets WHERE profile_id=$1 AND currency='gold'", first.id).Scan(&gold); err != nil || awards != 1 || gold != 25 {
		t.Fatalf("lagged level award count/gold=%d/%d/%v", awards, gold, err)
	}
}

func TestIntegrationContent04ExcludedAndSimultaneousOutcomesKeepCarry(t *testing.T) {
	ctx, db, app := resultsApp(t)
	first := resultsLogin(t, app, "Carry Excluded")
	second := resultsLogin(t, app, "Carry Witness")
	if _, err := db.conn.Exec(ctx, "UPDATE profiles SET survival_carry_us=19000000 WHERE id=$1", first.id); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name        string
		outcome     progression.MatchOutcome
		xp          int64
		gold, after int64
	}{
		{"technical", progression.MatchOutcome{Kind: progression.TechnicalDefeat, From: 1, To: 2}, 0, 0, 19_000_000},
		{"voluntary", progression.MatchOutcome{Kind: progression.VoluntaryLeave, From: 1, To: 2}, 0, 0, 19_000_000},
		{"normal-simultaneous", progression.MatchOutcome{Kind: progression.SimultaneousFinalDefeat, From: 1, To: 2}, 2, 2, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := carryFinishInput(t, ctx, db, app, "content-04", first.id, second.id, 21_000_000, tc.outcome,
				progression.MatchOutcome{Kind: progression.TechnicalDefeat, From: 1, To: 2})
			receipt, err := app.results.Finish(ctx, input)
			if err != nil {
				t.Fatal(err)
			}
			own := carryParticipant(t, receipt, first.id)
			if own.AwardedXP != tc.xp || own.GoldSurvival != tc.gold || own.SurvivalCarryUSBefore != 19_000_000 || own.SurvivalCarryUSAfter != tc.after {
				t.Fatalf("excluded/simultaneous receipt=%+v", own)
			}
		})
	}
	if _, err := db.conn.Exec(ctx, "UPDATE profiles SET survival_carry_us=19000000 WHERE id=$1", first.id); err != nil {
		t.Fatal(err)
	}
	legacy := carryFinishInput(t, ctx, db, app, "content-03", first.id, second.id, 30_000_000,
		progression.MatchOutcome{Kind: progression.UnrecoverableGameFailure},
		progression.MatchOutcome{Kind: progression.UnrecoverableGameFailure})
	legacyCancel, err := app.results.Cancel(ctx, resultstore.CancelInput{OperationKey: "room:cancel:" + legacy.MatchID, RequestHash: legacy.RequestHash, ExpectedGeneration: legacy.ExpectedGeneration, MatchID: legacy.MatchID, CanceledAt: time.Now().UTC(), FinishReason: "test_legacy_cancel", Participants: legacy.Participants})
	if err != nil || carryParticipant(t, legacyCancel, first.id).SurvivalCarryUSBefore != 0 || carryParticipant(t, legacyCancel, first.id).SurvivalCarryUSAfter != 0 {
		t.Fatalf("old release cancellation projected carry: %+v/%v", legacyCancel, err)
	}
	var afterLegacy int64
	if err := db.conn.QueryRow(ctx, "SELECT survival_carry_us FROM profiles WHERE id=$1", first.id).Scan(&afterLegacy); err != nil || afterLegacy != 19_000_000 {
		t.Fatalf("old release cancellation changed carry=%d/%v", afterLegacy, err)
	}
	input := carryFinishInput(t, ctx, db, app, "content-04", first.id, second.id, 30_000_000,
		progression.MatchOutcome{Kind: progression.UnrecoverableGameFailure},
		progression.MatchOutcome{Kind: progression.UnrecoverableGameFailure})
	var before int64
	if err := db.conn.QueryRow(ctx, "SELECT survival_carry_us FROM profiles WHERE id=$1", first.id).Scan(&before); err != nil {
		t.Fatal(err)
	}
	receipt, err := app.results.Cancel(ctx, resultstore.CancelInput{OperationKey: "room:cancel:" + input.MatchID, RequestHash: input.RequestHash, ExpectedGeneration: input.ExpectedGeneration, MatchID: input.MatchID, CanceledAt: time.Now().UTC(), FinishReason: "test_cancel", Participants: input.Participants})
	if err != nil {
		t.Fatal(err)
	}
	own := carryParticipant(t, receipt, first.id)
	if own.GoldSurvival != 0 || own.AwardedXP != 0 || own.SurvivalCarryUSBefore != before || own.SurvivalCarryUSAfter != before {
		t.Fatalf("cancellation consumed carry: %+v", own)
	}
}

func TestIntegrationContent04QuickMilestoneAt100OnceWithCarry(t *testing.T) {
	ctx, db, app := resultsApp(t)
	first := resultsLogin(t, app, "Carry Hundred")
	second := resultsLogin(t, app, "Carry Hundred Other")
	if _, err := db.conn.Exec(ctx, "UPDATE profiles SET quick_matches_completed=98,version=version+1 WHERE id=$1", first.id); err != nil {
		t.Fatal(err)
	}
	for match := 99; match <= 101; match++ {
		input := carryFinishInput(t, ctx, db, app, "content-04", first.id, second.id, 19_000_000,
			progression.MatchOutcome{Kind: progression.Ordinary, From: 1, To: 1},
			progression.MatchOutcome{Kind: progression.Ordinary, From: 2, To: 2})
		receipt, err := app.results.Finish(ctx, input)
		if err != nil {
			t.Fatal(err)
		}
		own := carryParticipant(t, receipt, first.id)
		wantMilestone := int16(0)
		if match == 100 {
			wantMilestone = 1
		}
		if own.QuickMatchesCompleted != int64(match) || own.MilestoneCrystals != wantMilestone {
			t.Fatalf("quick match %d receipt=%+v", match, own)
		}
	}
	var crystals, count int64
	if err := db.conn.QueryRow(ctx, "SELECT balance FROM wallets WHERE profile_id=$1 AND currency='crystal'", first.id).Scan(&crystals); err != nil {
		t.Fatal(err)
	}
	if err := db.conn.QueryRow(ctx, "SELECT quick_matches_completed FROM profiles WHERE id=$1", first.id).Scan(&count); err != nil || crystals != 1 || count != 101 {
		t.Fatalf("milestone crystals/count=%d/%d/%v", crystals, count, err)
	}
}

func TestIntegrationResultUsesFrozenMatchReleaseXPAndRejectsInvalidManifest(t *testing.T) {
	ctx, db, app := resultsApp(t)
	first := resultsLogin(t, app, "Frozen XP First")
	second := resultsLogin(t, app, "Frozen XP Second")
	simultaneous := progression.MatchOutcome{Kind: progression.SimultaneousFinalDefeat, From: 1, To: 2}
	for _, tc := range []struct {
		release string
		wantXP  int64
	}{{"content-03", 0}, {"content-04", 2}} {
		input := carryFinishInput(t, ctx, db, app, tc.release, first.id, second.id, 20_000_000, simultaneous, simultaneous)
		receipt, err := app.results.Finish(ctx, input)
		if err != nil || carryParticipant(t, receipt, first.id).AwardedXP != tc.wantXP {
			t.Fatalf("release %s XP receipt=%+v/%v, want %d", tc.release, receipt, err, tc.wantXP)
		}
	}
	var original []byte
	if err := db.conn.QueryRow(ctx, "SELECT manifest FROM content_releases WHERE id='content-04'").Scan(&original); err != nil {
		t.Fatal(err)
	}
	if _, err := db.conn.Exec(ctx, "UPDATE content_releases SET manifest='{}'::jsonb WHERE id='content-04'"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.conn.Exec(context.Background(), "UPDATE content_releases SET manifest=$1 WHERE id='content-04'", original)
	})
	input := carryFinishInput(t, ctx, db, app, "content-04", first.id, second.id, 20_000_000, simultaneous, simultaneous)
	if _, err := app.results.Finish(ctx, input); err == nil {
		t.Fatal("malformed historical manifest silently fell back to active rules")
	}
	var state string
	if err := db.conn.QueryRow(ctx, "SELECT state FROM matches WHERE id=$1", input.MatchID).Scan(&state); err != nil || state != "running" {
		t.Fatalf("invalid manifest changed match state=%q/%v", state, err)
	}
}

func TestIntegrationContent04CarryRollsBackWithTerminalWalletFailure(t *testing.T) {
	ctx, db, app := resultsApp(t)
	first := resultsLogin(t, app, "Carry Rollback")
	second := resultsLogin(t, app, "Carry Rollback Other")
	if _, err := db.conn.Exec(ctx, "UPDATE wallets SET balance=$1 WHERE profile_id=$2 AND currency='gold'", int64(math.MaxInt64), first.id); err != nil {
		t.Fatal(err)
	}
	input := carryFinishInput(t, ctx, db, app, "content-04", first.id, second.id, 21_000_000,
		progression.MatchOutcome{Kind: progression.Ordinary, From: 1, To: 1},
		progression.MatchOutcome{Kind: progression.Ordinary, From: 2, To: 2})
	if _, err := app.results.Finish(ctx, input); err == nil {
		t.Fatal("overflowed wallet accepted")
	}
	var carry int64
	if err := db.conn.QueryRow(ctx, "SELECT survival_carry_us FROM profiles WHERE id=$1", first.id).Scan(&carry); err != nil || carry != 0 {
		t.Fatalf("rolled-back carry=%d/%v", carry, err)
	}
	if _, err := db.conn.Exec(ctx, "UPDATE wallets SET balance=0 WHERE profile_id=$1 AND currency='gold'", first.id); err != nil {
		t.Fatal(err)
	}
	if _, err := app.results.Finish(ctx, input); err != nil {
		t.Fatalf("same terminal after rollback: %v", err)
	}
}

func TestIntegrationContent04ConcurrentAndLateFinalsSerializeCarry(t *testing.T) {
	for _, concurrent := range []bool{false, true} {
		name := "late-first-match"
		if concurrent {
			name = "concurrent"
		}
		t.Run(name, func(t *testing.T) {
			ctx, db, app := resultsApp(t)
			first := resultsLogin(t, app, "Carry Order First")
			second := resultsLogin(t, app, "Carry Order Second")
			outcomeFirst := progression.MatchOutcome{Kind: progression.Ordinary, From: 1, To: 1}
			outcomeSecond := progression.MatchOutcome{Kind: progression.Ordinary, From: 2, To: 2}
			older := carryFinishInput(t, ctx, db, app, "content-04", first.id, second.id, 19_000_000, outcomeFirst, outcomeSecond)
			newer := carryFinishInput(t, ctx, db, app, "content-04", first.id, second.id, 1_000_000, outcomeFirst, outcomeSecond)
			finish := func(input resultstore.FinishInput) (resultstore.Receipt, error) {
				for attempt := 0; attempt < 8; attempt++ {
					for index := range input.Participants {
						profile, err := app.readProfile(ctx, input.Participants[index].ProfileID)
						if err != nil {
							return resultstore.Receipt{}, err
						}
						input.Participants[index].ExpectedProfileVersion = profile.Version
					}
					receipt, err := app.results.Finish(ctx, input)
					if err == nil {
						return receipt, nil
					}
				}
				return resultstore.Receipt{}, context.DeadlineExceeded
			}
			var receipts [2]resultstore.Receipt
			var errs [2]error
			if concurrent {
				var ready sync.WaitGroup
				ready.Add(2)
				for index, input := range []resultstore.FinishInput{older, newer} {
					go func(index int, input resultstore.FinishInput) {
						defer ready.Done()
						receipts[index], errs[index] = finish(input)
					}(index, input)
				}
				ready.Wait()
			} else {
				receipts[1], errs[1] = finish(newer)
				receipts[0], errs[0] = finish(older)
			}
			if errs[0] != nil || errs[1] != nil {
				t.Fatalf("finals errors=%v/%v", errs[0], errs[1])
			}
			if carryParticipant(t, receipts[0], first.id).GoldSurvival+carryParticipant(t, receipts[1], first.id).GoldSurvival != 1 {
				t.Fatalf("duplicate or lost carried gold: %+v/%+v", receipts[0], receipts[1])
			}
			var carry, gold, completed int64
			if err := db.conn.QueryRow(ctx, "SELECT survival_carry_us,quick_matches_completed FROM profiles WHERE id=$1", first.id).Scan(&carry, &completed); err != nil {
				t.Fatal(err)
			}
			if err := db.conn.QueryRow(ctx, "SELECT balance FROM wallets WHERE profile_id=$1 AND currency='gold'", first.id).Scan(&gold); err != nil || carry != 0 || gold != 1 || completed != 2 {
				t.Fatalf("aggregate carry/gold/completions=%d/%d/%d/%v", carry, gold, completed, err)
			}
		})
	}
}

func TestIntegrationContent04LostCommitResponseReplaysWithoutSecondCarryAward(t *testing.T) {
	ctx, db, app := resultsApp(t)
	first := resultsLogin(t, app, "Carry Unknown")
	second := resultsLogin(t, app, "Carry Unknown Other")
	input := carryFinishInput(t, ctx, db, app, "content-04", first.id, second.id, 21_000_000,
		progression.MatchOutcome{Kind: progression.Ordinary, From: 1, To: 1},
		progression.MatchOutcome{Kind: progression.Ordinary, From: 2, To: 2})
	var committed atomic.Int32
	ops := operation.NewForIntegrationTests(app.pool, operation.IntegrationFaults{AfterCommit: func(context.Context, int) error {
		if committed.Add(1) == 1 {
			return operation.ErrCommitResponseLost
		}
		return nil
	}})
	energyStore := energy.New(ops)
	withFault := resultstore.New(ops, energyStore, storageprogression.New(energyStore))
	if _, err := withFault.Finish(ctx, input); !errors.Is(err, operation.ErrOutcomeUnknown) {
		t.Fatalf("lost commit response=%v, want unknown", err)
	}
	var beforeCarry, beforeGold, beforeEntries int64
	if err := db.conn.QueryRow(ctx, "SELECT survival_carry_us FROM profiles WHERE id=$1", first.id).Scan(&beforeCarry); err != nil {
		t.Fatal(err)
	}
	if err := db.conn.QueryRow(ctx, "SELECT balance FROM wallets WHERE profile_id=$1 AND currency='gold'", first.id).Scan(&beforeGold); err != nil {
		t.Fatal(err)
	}
	if err := db.conn.QueryRow(ctx, "SELECT count(*) FROM wallet_entries WHERE profile_id=$1 AND reason='match.survival'", first.id).Scan(&beforeEntries); err != nil {
		t.Fatal(err)
	}
	replay, err := app.results.Finish(ctx, input)
	if err != nil || !replay.Operation.Replay || carryParticipant(t, replay, first.id).GoldSurvival != 1 {
		t.Fatalf("unknown outcome replay=%+v/%v", replay, err)
	}
	var afterCarry, afterGold, afterEntries int64
	_ = db.conn.QueryRow(ctx, "SELECT survival_carry_us FROM profiles WHERE id=$1", first.id).Scan(&afterCarry)
	_ = db.conn.QueryRow(ctx, "SELECT balance FROM wallets WHERE profile_id=$1 AND currency='gold'", first.id).Scan(&afterGold)
	_ = db.conn.QueryRow(ctx, "SELECT count(*) FROM wallet_entries WHERE profile_id=$1 AND reason='match.survival'", first.id).Scan(&afterEntries)
	if beforeCarry != 1_000_000 || beforeGold != 1 || beforeEntries != 1 || afterCarry != beforeCarry || afterGold != beforeGold || afterEntries != beforeEntries {
		t.Fatalf("unknown replay duplicated carry/gold/entries %d/%d/%d -> %d/%d/%d", beforeCarry, beforeGold, beforeEntries, afterCarry, afterGold, afterEntries)
	}
}

func carryFinishInput(t *testing.T, ctx context.Context, db *gearDatabase, app *runtimeFixture, release, first, second string, aliveUS int64, firstOutcome, secondOutcome progression.MatchOutcome) resultstore.FinishInput {
	t.Helper()
	matchID := uuid.NewString()
	if _, err := db.conn.Exec(ctx, "INSERT INTO matches(id,room_id,owner_generation,content_release_id,map_code,random_seed,state,started_at,room_kind) VALUES($1,$2,$3,$4,'fields-1',$5,'running',$6,'quick')", matchID, uuid.NewString(), app.owner.Snapshot().Generation, release, make([]byte, 32), time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	participants := make([]resultstore.Participant, 0, 2)
	for index, profileID := range []string{first, second} {
		if _, err := db.conn.Exec(ctx, "INSERT INTO match_participants(match_id,profile_id,slot,state,ready_revision,character_code,loadout_snapshot,entry_energy,awarded_xp) VALUES($1,$2,$3,'playing',1,'joe','{}',3,0)", matchID, profileID, index); err != nil {
			t.Fatal(err)
		}
		profile, err := app.readProfile(ctx, profileID)
		if err != nil {
			t.Fatal(err)
		}
		outcome := firstOutcome
		observedUS := aliveUS
		if index == 1 {
			outcome, observedUS = secondOutcome, 0
		}
		participants = append(participants, resultstore.Participant{ProfileID: profileID, ExpectedProfileVersion: profile.Version, ReadyRevision: 1, Outcome: outcome, AliveCombatUS: observedUS})
	}
	return resultstore.FinishInput{OperationKey: "room:finish:" + matchID, RequestHash: make([]byte, 32), ExpectedGeneration: app.owner.Snapshot().Generation, MatchID: matchID, FinishedAt: time.Now().UTC(), FinishReason: "world", Participants: participants}
}

func carryParticipant(t *testing.T, receipt resultstore.Receipt, profileID string) resultstore.ParticipantReceipt {
	t.Helper()
	for _, participant := range receipt.Participants {
		if participant.ProfileID == profileID {
			return participant
		}
	}
	t.Fatalf("profile %s missing from terminal receipt", profileID)
	return resultstore.ParticipantReceipt{}
}
