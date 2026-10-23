//go:build integration

package room

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	application "github.com/Stasyamba/BombersOpensource/server/internal/app"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/google/uuid"
)

type shopProfileView struct {
	Selected       *string `json:"selected_item_code"`
	Version        string  `json:"version"`
	Gold           int64   `json:"gold"`
	Intro          int     `json:"shop_intro_state"`
	Offer          int     `json:"shop_offer_state"`
	Eligible       bool    `json:"shop_intro_eligible"`
	QuickCompleted int     `json:"quick_matches_completed"`
	Controls       *string `json:"controls_intro_ack"`
	Items          []struct {
		Code string `json:"code"`
		Uses int    `json:"uses"`
	} `json:"owned_items"`
}

func shopPost(t *testing.T, runtime *runtimeFixture, cookie *http.Cookie, path string, body any, want int) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(string(raw)))
	request.AddCookie(cookie)
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	runtime.Handler().ServeHTTP(response, request)
	if response.Code != want {
		t.Fatalf("POST %s =%d want%d: %s", path, response.Code, want, response.Body.String())
	}
	return response
}
func shopState(t *testing.T, runtime *runtimeFixture, cookie *http.Cookie) shopProfileView {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	request.AddCookie(cookie)
	response := httptest.NewRecorder()
	runtime.Handler().ServeHTTP(response, request)
	if response.Code != 200 {
		t.Fatalf("state%d:%s", response.Code, response.Body.String())
	}
	var value struct {
		Profile shopProfileView `json:"profile"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &value); err != nil {
		t.Fatal(err)
	}
	return value.Profile
}
func TestSingleItemChoiceRetryReadyFreezeAndOwnedCapacity(t *testing.T) {
	ctx, db, runtime := resultsApp(t)
	owner := resultsLogin(t, runtime, "Single Item Owner")
	if initial := shopState(t, runtime, owner.cookie); initial.Selected != nil {
		t.Fatal("new profile must explicitly choose an item")
	}
	if _, err := db.conn.Exec(ctx, `WITH p AS(UPDATE profiles SET version=version+1 WHERE id=$1 RETURNING id) UPDATE wallets SET balance=10000 FROM p WHERE profile_id=p.id AND currency='gold'`, owner.id); err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct {
		code   string
		prices []int
	}{{"dynamite", []int{25, 500, 2500}}, {"smoke", []int{30, 500, 2500}}} {
		for _, price := range item.prices {
			shopPost(t, runtime, owner.cookie, "/api/purchase", map[string]any{"operation_id": uuid.NewString(), "kind": "item", "code": item.code, "expected_price_gold": price}, 200)
		}
	}
	before := shopState(t, runtime, owner.cookie)
	if before.Selected != nil || len(before.Items) != 2 {
		t.Fatalf("purchase must preserve stock without equipping: %+v", before)
	}
	shopPost(t, runtime, owner.cookie, "/api/item-selection", map[string]any{"operation_id": uuid.NewString(), "item_code": "mine"}, 409)
	shopPost(t, runtime, owner.cookie, "/api/item-selection", map[string]any{"operation_id": uuid.NewString(), "item_code": "not-an-item"}, 400)
	operation := uuid.NewString()
	choose := map[string]any{"operation_id": operation, "item_code": "dynamite"}
	shopPost(t, runtime, owner.cookie, "/api/item-selection", choose, 200)
	selected := shopState(t, runtime, owner.cookie)
	// Ignore the original response, then resolve the same intent. Neither a lost
	// response nor a later Ready may turn a retry into a new selection/write.
	shopPost(t, runtime, owner.cookie, "/api/item-selection", choose, 200)
	if repeated := shopState(t, runtime, owner.cookie); repeated.Version != selected.Version || repeated.Gold != before.Gold {
		t.Fatal("selection retry spent currency or advanced version")
	}
	shopPost(t, runtime, owner.cookie, "/api/item-selection", map[string]any{"operation_id": operation, "item_code": "smoke"}, 409)
	made := shopPost(t, runtime, owner.cookie, "/api/rooms/create", map[string]any{"location_code": "fields", "capacity": 2}, 200)
	var room struct {
		Room struct {
			ID string `json:"id"`
		} `json:"room"`
	}
	if err := json.Unmarshal(made.Body.Bytes(), &room); err != nil {
		t.Fatal(err)
	}
	shopPost(t, runtime, owner.cookie, "/api/ready", map[string]any{}, 200)
	var raw []byte
	var matchID string
	if err := db.conn.QueryRow(ctx, `SELECT mp.match_id,mp.loadout_snapshot FROM match_participants mp JOIN matches m ON m.id=mp.match_id WHERE mp.profile_id=$1 AND mp.state='ready' AND m.state='preparing'`, owner.id).Scan(&matchID, &raw); err != nil {
		t.Fatal(err)
	}
	var frozen struct {
		Format   string  `json:"format"`
		Selected *string `json:"selected_item_code"`
		Items    []struct {
			Code string `json:"code"`
			Uses int    `json:"uses"`
		} `json:"owned_items"`
	}
	if err := json.Unmarshal(raw, &frozen); err != nil {
		t.Fatal(err)
	}
	if frozen.Format != "playable-v2" || frozen.Selected == nil || *frozen.Selected != "dynamite" || len(frozen.Items) != 1 || frozen.Items[0].Code != "dynamite" || frozen.Items[0].Uses != 3 {
		t.Fatalf("freeze=%s", raw)
	}
	shopPost(t, runtime, owner.cookie, "/api/item-selection", choose, 200)
	shopPost(t, runtime, owner.cookie, "/api/item-selection", map[string]any{"operation_id": uuid.NewString(), "item_code": "smoke"}, 409)
	shopPost(t, runtime, owner.cookie, "/api/purchase", map[string]any{"operation_id": uuid.NewString(), "kind": "item", "code": "mine", "expected_price_gold": 40}, 200)
	shopPost(t, runtime, owner.cookie, "/api/ready", map[string]any{}, 200)
	var repeated []byte
	if err := db.conn.QueryRow(ctx, `SELECT loadout_snapshot FROM match_participants WHERE match_id=$1 AND profile_id=$2`, matchID, owner.id).Scan(&repeated); err != nil {
		t.Fatal(err)
	}
	if string(raw) != string(repeated) {
		t.Fatal("repeat/purchase changed frozen loadout")
	}
	permanent := shopState(t, runtime, owner.cookie)
	if len(permanent.Items) != 3 || permanent.Selected == nil || *permanent.Selected != "dynamite" {
		t.Fatalf("other permanent purchases lost: %+v", permanent)
	}
	shopPost(t, runtime, owner.cookie, "/api/rooms/leave", map[string]any{"room_id": room.Room.ID, "match_id": matchID}, 200)
	shopPost(t, runtime, owner.cookie, "/api/item-selection", map[string]any{"operation_id": uuid.NewString(), "item_code": nil}, 200)
	if cleared := shopState(t, runtime, owner.cookie); cleared.Selected != nil || len(cleared.Items) != 3 {
		t.Fatal("none discarded purchases or did not persist")
	}
}

func seedShopCompletion(t *testing.T, ctx context.Context, db *gearDatabase, profileID, release, kind, outcome string) {
	t.Helper()
	_, err := db.conn.Exec(ctx, `WITH m AS(INSERT INTO matches(id,room_id,owner_generation,content_release_id,map_code,random_seed,state,started_at,ended_at,room_kind)
 VALUES(gen_random_uuid(),gen_random_uuid(),1,$2,'fields-1',decode(repeat('00',32),'hex'),'finished',now()-interval '2 minutes',now()-interval '1 minute',$3) RETURNING id)
 INSERT INTO match_participants(match_id,profile_id,slot,state,ready_revision,character_code,loadout_snapshot,entry_energy,outcome,place_from,place_to,awarded_xp)
 SELECT id,$1,0,'done',1,'joe','{}',3,$4,1,1,10 FROM m`, profileID, release, kind, outcome)
	if err != nil {
		t.Fatal(err)
	}
}
func TestShopEligibilityNormalQuickFriendMetadataAndNegativeSourcePlan(t *testing.T) {
	ctx, db, runtime := resultsApp(t)
	owner := resultsLogin(t, runtime, "Shop Fifth Owner")
	other := resultsLogin(t, runtime, "Shop Other Owner")
	// Deliberate synthetic legacy history, not five naturally played worlds.
	// Unknown-source ordinary rows are the adversarial case the new partial
	// outcome index alone cannot exclude.
	if _, err := db.conn.Exec(ctx, `WITH m AS(INSERT INTO matches(id,room_id,owner_generation,content_release_id,map_code,random_seed,state,started_at,ended_at,room_kind)
 SELECT gen_random_uuid(),gen_random_uuid(),1,$2,'fields-1',decode(repeat('00',32),'hex'),'finished',now()-interval '2 minutes',now()-interval '1 minute','unknown' FROM generate_series(1,100000) RETURNING id)
 INSERT INTO match_participants(match_id,profile_id,slot,state,ready_revision,character_code,loadout_snapshot,entry_energy,outcome,place_from,place_to,awarded_xp)
 SELECT id,$1,0,'done',1,'joe','{}',3,'ordinary',1,1,10 FROM m`, owner.id, runtime.release.ID()); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		kind := "quick"
		if i%2 == 1 {
			kind = "friend"
		}
		seedShopCompletion(t, ctx, db, owner.id, runtime.release.ID(), kind, "ordinary")
	}
	for i := 0; i < 5; i++ {
		seedShopCompletion(t, ctx, db, other.id, runtime.release.ID(), "quick", "ordinary")
	}
	if _, err := db.conn.Exec(ctx, "ANALYZE matches; ANALYZE match_participants"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.conn.Exec(ctx, `UPDATE profiles SET version=version+1 WHERE id=$1`, owner.id); err != nil {
		t.Fatal(err)
	}
	const eligibilitySQL = `SELECT COUNT(*)=5 FROM (SELECT mp.match_id FROM match_participants mp JOIN matches m ON m.id=mp.match_id WHERE mp.profile_id=$1 AND mp.state='done' AND mp.outcome IN ('ordinary','simultaneous_final_defeat') AND m.state='finished' AND m.room_kind IN ('quick','friend') LIMIT 5) completed`
	var plan json.RawMessage
	if err := db.conn.QueryRow(ctx, "EXPLAIN(ANALYZE,BUFFERS,FORMAT JSON) "+eligibilitySQL, owner.id).Scan(&plan); err != nil {
		t.Fatal(err)
	}
	t.Logf("unknown-source100000 EXPLAIN: %s", plan)
	var document []struct {
		Plan map[string]any `json:"Plan"`
	}
	if err := json.Unmarshal(plan, &document); err != nil {
		t.Fatal(err)
	}
	var inspect func(map[string]any)
	inspect = func(node map[string]any) {
		for _, key := range []string{"Actual Loops", "Rows Removed by Filter"} {
			if n, ok := node[key].(float64); ok && n >= 1000 {
				t.Errorf("negative-source history scan is not bounded: %s=%v node=%s", key, n, node["Node Type"])
			}
		}
		if children, ok := node["Plans"].([]any); ok {
			for _, child := range children {
				inspect(child.(map[string]any))
			}
		}
	}
	inspect(document[0].Plan)
	first := shopState(t, runtime, owner.cookie)
	if first.Eligible || first.QuickCompleted != 0 {
		t.Fatalf("unknown source counted or counter reused: %+v", first)
	}
	seedShopCompletion(t, ctx, db, owner.id, runtime.release.ID(), "friend", "simultaneous_final_defeat")
	if _, err := db.conn.Exec(ctx, `UPDATE profiles SET version=version+1 WHERE id=$1`, owner.id); err != nil {
		t.Fatal(err)
	}
	eligible := shopState(t, runtime, owner.cookie)
	if !eligible.Eligible || eligible.QuickCompleted != 0 {
		t.Fatalf("fifth friend did not qualify independently: %+v", eligible)
	}
	for _, step := range []struct {
		phase string
		state int
	}{{"intro", 1}, {"intro", 2}, {"intro", 1}, {"offer", 1}, {"offer", 2}, {"offer", 1}} {
		shopPost(t, runtime, owner.cookie, "/api/profile/shop-onboarding", map[string]any{"phase": step.phase, "state": step.state}, 200)
	}
	saved := shopState(t, runtime, owner.cookie)
	if saved.Intro != 2 || saved.Offer != 2 || saved.Version != eligible.Version || saved.Gold != eligible.Gold || saved.Controls != nil {
		t.Fatalf("shop metadata regressed or changed economics/controls: %+v", saved)
	}
	// The body is capped5, but the asserted plan above, not LIMIT alone, proves
	// the existing room-kind index excludes this large negative source history.
}

func TestSingleItemUnavailableOwnershipOrCatalogFreezesExplicitNone(t *testing.T) {
	for _, code := range []string{"dynamite", "retired-item"} {
		t.Run(code, func(t *testing.T) {
			ctx, db, runtime := resultsApp(t)
			owner := resultsLogin(t, runtime, "Unavailable Item")
			if code == "retired-item" {
				if _, err := db.conn.Exec(ctx, `INSERT INTO catalog_entities(code,kind) VALUES($1,'item');`, code); err != nil {
					t.Fatal(err)
				}
				if _, err := db.conn.Exec(ctx, `INSERT INTO profile_items(profile_id,item_code,owned_uses) VALUES($1,$2,3)`, owner.id, code); err != nil {
					t.Fatal(err)
				}
			}
			// Represents a previously saved choice whose entitlement/catalog disappeared.
			if _, err := db.conn.Exec(ctx, `UPDATE profiles SET selected_item_code=$2,version=version+1 WHERE id=$1`, owner.id, code); err != nil {
				t.Fatal(err)
			}
			shopPost(t, runtime, owner.cookie, "/api/rooms/create", map[string]any{"location_code": "fields", "capacity": 2}, 200)
			shopPost(t, runtime, owner.cookie, "/api/ready", map[string]any{}, 200)
			var raw []byte
			if err := db.conn.QueryRow(ctx, `SELECT loadout_snapshot FROM match_participants WHERE profile_id=$1 AND state='ready'`, owner.id).Scan(&raw); err != nil {
				t.Fatal(err)
			}
			var value map[string]json.RawMessage
			if err := json.Unmarshal(raw, &value); err != nil {
				t.Fatal(err)
			}
			if selected, found := value["selected_item_code"]; !found || string(selected) != "null" {
				t.Fatalf("not explicit none: %s", raw)
			}
			var items []any
			if err := json.Unmarshal(value["owned_items"], &items); err != nil || len(items) != 0 {
				t.Fatalf("unavailable choice substituted another item: %s", raw)
			}
		})
	}
}

func TestSingleItemSelectionReadyConcurrentOrdering(t *testing.T) {
	ctx, db, runtime := resultsApp(t)
	owner := resultsLogin(t, runtime, "Selection Ordering")
	if _, err := db.conn.Exec(ctx, `INSERT INTO profile_items(profile_id,item_code,owned_uses) VALUES($1,'dynamite',5),($1,'smoke',3)`, owner.id); err != nil {
		t.Fatal(err)
	}
	shopPost(t, runtime, owner.cookie, "/api/item-selection", map[string]any{"operation_id": uuid.NewString(), "item_code": "dynamite"}, 200)
	shopPost(t, runtime, owner.cookie, "/api/rooms/create", map[string]any{"location_code": "fields", "capacity": 2}, 200)
	type answer struct {
		kind   string
		status int
		body   string
	}
	answers := make(chan answer, 2)
	for _, kind := range []string{"choice", "ready"} {
		go func(kind string) {
			path, body := "/api/ready", `{}`
			if kind == "choice" {
				path = "/api/item-selection"
				raw, _ := json.Marshal(map[string]any{"operation_id": uuid.NewString(), "item_code": "smoke"})
				body = string(raw)
			}
			request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
			request.AddCookie(owner.cookie)
			response := httptest.NewRecorder()
			runtime.Handler().ServeHTTP(response, request)
			answers <- answer{kind, response.Code, response.Body.String()}
		}(kind)
	}
	statuses := map[string]int{}
	for range 2 {
		reply := <-answers
		statuses[reply.kind] = reply.status
		if reply.status != 200 && reply.status != 409 && reply.status != 503 {
			t.Fatalf("unexpected concurrent %s:%d %s", reply.kind, reply.status, reply.body)
		}
	}
	if statuses["ready"] != 200 {
		shopPost(t, runtime, owner.cookie, "/api/ready", map[string]any{}, 200)
	}
	var selected *string
	var count int
	if err := db.conn.QueryRow(ctx, `SELECT loadout_snapshot->>'selected_item_code',jsonb_array_length(loadout_snapshot->'owned_items') FROM match_participants WHERE profile_id=$1 AND state='ready'`, owner.id).Scan(&selected, &count); err != nil {
		t.Fatal(err)
	}
	expected := "dynamite"
	if statuses["choice"] == 200 {
		expected = "smoke"
	}
	if selected == nil || *selected != expected || count != 1 {
		t.Fatalf("statuses=%v frozen=%v types=%d expected=%s", statuses, selected, count, expected)
	}
}

func TestSingleItemRestartPreservesChoiceMetadataAndStockAfterPrestartRecovery(t *testing.T) {
	ctx, db, runtime := resultsApp(t)
	owner := resultsLogin(t, runtime, "Single Item Restart")
	if _, err := db.conn.Exec(ctx, `WITH p AS(UPDATE profiles SET selected_item_code='smoke',shop_intro_state=2,shop_offer_state=1,version=version+1 WHERE id=$1 RETURNING id) INSERT INTO profile_items(profile_id,item_code,owned_uses) SELECT id,'smoke',3 FROM p UNION ALL SELECT id,'dynamite',5 FROM p`, owner.id); err != nil {
		t.Fatal(err)
	}
	shopPost(t, runtime, owner.cookie, "/api/rooms/create", map[string]any{"location_code": "fields", "capacity": 2}, 200)
	shopPost(t, runtime, owner.cookie, "/api/ready", map[string]any{}, 200)
	var frozenBefore string
	if err := db.conn.QueryRow(ctx, `SELECT loadout_snapshot::text FROM match_participants WHERE profile_id=$1 AND state='ready'`, owner.id).Scan(&frozenBefore); err != nil {
		t.Fatal(err)
	}
	runtime.Close()
	next, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	login, err := next.sessions.Login(ctx, session.LoginRequest{Nickname: "Single Item Restart"})
	if err != nil {
		t.Fatal(err)
	}
	p := login.Profile
	if p.SelectedItemCode != "smoke" || len(p.OwnedItems) != 2 || p.ShopIntroState != 2 || p.ShopOfferState != 1 || p.Energy.ReservedUses != 0 || p.Energy.Units != 40 {
		t.Fatalf("recovery lost choice/stock/metadata/refund: %+v", p)
	}
	var frozenAfter string
	if err = db.conn.QueryRow(ctx, `SELECT loadout_snapshot::text FROM match_participants WHERE profile_id=$1`, owner.id).Scan(&frozenAfter); err != nil {
		t.Fatal(err)
	}
	if frozenAfter != frozenBefore {
		t.Fatal("restart rewrote frozen loadout")
	}
	if _, err = next.CreateRoom(ctx, login.Token, application.CreateRoomCommand{LocationCode: "fields", Capacity: 2}); err != nil {
		t.Fatal(err)
	}
	if err = next.ReadyProfile(ctx, login.Token); err != nil {
		t.Fatal(err)
	}
	var raw []byte
	if err = db.conn.QueryRow(ctx, `SELECT loadout_snapshot FROM match_participants WHERE profile_id=$1 AND state='ready'`, owner.id).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var freeze struct {
		Selected string `json:"selected_item_code"`
		Items    []struct {
			Code string `json:"code"`
			Uses int    `json:"uses"`
		} `json:"owned_items"`
	}
	if json.Unmarshal(raw, &freeze) != nil || freeze.Selected != "smoke" || len(freeze.Items) != 1 || freeze.Items[0].Code != "smoke" || freeze.Items[0].Uses != 3 {
		t.Fatalf("new entry after recovery did not freeze one restored capacity: %s", raw)
	}
}
