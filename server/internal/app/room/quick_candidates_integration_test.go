//go:build integration

package room

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app/matchmaking"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/Stasyamba/BombersOpensource/server/internal/botcontrol"
	"github.com/Stasyamba/BombersOpensource/server/internal/botpool"
	"github.com/Stasyamba/BombersOpensource/server/internal/identity/nickname"
	profile "github.com/Stasyamba/BombersOpensource/server/internal/profile"
	"github.com/google/uuid"
)

func TestIntegrationQuickBatch306LevelThreeStartsWithinLobbyDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	runtime, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	// Seed only isolated fixture setup in one transaction. Testing 306 separate
	// account-creation commits would measure fsync, not the Quick request path.
	entries, err := botpool.Load()
	if err != nil || len(entries) != 306 {
		t.Fatal("canonical named pool must contain306 slots")
	}
	var ids, displays, keys []string
	var levels []int16
	var experience []int64
	var slots []int32
	bots := make([]profile.Snapshot, 0, len(entries))
	for _, entry := range entries {
		name, err := nickname.Normalize(entry.Name)
		if err != nil {
			t.Fatal(err)
		}
		id := uuid.NewString()
		var xp int64
		for _, level := range runtime.release.Manifest().Levels {
			if level.Number == entry.Level {
				xp = int64(level.RequiredXP)
			}
		}
		ids, displays, keys = append(ids, id), append(displays, name.Display), append(keys, name.Key)
		levels, experience, slots = append(levels, int16(entry.Level)), append(experience, xp), append(slots, int32(entry.Slot))
		bots = append(bots, profile.Snapshot{ID: id, IsBot: true, Level: int16(entry.Level)})
	}
	tx, err := db.conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	if _, err := tx.Exec(ctx, `INSERT INTO profiles(id,nickname_display,nickname_key,selected_character_code,experience,level,version,created_at,updated_at,is_bot,bot_slot)
 SELECT id,display,key,'joe',xp,level,1,now(),now(),true,slot FROM unnest($1::uuid[],$2::text[],$3::text[],$4::bigint[],$5::smallint[],$6::integer[]) AS fixture(id,display,key,xp,level,slot)`, ids, displays, keys, experience, levels, slots); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		`INSERT INTO operations(id,operation_key,kind,request_hash,result,created_at) VALUES(gen_random_uuid(),'fixture.quick-candidates','fixture.seed',decode(repeat('00',32),'hex'),'{}',now())`,
		`INSERT INTO profile_characters(profile_id,character_code,acquired_operation_id,acquired_at) SELECT id,'joe',(SELECT id FROM operations WHERE operation_key='fixture.quick-candidates'),now() FROM profiles WHERE is_bot`,
		`INSERT INTO wallets(profile_id,currency,balance) SELECT id,currency,0 FROM profiles CROSS JOIN (VALUES('gold'),('crystal')) AS c(currency) WHERE is_bot`,
		`INSERT INTO profile_energy(profile_id,units,reserved_units,regen_anchor_at) SELECT id,40,0,NULL FROM profiles WHERE is_bot`,
	} {
		if _, err := tx.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	human, err := runtime.sessions.Login(ctx, session.LoginRequest{Nickname: "Batch Level Three"})
	if err != nil {
		t.Fatal(err)
	}
	// Isolated fixture matches the affected account's selection inputs:
	// level3, gear20, 24 ordinary games/10 wins, fourteen quick starts, energy40.
	fixture := human.Profile
	codes := []string{"dynamite", "mine", "smoke", "chameleon", "small-medkit", "medium-medkit"}
	found := false
	for pattern := 0; pattern < 729 && !found; pattern++ {
		value := pattern
		fixture.OwnedItems = nil
		for _, code := range codes {
			fixture.OwnedItems = append(fixture.OwnedItems, profile.OwnedItem{Code: code, OwnedUses: int64(value % 3)})
			value /= 3
		}
		found = matchmaking.Estimate(fixture, matchmaking.Record{}, runtime.release.Manifest()).Gear == 20
	}
	if !found {
		t.Fatal("catalog cannot construct the observed gear20 fixture")
	}
	for _, item := range fixture.OwnedItems {
		if _, err := db.conn.Exec(ctx, `INSERT INTO profile_items(profile_id,item_code,owned_uses) VALUES($1,$2,$3) ON CONFLICT(profile_id,item_code) DO UPDATE SET owned_uses=excluded.owned_uses`, human.Profile.ID, item.Code, item.OwnedUses); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.conn.Exec(ctx, `UPDATE profiles SET level=3,experience=200,version=version+1 WHERE id=$1`, human.Profile.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.conn.Exec(ctx, `WITH fixture AS (
 SELECT n,gen_random_uuid() AS id,gen_random_uuid() AS room FROM generate_series(1,24)n
), made AS (
 INSERT INTO matches(id,room_id,owner_generation,content_release_id,random_seed,state,map_code,started_at,ended_at,finish_reason,room_kind)
 SELECT id,room,$2,(SELECT id FROM content_releases LIMIT 1),decode('0000000000000001','hex'),'finished','fields-1',now()-interval '2 minutes',now()-interval '1 minute','world',CASE WHEN n<=14 THEN 'quick' ELSE 'friend' END FROM fixture RETURNING id
) INSERT INTO match_participants(match_id,profile_id,slot,state,ready_revision,entry_energy,awarded_xp,outcome,place_from,place_to)
 SELECT f.id,$1,0,'done',1,3,0,'ordinary',CASE WHEN f.n<=10 THEN 1 ELSE 2 END,CASE WHEN f.n<=10 THEN 1 ELSE 2 END FROM fixture f JOIN made USING(id)`, human.Profile.ID, runtime.owner.Snapshot().Generation); err != nil {
		t.Fatal(err)
	}
	dispatch := captureBotDispatcher{assignments: make(chan botcontrol.Assignment, 8)}
	runtime.mu.Lock()
	runtime.botProfiles, runtime.bots = bots, dispatch
	runtime.quickPolicy = matchmaking.Config{FirstBotDelay: 100 * time.Millisecond, NextBotInterval: 100 * time.Millisecond, FallbackWait: time.Second, MaximumLevelGap: 3}
	runtime.mu.Unlock()
	request := httptest.NewRequest(http.MethodPost, "/api/rooms/quick", strings.NewReader(`{"location_code":"fields","search_id":"`+uuid.NewString()+`"}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: "bombers_playable", Value: base64.RawURLEncoding.EncodeToString(human.Token)})
	response := httptest.NewRecorder()
	started := time.Now()
	runtime.Handler().ServeHTTP(response, request)
	elapsed := time.Since(started)
	if response.Code != http.StatusOK || elapsed >= 2*time.Second {
		t.Fatalf("real level3/306 POST status=%d elapsed=%v body=%s", response.Code, elapsed, response.Body.String())
	}
	t.Logf("real306 level3/gear20/history24: POST200 in %v", elapsed)
	var assignment botcontrol.Assignment
	select {
	case assignment = <-dispatch.assignments:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, err := runtime.AdmitBot(ctx, assignment.ID, assignment.Ticket); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		state, err := runtime.LobbyState(ctx, human.Token)
		if err == nil && state.Phase == "playing" {
			var available int64
			if err := db.conn.QueryRow(ctx, "SELECT units-reserved_units FROM profile_energy WHERE profile_id=$1", human.Profile.ID).Scan(&available); err != nil || available != 37 {
				t.Fatalf("ordinary entry debit changed: available=%d err=%v", available, err)
			}
			encoded, _ := json.Marshal(state.QuickSearch)
			t.Logf("ordinary game reached playing; quick state=%s", encoded)
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("level3/306 confirmed search did not reach an ordinary playing match")
}
