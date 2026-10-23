//go:build integration

package room

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/Stasyamba/BombersOpensource/server/internal/botpool"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/offline"
)

func TestIntegrationNamedPoolActivationLifecycle(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	app, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	human, err := app.sessions.Login(ctx, session.LoginRequest{Nickname: "Preserved Human"})
	if err != nil {
		t.Fatal(err)
	}
	old, err := app.sessions.ProvisionBots(ctx, 24)
	if err != nil {
		t.Fatal(err)
	}
	before, err := offline.Inspect(ctx, db.conn)
	if err != nil {
		t.Fatal(err)
	}
	req := offline.Request{Interval: 180, ExpectedRevision: before.Revision, Retire: true, ExpectedSlotSHA: before.SlotSHA}
	if _, err = offline.Apply(ctx, db.conn, req); err == nil {
		t.Fatal("live owner allowed activation")
	}
	app.Close()
	// A fractional old interval and all completed intervals must survive the
	// policy change; the exact T is the committed policy.changed_at.
	var anchor time.Time
	if err = db.conn.QueryRow(ctx, "UPDATE profile_energy SET units=35,regen_anchor_at=clock_timestamp()-interval '90 seconds' WHERE profile_id=$1 RETURNING regen_anchor_at", human.Profile.ID).Scan(&anchor); err != nil {
		t.Fatal(err)
	}
	var economy string
	humanEconomy := `SELECT md5(row(p.experience,p.level,p.selected_character_code,(SELECT jsonb_agg(row(w.currency,w.balance) ORDER BY w.currency) FROM wallets w WHERE w.profile_id=p.id),(SELECT jsonb_agg(row(i.item_code,i.owned_uses) ORDER BY i.item_code) FROM profile_items i WHERE i.profile_id=p.id))::text) FROM profiles p WHERE p.id=$1`
	if err = db.conn.QueryRow(ctx, humanEconomy, human.Profile.ID).Scan(&economy); err != nil {
		t.Fatal(err)
	}
	first, err := offline.Apply(ctx, db.conn, req)
	if err != nil {
		t.Fatal(err)
	}
	if first.Noop || first.Revision != 1 || !first.RetiredNow || !first.EnergyChanged {
		t.Fatalf("receipt %+v", first)
	}
	replay, err := offline.Apply(ctx, db.conn, req)
	if err != nil || !replay.Noop {
		t.Fatalf("exact commit retry %+v %v", replay, err)
	}
	var oldActive int
	if err = db.conn.QueryRow(ctx, "SELECT count(*) FROM profiles WHERE id=ANY($1::uuid[]) AND bot_slot IS NOT NULL", []string{old[0].ID, old[23].ID}).Scan(&oldActive); err != nil || oldActive != 0 {
		t.Fatalf("old reserve active %d %v", oldActive, err)
	}
	var units int64
	var gotAnchor, at time.Time
	if err = db.conn.QueryRow(ctx, "SELECT e.units,e.regen_anchor_at,p.changed_at FROM profile_energy e CROSS JOIN energy_policy p WHERE e.profile_id=$1", human.Profile.ID).Scan(&units, &gotAnchor, &at); err != nil {
		t.Fatal(err)
	}
	elapsed := at.Sub(anchor).Microseconds()
	earned := elapsed / 60_000_000
	wantAnchor := at.Add(-time.Duration((elapsed%60_000_000)*180/60) * time.Microsecond)
	if units != 35+earned || !gotAnchor.Equal(wantAnchor) {
		t.Fatalf("fraction lost: units%d anchor%s want%d/%s", units, gotAnchor, 35+earned, wantAnchor)
	}
	var after string
	if err = db.conn.QueryRow(ctx, humanEconomy, human.Profile.ID).Scan(&after); err != nil || after != economy {
		t.Fatalf("human economy changed %v", err)
	}
	// Reverse must fail until all306 slots exist; otherwise exact195b could
	// reclaim a missing early slot from archived legacy profiles.
	if _, err = offline.Apply(ctx, db.conn, offline.Request{Interval: 60, ExpectedRevision: 1}); err == nil {
		t.Fatal("reverse before full bootstrap")
	}
	app, err = newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	// Simulate interrupted bootstrap: an existing early manifest profile with
	// a normal, already-consumed starter is reused, not granted again.
	entries, _ := botpool.Load()
	partial, err := app.sessions.ProvisionNamedBots(ctx, app.release.Manifest().Levels)
	if err != nil {
		t.Fatal(err)
	}
	if len(partial) != 306 {
		t.Fatal(len(partial))
	}
	if _, err = db.conn.Exec(ctx, "UPDATE wallets SET balance=17 WHERE profile_id=$1 AND currency='gold'", partial[0].ID); err != nil {
		t.Fatal(err)
	}
	again, err := app.sessions.ProvisionNamedBots(ctx, app.release.Manifest().Levels)
	if err != nil {
		t.Fatal(err)
	}
	for i, p := range again {
		level := int16(1)
		if i >= 300 {
			level = 4
		}
		if p.ID != partial[i].ID || p.Nickname.Display != entries[i].Name || p.Level != level {
			t.Fatalf("slot%d: %+v", i+1, p)
		}
	}
	if again[0].Wallets.Gold != 17 {
		t.Fatal("starter repeated")
	}
	app.Close()
	reversed, err := offline.Apply(ctx, db.conn, offline.Request{Interval: 60, ExpectedRevision: 1})
	if err != nil || reversed.Revision != 2 {
		t.Fatalf("reverse %+v %v", reversed, err)
	}
	if _, err = offline.Apply(ctx, db.conn, req); err == nil {
		t.Fatal("stale forward re-applied after reverse")
	}
	forward, err := offline.Apply(ctx, db.conn, offline.Request{Interval: 180, ExpectedRevision: 2, Retire: true, ExpectedSlotSHA: before.SlotSHA})
	if err != nil || forward.Revision != 3 || forward.RetiredNow {
		t.Fatalf("second forward %+v %v", forward, err)
	}
	final, err := offline.Inspect(ctx, db.conn)
	if err != nil || final.Slots != 306 {
		t.Fatalf("final %+v %v", final, err)
	}
}

