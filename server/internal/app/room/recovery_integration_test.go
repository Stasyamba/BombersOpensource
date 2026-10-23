//go:build integration

package room

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app/match"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/coder/websocket"
)

func TestIntegrationRecovery_StorageFaultIsNotReportedAsSessionExpiry(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	app, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)

	login := httptest.NewRecorder()
	app.Handler().ServeHTTP(login, httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(`{"nickname":"Recovery Storage"}`)))
	if login.Code != http.StatusOK {
		t.Fatalf("login=%d body=%s", login.Code, login.Body.String())
	}
	cookie := login.Result().Cookies()[0]

	// This test closes only its isolated fixture pool after the session has
	// been created. HTTP profile paths must distinguish a read failure from an
	// expired credential, while WS identity admission deliberately needs no
	// profile query before it checks current room membership.
	app.pool.Close()
	for _, requestSpec := range []struct {
		name, method, path, body string
		wantStatus               int
		wantCode                 string
	}{
		{name: "state", method: http.MethodGet, path: "/api/state", wantStatus: http.StatusServiceUnavailable, wantCode: "session_unavailable"},
		{name: "purchase", method: http.MethodPost, path: "/api/purchase", body: `{"operation_id":"00000000-0000-4000-8000-000000000011","kind":"unknown"}`, wantStatus: http.StatusServiceUnavailable, wantCode: "session_unavailable"},
		{name: "character", method: http.MethodPost, path: "/api/character", body: `{"operation_id":"00000000-0000-4000-8000-000000000012","character_code":"unknown"}`, wantStatus: http.StatusServiceUnavailable, wantCode: "session_unavailable"},
		{name: "websocket_admission", method: http.MethodGet, path: "/ws", wantStatus: http.StatusForbidden},
	} {
		t.Run(requestSpec.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			request := httptest.NewRequest(requestSpec.method, requestSpec.path, strings.NewReader(requestSpec.body))
			request.AddCookie(cookie)
			app.Handler().ServeHTTP(response, request)
			if response.Code != requestSpec.wantStatus {
				t.Fatalf("storage-fault status=%d body=%s, want %d", response.Code, response.Body.String(), requestSpec.wantStatus)
			}
			if requestSpec.wantCode == "" {
				return
			}
			var body struct {
				Code string `json:"code"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || body.Code != requestSpec.wantCode {
				t.Fatalf("storage-fault body=%s err=%v, want %s", response.Body.String(), err, requestSpec.wantCode)
			}
		})
	}
}

func TestIntegrationRecovery_WebSocketConflictAndStaleControlDoNotReplaceOrAct(t *testing.T) {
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
		out := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if cookie != nil {
			req.AddCookie(cookie)
		}
		h.ServeHTTP(out, req)
		return out
	}
	login := func(nickname string) *http.Cookie {
		t.Helper()
		out := call(http.MethodPost, "/api/login", `{"nickname":"`+nickname+`"}`, nil)
		if out.Code != http.StatusOK {
			t.Fatalf("login %q: %d %s", nickname, out.Code, out.Body.String())
		}
		return out.Result().Cookies()[0]
	}
	first, second := login("Recovery First"), login("Recovery Second")
	created := call(http.MethodPost, "/api/rooms/create", `{"location_code":"fields","capacity":2}`, first)
	if created.Code != http.StatusOK {
		t.Fatalf("create room: %d %s", created.Code, created.Body.String())
	}
	var room struct {
		Room struct {
			ID string `json:"id"`
		} `json:"room"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &room); err != nil || room.Room.ID == "" {
		t.Fatalf("create room body=%s err=%v", created.Body.String(), err)
	}
	if joined := call(http.MethodPost, "/api/rooms/join", `{"room_id":"`+room.Room.ID+`"}`, second); joined.Code != http.StatusOK {
		t.Fatalf("join room: %d %s", joined.Code, joined.Body.String())
	}
	for _, cookie := range []*http.Cookie{first, second} {
		if ready := call(http.MethodPost, "/api/ready", "", cookie); ready.Code != http.StatusOK {
			t.Fatalf("ready: %d %s", ready.Code, ready.Body.String())
		}
	}
	app.mu.Lock()
	attempt := app.attempts[room.Room.ID]
	revision := attempt.revision
	app.mu.Unlock()
	app.beginCountdown(room.Room.ID, revision)
	app.mu.Lock()
	attempt = app.attempts[room.Room.ID]
	countdownRevision := attempt.revision
	state, err := match.NewWorldOnMap(app.release, attempt.matchID, attempt.arenaCode, attempt.mapSeed, sortedReady(attempt.ready))
	profiles := sortedReady(attempt.ready)
	app.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	app.commitStart(room.Room.ID, countdownRevision, state, profiles)
	app.mu.Lock()
	actor := app.attempts[room.Room.ID].actor
	app.mu.Unlock()
	if actor == nil {
		t.Fatal("started room has no actor")
	}

	server := httptest.NewServer(h)
	defer server.Close()
	endpoint := "ws" + strings.TrimPrefix(server.URL, "http") + "/ws"
	dial := func(dialCtx context.Context, cookie *http.Cookie) *websocket.Conn {
		t.Helper()
		headers := http.Header{}
		headers.Set("Cookie", cookie.String())
		connection, _, err := websocket.Dial(dialCtx, endpoint, &websocket.DialOptions{HTTPHeader: headers})
		if err != nil {
			t.Fatalf("dial websocket: %v", err)
		}
		return connection
	}
	// State polls must refresh the authenticated session without ever taking
	// the WebSocket controller epoch during the concurrent first attach.
	pollStart := make(chan struct{})
	pollErrors := make(chan error, 6)
	var polls sync.WaitGroup
	for range 6 {
		polls.Add(1)
		go func() {
			defer polls.Done()
			<-pollStart
			request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/api/state", nil)
			if err != nil {
				pollErrors <- err
				return
			}
			request.AddCookie(first)
			response, err := http.DefaultClient.Do(request)
			if err == nil {
				_ = response.Body.Close()
				if response.StatusCode != http.StatusOK {
					err = fmt.Errorf("state status %d", response.StatusCode)
				}
			}
			if err != nil {
				pollErrors <- err
			}
		}()
	}
	// A blocked state projection holds a.mu while it waits for profile SQL.
	// First WS admission must use the published realtime actor index instead.
	locked := make(chan struct{})
	release := make(chan struct{})
	go func() {
		app.mu.Lock()
		close(locked)
		<-release
		app.mu.Unlock()
	}()
	<-locked
	close(pollStart)
	dialCtx, dialCancel := context.WithTimeout(ctx, time.Second)
	firstSocket := dial(dialCtx, first)
	dialCancel()
	close(release)
	polls.Wait()
	close(pollErrors)
	for err := range pollErrors {
		t.Fatal(err)
	}
	readCtx, readCancel := context.WithTimeout(ctx, time.Second)
	defer readCancel()
	if _, _, err := firstSocket.Read(readCtx); err != nil {
		t.Fatalf("state polling closed first controller: %v", err)
	}
	t.Cleanup(func() { _ = firstSocket.CloseNow() })
	rejected := dial(ctx, first)
	t.Cleanup(func() { _ = rejected.CloseNow() })
	if code := waitRecoveryCloseCode(t, rejected); code != websocket.StatusCode(4409) {
		t.Fatalf("second controller close code=%d, want 4409", code)
	}

	request := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	request.AddCookie(first)
	loginResult, err := app.resume(request)
	if err != nil {
		t.Fatalf("resume first controller: %v", err)
	}
	if err := app.sessions.Detach(ctx, session.Connection{SessionID: loginResult.SessionID, Epoch: 1}); err != nil {
		t.Fatalf("detach first controller: %v", err)
	}
	replacement, err := app.sessions.Attach(ctx, loginResult.SessionID)
	if err != nil || replacement.Epoch != 2 {
		t.Fatalf("attach replacement=%+v err=%v, want epoch 2", replacement, err)
	}
	if err := firstSocket.Write(ctx, websocket.MessageText, []byte(`{"type":"move","direction":"right","pressed":true,"cursor":1}`)); err != nil {
		t.Fatalf("write stale controller: %v", err)
	}
	if code := waitRecoveryCloseCode(t, firstSocket); code != websocket.StatusCode(4401) {
		t.Fatalf("stale controller close code=%d, want 4401", code)
	}
	actor.Stop()
	if got := actor.IntegrationCursor(loginResult.Profile.ID); got != 0 {
		t.Fatalf("stale controller advanced cursor=%d, want 0", got)
	}
	if err := app.sessions.Activity(ctx, replacement, session.AuthenticatedRequest); err != nil {
		t.Fatalf("stale callback displaced replacement control: %v", err)
	}
}

func waitRecoveryCloseCode(t *testing.T, connection *websocket.Conn) websocket.StatusCode {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for {
		_, _, err := connection.Read(ctx)
		if err == nil {
			continue
		}
		if code := websocket.CloseStatus(err); code >= 0 {
			return code
		}
		t.Fatalf("read websocket close: %v", err)
	}
}
