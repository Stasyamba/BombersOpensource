//go:build integration

package room

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	domainprofile "github.com/Stasyamba/BombersOpensource/server/internal/profile"
	profilestore "github.com/Stasyamba/BombersOpensource/server/internal/storage/profile"
)

type httpActivityClock struct {
	mu  sync.Mutex
	now time.Time
}

func (clock *httpActivityClock) Now() time.Time {
	clock.mu.Lock()
	defer clock.mu.Unlock()
	return clock.now
}

func (clock *httpActivityClock) Set(now time.Time) {
	clock.mu.Lock()
	clock.now = now
	clock.mu.Unlock()
}

// gatedHTTPActivityReads waits before it starts a real PostgreSQL read-only
// transaction. The gate makes the handler's activity/read ordering observable.
type gatedHTTPActivityReads struct {
	url         string
	entered     chan struct{}
	release     chan struct{}
	enteredOnce sync.Once
	releaseOnce sync.Once
	mu          sync.Mutex
	armed       bool
}

func (reads *gatedHTTPActivityReads) Arm() {
	reads.mu.Lock()
	reads.armed = true
	reads.mu.Unlock()
}

func (reads *gatedHTTPActivityReads) Release() { reads.releaseOnce.Do(func() { close(reads.release) }) }

func (reads *gatedHTTPActivityReads) beforeRead(ctx context.Context) error {
	reads.mu.Lock()
	armed := reads.armed
	reads.mu.Unlock()
	if armed {
		reads.enteredOnce.Do(func() { close(reads.entered) })
		select {
		case <-reads.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func (reads *gatedHTTPActivityReads) Read(ctx context.Context, profileID string) (domainprofile.Snapshot, error) {
	if err := reads.beforeRead(ctx); err != nil {
		return domainprofile.Snapshot{}, err
	}
	return integrationReadProfile(ctx, reads.url, profileID)
}

func (reads *gatedHTTPActivityReads) ResolveNickname(ctx context.Context, nicknameKey string) (profilestore.NicknameResolution, error) {
	if err := reads.beforeRead(ctx); err != nil {
		return profilestore.NicknameResolution{}, err
	}
	return integrationResolveNickname(ctx, reads.url, nicknameKey)
}

func (reads *gatedHTTPActivityReads) Version(ctx context.Context, profileID string) (int64, error) {
	return integrationProfileVersion(ctx, reads.url, profileID)
}

func TestIntegrationHTTPActivity_RealHandlerAcceptsBoundaryBeforeProfileRead(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	for _, test := range []struct {
		name       string
		at         time.Duration
		wantStatus int
		wantCode   string
		read       bool
	}{
		{name: "29_999_seconds", at: 29999 * time.Millisecond, wantStatus: http.StatusOK, read: true},
		{name: "exactly_30_seconds", at: 30 * time.Second, wantStatus: http.StatusOK, read: true},
		{name: "30_001_seconds", at: 30001 * time.Millisecond, wantStatus: http.StatusUnauthorized, wantCode: "session_expired"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// owner.Acquire proves at real time. Keep all fake-time boundary
			// points within its five-second validity window.
			base := time.Now().UTC().Add(-30 * time.Second)
			clock := &httpActivityClock{now: base}
			reads := &gatedHTTPActivityReads{url: db.url, entered: make(chan struct{}), release: make(chan struct{})}
			app, err := newRuntimeFixtureWith(ctx, db.url, "../../../..", clock, reads)
			if err != nil {
				t.Fatal(err)
			}
			defer app.Close()

			login := httptest.NewRecorder()
			app.Handler().ServeHTTP(login, httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(`{"nickname":"HTTP Boundary"}`)))
			if login.Code != http.StatusOK {
				t.Fatalf("login=%d: %s", login.Code, login.Body.String())
			}
			cookie := login.Result().Cookies()[0]
			reads.Arm()
			clock.Set(base.Add(test.at))

			result := make(chan *httptest.ResponseRecorder, 1)
			done := make(chan struct{})
			defer func() {
				reads.Release()
				select {
				case <-done:
				case <-time.After(time.Second):
					t.Error("state handler did not stop")
				}
			}()
			go func() {
				defer close(done)
				response := httptest.NewRecorder()
				request := httptest.NewRequest(http.MethodGet, "/api/state", nil).WithContext(ctx)
				request.AddCookie(cookie)
				app.Handler().ServeHTTP(response, request)
				result <- response
			}()
			if test.read {
				select {
				case <-reads.entered:
				case <-time.After(time.Second):
					t.Fatal("state handler did not begin the gated profile read")
				}
				clock.Set(base.Add(test.at + 2*time.Millisecond))
				reads.Release()
			}
			var response *httptest.ResponseRecorder
			select {
			case response = <-result:
			case <-ctx.Done():
				t.Fatal("state handler did not return")
			}
			if !test.read {
				select {
				case <-reads.entered:
					t.Fatal("expired request began a profile read")
				default:
				}
			}
			if response.Code != test.wantStatus {
				t.Fatalf("state status=%d body=%s, want %d", response.Code, response.Body.String(), test.wantStatus)
			}
			if test.wantCode == "" {
				return
			}
			var body struct {
				Code string `json:"code"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || body.Code != test.wantCode {
				t.Fatalf("state body=%s err=%v, want code=%q", response.Body.String(), err, test.wantCode)
			}
		})
	}
}

func TestIntegrationHTTPActivity_AuthenticatedActionsKeepExpiredSessionAcrossRoutes(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	for _, test := range []struct {
		name, method, loginPath, path, body string
	}{
		{name: "root_purchase", method: http.MethodPost, loginPath: "/api/login", path: "/api/purchase", body: `{"operation_id":"00000000-0000-4000-8000-000000000021","kind":"unknown"}`},
		{name: "context_purchase", method: http.MethodPost, loginPath: "/c/context-route-0001/api/login", path: "/c/context-route-0001/api/purchase", body: `{"operation_id":"00000000-0000-4000-8000-000000000022","kind":"unknown"}`},
		{name: "root_character", method: http.MethodPost, loginPath: "/api/login", path: "/api/character", body: `{"operation_id":"00000000-0000-4000-8000-000000000023","character_code":"unknown"}`},
		{name: "context_character", method: http.MethodPost, loginPath: "/c/context-route-0001/api/login", path: "/c/context-route-0001/api/character", body: `{"operation_id":"00000000-0000-4000-8000-000000000024","character_code":"unknown"}`},
		{name: "root_ready", method: http.MethodPost, loginPath: "/api/login", path: "/api/ready", body: `{}`},
		{name: "context_ready", method: http.MethodPost, loginPath: "/c/context-route-0001/api/login", path: "/c/context-route-0001/api/ready", body: `{}`},
		{name: "root_arena", method: http.MethodPost, loginPath: "/api/login", path: "/api/arena", body: `{"arena_code":"fields-1"}`},
		{name: "context_arena", method: http.MethodPost, loginPath: "/c/context-route-0001/api/login", path: "/c/context-route-0001/api/arena", body: `{"arena_code":"fields-1"}`},
		{name: "root_list_rooms", method: http.MethodGet, loginPath: "/api/login", path: "/api/rooms"},
		{name: "context_list_rooms", method: http.MethodGet, loginPath: "/c/context-route-0001/api/login", path: "/c/context-route-0001/api/rooms"},
		{name: "root_create_room", method: http.MethodPost, loginPath: "/api/login", path: "/api/rooms/create", body: `{"location_code":"fields"}`},
		{name: "context_create_room", method: http.MethodPost, loginPath: "/c/context-route-0001/api/login", path: "/c/context-route-0001/api/rooms/create", body: `{"location_code":"fields"}`},
		{name: "root_quick_room", method: http.MethodPost, loginPath: "/api/login", path: "/api/rooms/quick", body: `{"location_code":"fields"}`},
		{name: "context_quick_room", method: http.MethodPost, loginPath: "/c/context-route-0001/api/login", path: "/c/context-route-0001/api/rooms/quick", body: `{"location_code":"fields"}`},
		{name: "root_join_room", method: http.MethodPost, loginPath: "/api/login", path: "/api/rooms/join", body: `{"room_id":"unknown"}`},
		{name: "context_join_room", method: http.MethodPost, loginPath: "/c/context-route-0001/api/login", path: "/c/context-route-0001/api/rooms/join", body: `{"room_id":"unknown"}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			base := time.Now().UTC().Add(-30 * time.Second)
			clock := &httpActivityClock{now: base}
			app, err := newRuntimeFixtureWith(ctx, db.url, "../../../..", clock, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer app.Close()

			login := httptest.NewRecorder()
			app.Handler().ServeHTTP(login, httptest.NewRequest(http.MethodPost, test.loginPath, strings.NewReader(`{"nickname":"Expired `+gearSuffix(t)+`"}`)))
			if login.Code != http.StatusOK {
				t.Fatalf("login=%d: %s", login.Code, login.Body.String())
			}
			cookie := login.Result().Cookies()[0]
			if _, err := base64.RawURLEncoding.DecodeString(cookie.Value); err != nil {
				t.Fatalf("login did not issue a syntactically valid credential: %v", err)
			}
			clock.Set(base.Add(30001 * time.Millisecond))

			response := httptest.NewRecorder()
			request := httptest.NewRequest(test.method, test.path, strings.NewReader(test.body))
			request.Header.Set("Content-Type", "application/json")
			request.AddCookie(cookie)
			app.Handler().ServeHTTP(response, request)
			if response.Code != http.StatusUnauthorized {
				t.Fatalf("expired mutation status=%d body=%s, want %d", response.Code, response.Body.String(), http.StatusUnauthorized)
			}
			var payload struct {
				Code string `json:"code"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil || payload.Code != "session_expired" {
				t.Fatalf("expired mutation body=%s err=%v, want code=session_expired", response.Body.String(), err)
			}
		})
	}
}

func TestIntegrationHTTPActivity_HandlerValidationMatrix(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	for _, test := range []struct {
		name, method, path, body string
		wantStatus               int
		refresh                  bool
	}{
		{name: "malformed_create", method: http.MethodPost, path: "/api/rooms/create", body: `{`, wantStatus: http.StatusBadRequest},
		{name: "trailing_create", method: http.MethodPost, path: "/api/rooms/create", body: `{} {}`, wantStatus: http.StatusBadRequest},
		{name: "oversized_create", method: http.MethodPost, path: "/api/rooms/create", body: `{"title":"` + strings.Repeat("x", 2048) + `"}`, wantStatus: http.StatusBadRequest},
		{name: "invalid_purchase_operation", method: http.MethodPost, path: "/api/purchase", body: `{"operation_id":"bad"}`, wantStatus: http.StatusBadRequest},
		{name: "malformed_bodyless_ready", method: http.MethodPost, path: "/api/ready", body: `{`, wantStatus: http.StatusBadRequest},
		{name: "oversized_notification_cursor", method: http.MethodGet, path: "/api/notifications?after=" + strings.Repeat("x", maxNotificationCursorLength+1), wantStatus: http.StatusBadRequest},
		{name: "invalid_notification_ack", method: http.MethodPost, path: "/api/notifications/ack", body: `{"ids":["not-a-uuid"]}`, wantStatus: http.StatusBadRequest},
		{name: "state", method: http.MethodGet, path: "/api/state", wantStatus: http.StatusOK, refresh: true},
		{name: "list_rooms", method: http.MethodGet, path: "/api/rooms", wantStatus: http.StatusOK, refresh: true},
		{name: "ordinary_ready_refusal", method: http.MethodPost, path: "/api/ready", body: `{}`, wantStatus: http.StatusConflict, refresh: true},
		{name: "ordinary_purchase_refusal", method: http.MethodPost, path: "/api/purchase", body: `{"operation_id":"00000000-0000-4000-8000-000000000001","kind":"unknown"}`, wantStatus: http.StatusBadRequest, refresh: true},
		{name: "ordinary_character_refusal", method: http.MethodPost, path: "/api/character", body: `{"operation_id":"00000000-0000-4000-8000-000000000002","character_code":"unknown"}`, wantStatus: http.StatusBadRequest, refresh: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			base := time.Now().UTC().Add(-30 * time.Second)
			clock := &httpActivityClock{now: base}
			app, err := newRuntimeFixtureWith(ctx, db.url, "../../../..", clock, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer app.Close()
			login := httptest.NewRecorder()
			app.Handler().ServeHTTP(login, httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(`{"nickname":"Matrix `+gearSuffix(t)+`"}`)))
			if login.Code != http.StatusOK {
				t.Fatalf("login=%d: %s", login.Code, login.Body.String())
			}
			cookie := login.Result().Cookies()[0]
			clock.Set(base.Add(29999 * time.Millisecond))
			response := httptest.NewRecorder()
			request := httptest.NewRequest(test.method, test.path, strings.NewReader(test.body)).WithContext(ctx)
			request.AddCookie(cookie)
			app.Handler().ServeHTTP(response, request)
			if response.Code != test.wantStatus {
				t.Fatalf("status=%d body=%s, want %d", response.Code, response.Body.String(), test.wantStatus)
			}
			token, err := base64.RawURLEncoding.DecodeString(cookie.Value)
			if err != nil {
				t.Fatal(err)
			}
			clock.Set(base.Add(30001 * time.Millisecond))
			_, err = app.sessions.ResumeIdentity(ctx, token)
			if test.refresh && err != nil {
				t.Fatalf("valid authenticated request did not refresh activity: %v", err)
			}
			if !test.refresh && !errors.Is(err, session.ErrExpired) {
				t.Fatalf("invalid request refreshed activity or returned wrong error: %v", err)
			}
		})
	}
}
