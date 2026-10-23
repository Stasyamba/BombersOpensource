//go:build integration

package room

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	application "github.com/Stasyamba/BombersOpensource/server/internal/app"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/match"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	"github.com/Stasyamba/BombersOpensource/server/internal/progression"
	resultstore "github.com/Stasyamba/BombersOpensource/server/internal/storage/result"
	"github.com/google/uuid"
)

func TestIntegrationMultiLocation_CatalogRoomQuickAndDurableArena(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	root := "../../../.."
	app, err := newRuntimeFixture(ctx, db.url, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	call := func(method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		response := httptest.NewRecorder()
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		if cookie != nil {
			request.AddCookie(cookie)
		}
		app.Handler().ServeHTTP(response, request)
		return response
	}
	catalogResponse := call(http.MethodGet, "/api/catalog", "", nil)
	if catalogResponse.Code != http.StatusOK {
		t.Fatalf("catalog=%d %s", catalogResponse.Code, catalogResponse.Body.String())
	}
	var catalogView struct {
		Locations []catalog.Location `json:"locations"`
		Maps      []catalog.Arena    `json:"maps"`
	}
	if err := json.Unmarshal(catalogResponse.Body.Bytes(), &catalogView); err != nil {
		t.Fatal(err)
	}
	if len(catalogView.Locations) != 2 || catalogView.Locations[0].RequiredLevel != 1 || catalogView.Locations[1].Code != "castle" || catalogView.Locations[1].RequiredLevel != 4 || len(catalogView.Maps) != 4 {
		t.Fatalf("catalog locations/maps=%+v/%+v", catalogView.Locations, catalogView.Maps)
	}
	login := func(nick string) *http.Cookie {
		response := call(http.MethodPost, "/api/login", fmt.Sprintf(`{"nickname":%q}`, nick), nil)
		if response.Code != http.StatusOK {
			t.Fatalf("login %s=%d %s", nick, response.Code, response.Body.String())
		}
		return response.Result().Cookies()[0]
	}
	first, second, quickCastle, quickFields := login("Castle First"), login("Castle Second"), login("Castle Quick"), login("Fields Quick")
	for _, cookie := range []*http.Cookie{first, quickCastle} {
		if _, err := db.conn.Exec(ctx, "UPDATE profiles SET level=4,experience=300 WHERE id=$1", notificationProfileID(t, app, cookie)); err != nil {
			t.Fatal(err)
		}
	}
	for _, cookie := range []*http.Cookie{second, quickFields} {
		if _, err := db.conn.Exec(ctx, "UPDATE profiles SET level=3,experience=150 WHERE id=$1", notificationProfileID(t, app, cookie)); err != nil {
			t.Fatal(err)
		}
	}
	if denied := call(http.MethodPost, "/api/rooms/quick", `{"location_code":"unknown"}`, quickFields); denied.Code != http.StatusForbidden {
		t.Fatalf("root unknown quick location=%d %s", denied.Code, denied.Body.String())
	}
	contextAPI := "/c/contract-context-0001/api"
	contextLogin := call(http.MethodPost, contextAPI+"/login", `{"nickname":"Context Castle"}`, nil)
	if contextLogin.Code != http.StatusOK {
		t.Fatalf("context login=%d %s", contextLogin.Code, contextLogin.Body.String())
	}
	if denied := call(http.MethodPost, contextAPI+"/rooms/quick", `{"location_code":"unknown"}`, contextLogin.Result().Cookies()[0]); denied.Code != http.StatusForbidden {
		t.Fatalf("context unknown quick location=%d %s", denied.Code, denied.Body.String())
	}
	if denied := call(http.MethodPost, "/api/rooms/create", `{"title":"Denied","location_code":"castle","capacity":2}`, quickFields); denied.Code == http.StatusOK {
		t.Fatal("level-3 castle create accepted")
	}
	if denied := call(http.MethodPost, "/api/rooms/quick", fmt.Sprintf(`{"location_code":"castle","search_id":%q}`, uuid.NewString()), quickFields); denied.Code == http.StatusOK {
		t.Fatal("level-3 castle quick accepted")
	}
	created := call(http.MethodPost, "/api/rooms/create", `{"title":"Castle","location_code":"castle","private":false,"capacity":2}`, first)
	if created.Code != http.StatusOK {
		t.Fatalf("create=%d %s", created.Code, created.Body.String())
	}
	var roomView struct {
		Room struct {
			ID           string `json:"id"`
			LocationCode string `json:"location_code"`
			ArenaCode    string `json:"arena_code"`
		} `json:"room"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &roomView); err != nil {
		t.Fatal(err)
	}
	if roomView.Room.LocationCode != "castle" || roomView.Room.ArenaCode != "castle-1" {
		t.Fatalf("castle room=%+v", roomView.Room)
	}
	if wrong := call(http.MethodPost, "/api/arena", `{"arena_code":"fields-2"}`, first); wrong.Code == http.StatusOK {
		t.Fatal("cross-location arena accepted")
	}
	if selected := call(http.MethodPost, "/api/arena", `{"arena_code":"castle-2"}`, first); selected.Code != http.StatusOK {
		t.Fatalf("castle arena=%d %s", selected.Code, selected.Body.String())
	}
	if denied := call(http.MethodPost, "/api/rooms/join", fmt.Sprintf(`{"room_id":%q,"password":""}`, roomView.Room.ID), second); denied.Code == http.StatusOK {
		t.Fatal("level-3 castle join accepted")
	}
	if _, err := db.conn.Exec(ctx, "UPDATE profiles SET level=4,experience=300 WHERE id=$1", notificationProfileID(t, app, second)); err != nil {
		t.Fatal(err)
	}
	if joined := call(http.MethodPost, "/api/rooms/join", fmt.Sprintf(`{"room_id":%q,"password":""}`, roomView.Room.ID), second); joined.Code != http.StatusOK {
		t.Fatalf("join=%d %s", joined.Code, joined.Body.String())
	}
	for _, cookie := range []*http.Cookie{first, second} {
		if ready := call(http.MethodPost, "/api/ready", "", cookie); ready.Code != http.StatusOK {
			t.Fatalf("ready=%d %s", ready.Code, ready.Body.String())
		}
	}
	app.mu.Lock()
	attempt := app.attempts[roomView.Room.ID]
	revision := attempt.revision
	app.mu.Unlock()
	app.beginCountdown(roomView.Room.ID, revision)
	app.mu.Lock()
	attempt = app.attempts[roomView.Room.ID]
	if attempt.phase != "countdown" {
		app.mu.Unlock()
		t.Fatalf("phase=%s", attempt.phase)
	}
	countRevision, matchID := attempt.revision, attempt.matchID
	world, err := match.NewWorldOnMap(app.release, matchID, attempt.arenaCode, attempt.mapSeed, sortedReady(attempt.ready))
	profiles := sortedReady(attempt.ready)
	app.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	app.commitStart(roomView.Room.ID, countRevision, world, profiles)
	var storedMap string
	if err := db.conn.QueryRow(ctx, "SELECT map_code FROM matches WHERE id=$1", matchID).Scan(&storedMap); err != nil {
		t.Fatal(err)
	}
	if storedMap != "castle-2" {
		t.Fatalf("stored map=%q", storedMap)
	}
	state := call(http.MethodGet, "/api/state", "", first)
	if state.Code != http.StatusOK || !strings.Contains(state.Body.String(), `"arena_code":"castle-2"`) {
		t.Fatalf("restored state=%d %s", state.Code, state.Body.String())
	}

	searchID := uuid.NewString()
	if started := call(http.MethodPost, "/api/rooms/quick", fmt.Sprintf(`{"location_code":"castle","search_id":%q}`, searchID), quickCastle); started.Code != http.StatusOK {
		t.Fatalf("castle quick=%d %s", started.Code, started.Body.String())
	}
	if repeatedWrong := call(http.MethodPost, "/api/rooms/quick", fmt.Sprintf(`{"location_code":"fields","search_id":%q}`, searchID), quickCastle); repeatedWrong.Code == http.StatusOK {
		t.Fatal("same quick search ID changed location")
	}
	if started := call(http.MethodPost, "/api/rooms/quick", fmt.Sprintf(`{"location_code":"fields","search_id":%q}`, uuid.NewString()), quickFields); started.Code != http.StatusOK {
		t.Fatalf("fields quick=%d %s", started.Code, started.Body.String())
	}
	if len(app.rooms.QuickRooms("castle")) != 1 || len(app.rooms.QuickRooms("fields")) != 1 {
		t.Fatalf("quick pools castle/fields=%d/%d", len(app.rooms.QuickRooms("castle")), len(app.rooms.QuickRooms("fields")))
	}
}

func TestIntegrationCastleUnlocksAfterOrdinaryLevelFourResult(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	app, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	first, err := app.sessions.Login(ctx, session.LoginRequest{Nickname: "Progress Castle"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := app.sessions.Login(ctx, session.LoginRequest{Nickname: "Progress Other"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.conn.Exec(ctx, "UPDATE profiles SET level=3,experience=290 WHERE id=$1", first.Profile.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := app.CreateRoom(ctx, first.Token, application.CreateRoomCommand{LocationCode: "castle", Capacity: 2}); err == nil {
		t.Fatal("level-3 profile entered Castle")
	}
	matchID := uuid.NewString()
	now := time.Now().UTC()
	if _, err := db.conn.Exec(ctx, "INSERT INTO matches(id,room_id,owner_generation,content_release_id,map_code,random_seed,state,started_at,room_kind) VALUES($1,$2,$3,$4,'fields-1',$5,'running',$6,'friend')", matchID, uuid.NewString(), app.owner.Snapshot().Generation, app.release.ID(), make([]byte, 32), now); err != nil {
		t.Fatal(err)
	}
	for index, id := range []string{first.Profile.ID, second.Profile.ID} {
		if _, err := db.conn.Exec(ctx, "INSERT INTO match_participants(match_id,profile_id,slot,state,ready_revision,character_code,loadout_snapshot,entry_energy,awarded_xp) VALUES($1,$2,$3,'playing',1,'joe','{}',3,0)", matchID, id, index); err != nil {
			t.Fatal(err)
		}
	}
	firstProfile, err := app.readProfile(ctx, first.Profile.ID)
	if err != nil {
		t.Fatal(err)
	}
	secondProfile, err := app.readProfile(ctx, second.Profile.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = app.results.Finish(ctx, resultstore.FinishInput{OperationKey: "castle:progress:" + matchID, RequestHash: make([]byte, 32), ExpectedGeneration: app.owner.Snapshot().Generation, MatchID: matchID, FinishedAt: now.Add(time.Minute), FinishReason: "world", Participants: []resultstore.Participant{
		{ProfileID: first.Profile.ID, ExpectedProfileVersion: firstProfile.Version, ReadyRevision: 1, Outcome: progression.MatchOutcome{Kind: progression.Ordinary, From: 1, To: 1}},
		{ProfileID: second.Profile.ID, ExpectedProfileVersion: secondProfile.Version, ReadyRevision: 1, Outcome: progression.MatchOutcome{Kind: progression.Ordinary, From: 2, To: 2}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	updated, err := app.readProfile(ctx, first.Profile.ID)
	if err != nil || updated.Level != 4 || updated.Experience != 310 {
		t.Fatalf("ordinary result progression=%+v/%v", updated, err)
	}
	room, err := app.CreateRoom(ctx, first.Token, application.CreateRoomCommand{LocationCode: "castle", Capacity: 2})
	if err != nil || room.LocationCode != "castle" {
		t.Fatalf("Castle not unlocked after normal result=%+v/%v", room, err)
	}
}
