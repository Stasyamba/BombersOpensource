//go:build integration

package room

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app/match"
)

func TestIntegrationRooms_SeparateRoomsCommitSeparateMatches(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	app, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	h := app.Handler()
	call := func(method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if cookie != nil {
			r.AddCookie(cookie)
		}
		h.ServeHTTP(w, r)
		return w
	}
	login := func(_ string, nick string) *http.Cookie {
		w := call("POST", "/api/login", `{"nickname":"`+nick+`"}`, nil)
		if w.Code != 200 {
			t.Fatalf("login %s: %s", nick, w.Body.String())
		}
		return w.Result().Cookies()[0]
	}
	ca, cb, cc, cd := login("aaaaaaaaaaaa", "Room A"), login("bbbbbbbbbbbb", "Room B"), login("cccccccccccc", "Room C"), login("dddddddddddd", "Room D")
	create := func(cookie *http.Cookie, title string) string {
		w := call("POST", "/api/rooms/create", `{"title":"`+title+`","location_code":"fields","private":false,"capacity":2}`, cookie)
		if w.Code != 200 {
			t.Fatalf("create %s: %s", title, w.Body.String())
		}
		var out struct {
			Room struct {
				ID string `json:"id"`
			} `json:"room"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.Room.ID == "" {
			t.Fatalf("create body=%s err=%v", w.Body.String(), err)
		}
		return out.Room.ID
	}
	first, second := create(ca, "First"), create(cc, "Second")
	for _, tc := range []struct {
		cookie *http.Cookie
		room   string
	}{{cb, first}, {cd, second}} {
		if w := call("POST", "/api/rooms/join", `{"room_id":"`+tc.room+`","password":""}`, tc.cookie); w.Code != 200 {
			t.Fatalf("join: %s", w.Body.String())
		}
	}
	for _, cookie := range []*http.Cookie{ca, cb, cc, cd} {
		if w := call("POST", "/api/ready", "", cookie); w.Code != 200 {
			t.Fatalf("ready: %s", w.Body.String())
		}
	}
	start := func(roomID string) string {
		app.mu.Lock()
		attempt := app.attempts[roomID]
		revision := attempt.revision
		app.mu.Unlock()
		app.beginCountdown(roomID, revision)
		app.mu.Lock()
		attempt = app.attempts[roomID]
		if attempt.phase != "countdown" {
			app.mu.Unlock()
			t.Fatalf("phase=%s", attempt.phase)
		}
		countRev := attempt.revision
		state, err := match.NewWorldOnMap(app.release, attempt.matchID, attempt.arenaCode, attempt.mapSeed, sortedReady(attempt.ready))
		profiles := sortedReady(attempt.ready)
		matchID := attempt.matchID
		app.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		app.commitStart(roomID, countRev, state, profiles)
		return matchID
	}
	matchOne, matchTwo := start(first), start(second)
	if matchOne == matchTwo {
		t.Fatal("independent rooms reused a match ID")
	}
	for _, item := range []struct {
		cookie      *http.Cookie
		room, match string
	}{{ca, first, matchOne}, {cc, second, matchTwo}} {
		w := call("GET", "/api/state", "", item.cookie)
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"phase":"playing"`) {
			t.Fatalf("state=%d %s", w.Code, w.Body.String())
		}
		var storedRoom string
		if err := db.conn.QueryRow(ctx, "SELECT room_id FROM matches WHERE id=$1", item.match).Scan(&storedRoom); err != nil || storedRoom != item.room {
			t.Fatalf("stored room=%q err=%v want=%q", storedRoom, err, item.room)
		}
	}
}
