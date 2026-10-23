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

	"github.com/Stasyamba/BombersOpensource/server/internal/storage/preparation"
)

func TestIntegrationFinalReview_ConcurrentCountdownLeavesCancelRemainingAttempt(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	app, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	h := app.Handler()
	call := func(method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if cookie != nil {
			r.AddCookie(cookie)
		}
		h.ServeHTTP(w, r)
		return w
	}
	login := func(nick string) *http.Cookie {
		w := call(http.MethodPost, "/api/login", `{"nickname":"`+nick+`"}`, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("login %s: %s", nick, w.Body.String())
		}
		return w.Result().Cookies()[0]
	}
	cookies := []*http.Cookie{login("ReviewConcurrentA"), login("ReviewConcurrentB"), login("ReviewConcurrentC")}
	created := call(http.MethodPost, "/api/rooms/create", `{"location_code":"fields","capacity":3}`, cookies[0])
	var body struct {
		Room struct {
			ID string `json:"id"`
		} `json:"room"`
	}
	if created.Code != http.StatusOK || json.Unmarshal(created.Body.Bytes(), &body) != nil {
		t.Fatalf("create=%d %s", created.Code, created.Body.String())
	}
	for _, cookie := range cookies[1:] {
		if joined := call(http.MethodPost, "/api/rooms/join", `{"room_id":"`+body.Room.ID+`"}`, cookie); joined.Code != http.StatusOK {
			t.Fatalf("join=%d %s", joined.Code, joined.Body.String())
		}
	}
	for _, cookie := range cookies {
		if ready := call(http.MethodPost, "/api/ready", `{}`, cookie); ready.Code != http.StatusOK {
			t.Fatalf("ready=%d %s", ready.Code, ready.Body.String())
		}
	}
	app.mu.Lock()
	revision := app.attempts[body.Room.ID].revision
	app.mu.Unlock()
	app.beginCountdown(body.Room.ID, revision)
	app.mu.Lock()
	if app.attempts[body.Room.ID].phase != "countdown" {
		app.mu.Unlock()
		t.Fatalf("phase=%s, want countdown", app.attempts[body.Room.ID].phase)
	}
	responses := make(chan *httptest.ResponseRecorder, 2)
	for _, cookie := range cookies[:2] {
		go func(cookie *http.Cookie) { responses <- call(http.MethodPost, "/api/rooms/leave", `{}`, cookie) }(cookie)
	}
	// Both handlers can take their three-member snapshots before this gate. Once
	// released, their stale cancelAttempt decisions interleave with membership.
	time.Sleep(200 * time.Millisecond)
	app.mu.Unlock()
	for range 2 {
		if response := <-responses; response.Code != http.StatusOK {
			t.Fatalf("leave=%d %s", response.Code, response.Body.String())
		}
	}
	remainingRequest := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	remainingRequest.AddCookie(cookies[2])
	remainingLogin, err := app.resume(remainingRequest)
	if err != nil {
		t.Fatal(err)
	}
	var units int64
	var reserved int
	if err := db.conn.QueryRow(ctx, "SELECT units,reserved_units FROM profile_energy WHERE profile_id=$1", remainingLogin.Profile.ID).Scan(&units, &reserved); err != nil {
		t.Fatal(err)
	}
	state := call(http.MethodGet, "/api/state", "", cookies[2])
	var stateBody struct {
		Profile struct {
			Ready bool `json:"ready"`
		} `json:"profile"`
	}
	if state.Code != http.StatusOK || json.Unmarshal(state.Body.Bytes(), &stateBody) != nil {
		t.Fatalf("state=%d %s", state.Code, state.Body.String())
	}
	if stateBody.Profile.Ready || reserved != 0 || units != 40 {
		t.Fatalf("remaining participant ready=%v energy=%d/%d, want false/40/0 after countdown cancellation (entry=%d)", stateBody.Profile.Ready, units, reserved, preparation.EntryEnergy)
	}
}