func TestIntegrationNamedPoolActivationCollisionAndIdleRollback(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	app, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	human, err := app.sessions.Login(ctx, session.LoginRequest{Nickname: "ПУКСРЕНЬК"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = app.sessions.ProvisionBots(ctx, 24); err != nil {
		t.Fatal(err)
	}
	app.Close()
	s, err := offline.Inspect(ctx, db.conn)
	if err != nil {
		t.Fatal(err)
	}
	r := offline.Request{Interval: 180, ExpectedRevision: 0, Retire: true, ExpectedSlotSHA: s.SlotSHA}
	if _, err = offline.Apply(ctx, db.conn, r); err == nil {
		t.Fatal("human manifest collision accepted")
	}
	current, _ := offline.Inspect(ctx, db.conn)
	if current.Interval != 60 || current.Slots != 24 || current.Retired {
		t.Fatalf("partial activation %+v", current)
	}
	var isBot bool
	if err = db.conn.QueryRow(ctx, "SELECT is_bot FROM profiles WHERE id=$1", human.Profile.ID).Scan(&isBot); err != nil || isBot {
		t.Fatal("human account captured", err)
	}
	// Independent energy transition also refuses a reserve and rolls back.
	if _, err = db.conn.Exec(ctx, "UPDATE profile_energy SET reserved_units=3 WHERE profile_id=$1", human.Profile.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = offline.Apply(ctx, db.conn, offline.Request{Interval: 180, ExpectedRevision: 0}); err == nil {
		t.Fatal("reserved energy ignored")
	}
	if errors.Is(err, offline.ErrUnknownCommit) {
		t.Fatal("guard rejection reported as commit")
	}
}
