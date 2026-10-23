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
)

func TestIntegrationArena_ChoiceSharedAndFrozenAtReady(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	app, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	handler := app.Handler()
	call := func(method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if cookie != nil {
			r.AddCookie(cookie)
		}
		handler.ServeHTTP(w, r)
		return w
	}
	login := call("POST", "/api/login", `{"nickname":"Arena Test"}`, nil)
	if login.Code != 200 {
		t.Fatal(login.Body.String())
	}
	cookie := login.Result().Cookies()[0]
	if got := call("POST", "/api/rooms/create", `{"location_code":"fields","capacity":2}`, cookie); got.Code != 200 {
		t.Fatalf("create room: %s", got.Body.String())
	}
	if got := call("POST", "/api/arena", `{"arena_code":"fields-2"}`, cookie); got.Code != 200 {
		t.Fatal(got.Body.String())
	}
	if got := call("POST", "/api/arena", `{"arena_code":"fields-3"}`, cookie); got.Code != 400 {
		t.Fatalf("unknown map status %d", got.Code)
	}
	if got := call("POST", "/api/ready", "", cookie); got.Code != 200 {
		t.Fatal(got.Body.String())
	}
	if got := call("POST", "/api/arena", `{"arena_code":"fields-1"}`, cookie); got.Code != 409 {
		t.Fatalf("ready map changed: %d", got.Code)
	}
	state := call("GET", "/api/state", "", cookie)
	var view struct {
		ArenaCode string           `json:"arena_code"`
		Locked    bool             `json:"arena_locked"`
		Players   []map[string]any `json:"players"`
	}
	if err = json.Unmarshal(state.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.ArenaCode != "fields-2" || !view.Locked {
		t.Fatalf("state=%s", state.Body.String())
	}
	if len(view.Players) != 1 {
		t.Fatal("ready roster missing")
	}
	for _, private := range []string{"premium", "gold", "owned_items", "owned_characters"} {
		if _, found := view.Players[0][private]; found {
			t.Fatalf("roster published %s", private)
		}
	}
}
