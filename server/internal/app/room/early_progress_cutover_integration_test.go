//go:build integration

package room

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

type cutoverProof struct {
	ProfileID  string     `json:"profile_id"`
	Experience int64      `json:"experience"`
	OldLevel   int        `json:"old_level"`
	NewLevel   int        `json:"new_level"`
	OldGold    int64      `json:"old_gold"`
	NewGold    int64      `json:"new_gold"`
	OldEnergy  int64      `json:"old_energy"`
	NewEnergy  int64      `json:"new_energy"`
	OldAnchor  *time.Time `json:"old_anchor"`
	NewAnchor  *time.Time `json:"new_anchor"`
	OldVersion int64      `json:"old_version"`
	NewVersion int64      `json:"new_version"`
}

type cutoverReport struct {
	ProfileCount      int64          `json:"profile_count"`
	PromotedProfiles  int64          `json:"promoted_profiles"`
	NewLevelAwards    int64          `json:"new_level_awards"`
	GoldDelta         int64          `json:"gold_delta"`
	EnergyDelta       int64          `json:"energy_delta"`
	BeforeFingerprint string         `json:"before_fingerprint"`
	AfterFingerprint  string         `json:"after_fingerprint"`
	PolicySHA256      string         `json:"policy_sha256"`
	ProfileProofs     []cutoverProof `json:"profile_proofs"`
}

func TestIntegrationEarlyProgressCutoverActualSQLPreviewLedgerProofAndPreconditions(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	app, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	profiles := []resultTestProfile{
		resultsLogin(t, app, "Cutover Forty XP"),
		resultsLogin(t, app, "Cutover One Ten XP"),
		resultsLogin(t, app, "Cutover Fraction"),
		resultsLogin(t, app, "Cutover Above Cap"),
	}
	if _, err := db.conn.Exec(ctx, "DELETE FROM economy_cutovers WHERE id='content-05'"); err != nil {
		t.Fatal(err)
	}
	for index, profile := range profiles {
		current := []struct {
			xp          int64
			level       int
			gold, units int64
			anchor      string
		}{
			{40, 1, 111, 37, "540 seconds"},
			{110, 2, 222, 38, "650 seconds"},
			{20, 1, 333, 37, "540 seconds"},
			{0, 1, 444, 45, ""},
		}[index]
		if _, err := db.conn.Exec(ctx, "UPDATE profiles SET experience=$1,level=$2 WHERE id=$3", current.xp, current.level, profile.id); err != nil {
			t.Fatal(err)
		}
		if _, err := db.conn.Exec(ctx, "UPDATE wallets SET balance=$1 WHERE profile_id=$2 AND currency='gold'", current.gold, profile.id); err != nil {
			t.Fatal(err)
		}
		if current.anchor == "" {
			if _, err := db.conn.Exec(ctx, "UPDATE profile_energy SET units=$1,regen_anchor_at=NULL WHERE profile_id=$2", current.units, profile.id); err != nil {
				t.Fatal(err)
			}
		} else if _, err := db.conn.Exec(ctx, "UPDATE profile_energy SET units=$1,regen_anchor_at=now()-$2::interval WHERE profile_id=$3", current.units, current.anchor, profile.id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.conn.Exec(ctx, "INSERT INTO profile_items(profile_id,item_code,owned_uses) VALUES($1,'small-medkit',1)", profiles[2].id); err != nil {
		t.Fatal(err)
	}
	var priorOperationID string
	if err := db.conn.QueryRow(ctx, "SELECT acquired_operation_id FROM profile_characters WHERE profile_id=$1 AND character_code='joe'", profiles[1].id).Scan(&priorOperationID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.conn.Exec(ctx, "INSERT INTO level_awards(profile_id,level,operation_id,awarded_at) VALUES($1,2,$2,now())", profiles[1].id, priorOperationID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.conn.Exec(ctx, "INSERT INTO level_awards_before_economy_reset(profile_id,level,operation_id,awarded_at,archived_at) VALUES($1,2,$2,now(),now())", profiles[3].id, priorOperationID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.conn.Exec(ctx, "INSERT INTO wallet_entries(operation_id,profile_id,currency,delta,balance_after,reason,created_at) VALUES($1,$2,'gold',0,333,'test.prior',now())", priorOperationID, profiles[2].id); err != nil {
		t.Fatal(err)
	}
	var beforeOutbox int64
	if err := db.conn.QueryRow(ctx, "SELECT count(*) FROM outbox_events").Scan(&beforeOutbox); err != nil {
		t.Fatal(err)
	}
	assertCutoverBlocked(t, ctx, db, "live owner")
	app.Close()

	preview := decodeCutoverJSON(t, runCutoverFile(t, ctx, db, "early_progress_preview.sql", true))
	var expected struct {
		ProfileCount      int64  `json:"profile_count"`
		PromotedProfiles  int64  `json:"promoted_profiles"`
		NewLevelAwards    int64  `json:"new_level_awards"`
		GoldDelta         int64  `json:"gold_delta"`
		EnergyDelta       int64  `json:"estimated_energy_delta"`
		BeforeFingerprint string `json:"before_fingerprint"`
	}
	if err := json.Unmarshal(preview, &expected); err != nil {
		t.Fatal(err)
	}
	if expected.ProfileCount != 4 || expected.PromotedProfiles != 2 || expected.NewLevelAwards != 2 || expected.GoldDelta != 50 || expected.EnergyDelta != 5 {
		t.Fatalf("preview=%+v", expected)
	}

	matchID := uuid.NewString()
	if _, err := db.conn.Exec(ctx, "INSERT INTO matches(id,room_id,owner_generation,content_release_id,map_code,random_seed,state,started_at) VALUES($1,$2,1,'content-05','fields-1',$3,'running',now())", matchID, uuid.NewString(), make([]byte, 32)); err != nil {
		t.Fatal(err)
	}
	assertCutoverBlocked(t, ctx, db, "running")
	if _, err := db.conn.Exec(ctx, "DELETE FROM matches WHERE id=$1", matchID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.conn.Exec(ctx, "UPDATE profile_energy SET reserved_units=3 WHERE profile_id=$1", profiles[2].id); err != nil {
		t.Fatal(err)
	}
	assertCutoverBlocked(t, ctx, db, "reserved energy")
	if _, err := db.conn.Exec(ctx, "UPDATE profile_energy SET reserved_units=0 WHERE profile_id=$1", profiles[2].id); err != nil {
		t.Fatal(err)
	}
	assignmentID := uuid.NewString()
	if _, err := db.conn.Exec(ctx, `INSERT INTO bot_assignments(id,owner_generation,profile_id,room_id,search_id,behavior,policy_version,reason,status,not_before,admission_deadline,created_at,updated_at)
		VALUES($1,1,$2,$3,$4,'greedy-v1','quick-v1','test','issued',now(),now()+interval '1 minute',now(),now())`, assignmentID, profiles[3].id, uuid.NewString(), uuid.NewString()); err != nil {
		t.Fatal(err)
	}
	assertCutoverBlocked(t, ctx, db, "active assignment")
	if _, err := db.conn.Exec(ctx, "UPDATE bot_assignments SET status='finished' WHERE id=$1", assignmentID); err != nil {
		t.Fatal(err)
	}
	preparingID := uuid.NewString()
	if _, err := db.conn.Exec(ctx, "INSERT INTO matches(id,room_id,owner_generation,content_release_id,random_seed,state) VALUES($1,$2,1,'content-05',$3,'preparing')", preparingID, uuid.NewString(), make([]byte, 32)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.conn.Exec(ctx, "INSERT INTO match_participants(match_id,profile_id,state,ready_revision,entry_energy,awarded_xp) VALUES($1,$2,'waiting',0,0,0)", preparingID, profiles[2].id); err != nil {
		t.Fatal(err)
	}
	assertCutoverBlocked(t, ctx, db, "active preparation")
	if _, err := db.conn.Exec(ctx, "UPDATE match_participants SET state='left' WHERE match_id=$1", preparingID); err != nil {
		t.Fatal(err)
	}

	actual := decodeCutoverJSON(t, runCutoverFile(t, ctx, db, "activate_early_progress.sql", true))
	var result cutoverReport
	if err := json.Unmarshal(actual, &result); err != nil {
		t.Fatal(err)
	}
	if result.ProfileCount != 4 || result.PromotedProfiles != 2 || result.NewLevelAwards != 2 || result.GoldDelta != 50 || result.EnergyDelta != 5 ||
		result.BeforeFingerprint != expected.BeforeFingerprint || result.AfterFingerprint == result.BeforeFingerprint ||
		result.PolicySHA256 != "545b40fbf3242af374d250c6dccbeeace694cebb128a1b49fdb13d3d2387bc79" || len(result.ProfileProofs) != 4 {
		t.Fatalf("cutover report=%+v", result)
	}
	proofs := make(map[string]cutoverProof, 4)
	for _, proof := range result.ProfileProofs {
		proofs[proof.ProfileID] = proof
		if proof.NewVersion != proof.OldVersion+1 {
			t.Fatalf("profile version was not fenced: %+v", proof)
		}
	}
	for index, want := range []struct {
		oldLevel, newLevel                     int
		oldGold, newGold, oldEnergy, newEnergy int64
	}{
		{1, 2, 111, 136, 37, 40}, {2, 3, 222, 247, 38, 40},
		{1, 1, 333, 333, 37, 37}, {1, 1, 444, 444, 45, 45},
	} {
		got := proofs[profiles[index].id]
		if got.OldLevel != want.oldLevel || got.NewLevel != want.newLevel || got.OldGold != want.oldGold || got.NewGold != want.newGold ||
			got.OldEnergy != want.oldEnergy || got.NewEnergy != want.newEnergy {
			t.Fatalf("profile %d proof=%+v", index, got)
		}
		if index == 3 && (got.OldAnchor != nil || got.NewAnchor != nil) ||
			index == 2 && (got.OldAnchor == nil || got.NewAnchor == nil) ||
			index < 2 && (got.OldAnchor == nil || got.NewAnchor != nil) {
			t.Fatalf("profile %d anchors=%+v", index, got)
		}
	}
	frac := proofs[profiles[2].id]
	if frac.OldAnchor == nil || frac.NewAnchor == nil {
		t.Fatalf("fractional recovery anchor missing: %+v", frac)
	}
	var appliedAt time.Time
	if err := db.conn.QueryRow(ctx, "SELECT applied_at FROM economy_cutovers WHERE id='content-05'").Scan(&appliedAt); err != nil {
		t.Fatal(err)
	}
	oldProgress := appliedAt.Sub(*frac.OldAnchor) % (10 * time.Minute)
	newProgress := appliedAt.Sub(*frac.NewAnchor)
	if delta := newProgress - oldProgress/10; delta < -time.Microsecond || delta > time.Microsecond {
		t.Fatalf("fractional rebase old=%s new=%s delta=%s", oldProgress, newProgress, delta)
	}
	var owned, archived, oldLedger, goldJournal, energyJournal, newAwards, activeSession int64
	queries := []struct {
		query string
		args  []any
		out   *int64
	}{
		{"SELECT owned_uses FROM profile_items WHERE profile_id=$1 AND item_code='small-medkit'", []any{profiles[2].id}, &owned},
		{"SELECT count(*) FROM level_awards_before_economy_reset WHERE profile_id=$1", []any{profiles[3].id}, &archived},
		{"SELECT count(*) FROM wallet_entries WHERE profile_id=$1 AND reason='test.prior'", []any{profiles[2].id}, &oldLedger},
		{"SELECT count(*) FROM wallet_entries WHERE reason='progression.level_award.cutover'", nil, &goldJournal},
		{"SELECT count(*) FROM energy_entries WHERE reason='energy.early_progress_cutover'", nil, &energyJournal},
		{"SELECT count(*) FROM level_awards WHERE operation_id=(SELECT id FROM operations WHERE operation_key='economy:activate:content-05')", nil, &newAwards},
		{"SELECT count(*) FROM sessions WHERE ended_at IS NULL", nil, &activeSession},
	}
	for _, query := range queries {
		if err := db.conn.QueryRow(ctx, query.query, query.args...).Scan(query.out); err != nil {
			t.Fatal(err)
		}
	}
	if owned != 1 || archived != 1 || oldLedger != 1 || goldJournal != 2 || energyJournal != 4 || newAwards != 2 || activeSession != 0 {
		t.Fatalf("owned/archive/oldledger/goldjournal/energyjournal/awards/active=%d/%d/%d/%d/%d/%d/%d", owned, archived, oldLedger, goldJournal, energyJournal, newAwards, activeSession)
	}
	var afterOutbox int64
	if err := db.conn.QueryRow(ctx, "SELECT count(*) FROM outbox_events").Scan(&afterOutbox); err != nil || afterOutbox != beforeOutbox {
		t.Fatalf("offline cutover changed existing outbox=%d->%d/%v", beforeOutbox, afterOutbox, err)
	}
	var abandonedMatch, abandonedParticipant string
	if err := db.conn.QueryRow(ctx, "SELECT m.state,mp.state FROM matches m JOIN match_participants mp ON mp.match_id=m.id WHERE m.id=$1", preparingID).Scan(&abandonedMatch, &abandonedParticipant); err != nil || abandonedMatch != "preparing" || abandonedParticipant != "left" {
		t.Fatalf("abandoned preparation changed=%s/%s/%v", abandonedMatch, abandonedParticipant, err)
	}
	assertCutoverBlocked(t, ctx, db, "same cutover rerun")
	var afterGoldJournal, afterEnergyJournal int64
	_ = db.conn.QueryRow(ctx, "SELECT count(*) FROM wallet_entries WHERE reason='progression.level_award.cutover'").Scan(&afterGoldJournal)
	_ = db.conn.QueryRow(ctx, "SELECT count(*) FROM energy_entries WHERE reason='energy.early_progress_cutover'").Scan(&afterEnergyJournal)
	if afterGoldJournal != goldJournal || afterEnergyJournal != energyJournal {
		t.Fatal("rejected rerun changed journals")
	}
}

func TestIntegrationEarlyProgressCutoverLateFailureRollsBackEverything(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	app, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	profile := resultsLogin(t, app, "Cutover Rollback")
	app.Close()
	if _, err := db.conn.Exec(ctx, "DELETE FROM economy_cutovers WHERE id='content-05'"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.conn.Exec(ctx, "UPDATE profiles SET experience=40,level=1 WHERE id=$1", profile.id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.conn.Exec(ctx, "UPDATE profile_energy SET units=37,regen_anchor_at=now()-interval '540 seconds' WHERE profile_id=$1", profile.id); err != nil {
		t.Fatal(err)
	}
	var originalAnchor time.Time
	if err := db.conn.QueryRow(ctx, "SELECT regen_anchor_at FROM profile_energy WHERE profile_id=$1", profile.id).Scan(&originalAnchor); err != nil {
		t.Fatal(err)
	}
	if _, err := db.conn.Exec(ctx, "ALTER TABLE economy_cutovers ADD CONSTRAINT cutover_test_late_failure CHECK (id<>'content-05')"); err != nil {
		t.Fatal(err)
	}
	assertCutoverBlocked(t, ctx, db, "forced marker insert failure")
	var xp, gold, units, version, awards, energyEntries, operationCount, markerCount int64
	var anchor time.Time
	if err := db.conn.QueryRow(ctx, "SELECT experience,version FROM profiles WHERE id=$1", profile.id).Scan(&xp, &version); err != nil {
		t.Fatal(err)
	}
	if err := db.conn.QueryRow(ctx, "SELECT balance FROM wallets WHERE profile_id=$1 AND currency='gold'", profile.id).Scan(&gold); err != nil {
		t.Fatal(err)
	}
	if err := db.conn.QueryRow(ctx, "SELECT units,regen_anchor_at FROM profile_energy WHERE profile_id=$1", profile.id).Scan(&units, &anchor); err != nil {
		t.Fatal(err)
	}
	if err := db.conn.QueryRow(ctx, "SELECT count(*) FROM level_awards WHERE profile_id=$1", profile.id).Scan(&awards); err != nil {
		t.Fatal(err)
	}
	for _, query := range []struct {
		sql string
		out *int64
	}{
		{"SELECT count(*) FROM energy_entries WHERE reason='energy.early_progress_cutover'", &energyEntries},
		{"SELECT count(*) FROM operations WHERE operation_key='economy:activate:content-05'", &operationCount},
		{"SELECT count(*) FROM economy_cutovers WHERE id='content-05'", &markerCount},
	} {
		if err := db.conn.QueryRow(ctx, query.sql).Scan(query.out); err != nil {
			t.Fatal(err)
		}
	}
	if xp != 40 || version != 1 || gold != 0 || units != 37 || !anchor.Equal(originalAnchor) || awards != 0 || energyEntries != 0 || operationCount != 0 || markerCount != 0 {
		t.Fatalf("late rollback xp/version/gold/units/awards/energy/ops/marker=%d/%d/%d/%d/%d/%d/%d/%d", xp, version, gold, units, awards, energyEntries, operationCount, markerCount)
	}
	if _, err := db.conn.Exec(ctx, "ALTER TABLE economy_cutovers DROP CONSTRAINT cutover_test_late_failure"); err != nil {
		t.Fatal(err)
	}
	actual := decodeCutoverJSON(t, runCutoverFile(t, ctx, db, "activate_early_progress.sql", true))
	var report cutoverReport
	if err := json.Unmarshal(actual, &report); err != nil || report.PromotedProfiles != 1 || report.GoldDelta != 25 || len(report.ProfileProofs) != 1 {
		t.Fatalf("retry after rollback report=%+v/%v", report, err)
	}
}

func assertCutoverBlocked(t *testing.T, ctx context.Context, db *gearDatabase, condition string) {
	t.Helper()
	output := runCutoverFile(t, ctx, db, "activate_early_progress.sql", false)
	reason := map[string]string{
		"live owner":                   "stopped game owner",
		"running":                      "no running match or active preparation",
		"active preparation":           "no running match or active preparation",
		"reserved energy":              "no reserved energy",
		"active assignment":            "no active bot assignment",
		"same cutover rerun":           "already applied",
		"forced marker insert failure": "cutover_test_late_failure",
	}[condition]
	if reason == "" || !strings.Contains(output, reason) {
		t.Fatalf("%s failed for a different reason: %s", condition, output)
	}
	var marker int64
	if err := db.conn.QueryRow(ctx, "SELECT count(*) FROM economy_cutovers WHERE id='content-05'").Scan(&marker); err != nil {
		t.Fatal(err)
	}
	if marker != 0 && condition != "same cutover rerun" {
		t.Fatalf("%s partially activated marker=%d", condition, marker)
	}
}

func runCutoverFile(t *testing.T, ctx context.Context, db *gearDatabase, name string, success bool) string {
	t.Helper()
	psql := os.Getenv("PSQL_BIN")
	if psql == "" {
		psql = "psql"
	}
	path := filepath.Join(gearServerRoot(t), "db", name)
	command := exec.CommandContext(ctx, psql, "-X", "-A", "-t", "-v", "ON_ERROR_STOP=1", "-f", path, db.url)
	output, err := command.CombinedOutput()
	redacted := strings.ReplaceAll(string(output), db.url, "[OWNED_DB]")
	if success && err != nil || !success && err == nil {
		t.Fatalf("%s success=%v err=%v output=%s", name, success, err, redacted)
	}
	return redacted
}

func decodeCutoverJSON(t *testing.T, output string) []byte {
	t.Helper()
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "{") && json.Valid([]byte(line)) {
			return []byte(line)
		}
	}
	t.Fatalf("cutover SQL did not return JSON: %s", output)
	return nil
}
