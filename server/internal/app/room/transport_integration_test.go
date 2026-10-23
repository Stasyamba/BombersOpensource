//go:build integration

package room

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	matchapp "github.com/Stasyamba/BombersOpensource/server/internal/app/match"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	domainprofile "github.com/Stasyamba/BombersOpensource/server/internal/profile"
	profilestore "github.com/Stasyamba/BombersOpensource/server/internal/storage/profile"
	"github.com/Stasyamba/BombersOpensource/server/internal/transport"
	"github.com/coder/websocket"
)

// transportBlockedReads holds real profile reads until the request's derived
// two-second deadline fires. It exercises the handler boundary against a real
// PostgreSQL-backed runtimeFixture rather than a mock HTTP handler.
type transportBlockedReads struct {
	url     string
	armed   bool
	mu      sync.Mutex
	entered chan struct{}
}

func (reads *transportBlockedReads) beforeRead(ctx context.Context) error {
	reads.mu.Lock()
	armed := reads.armed
	reads.mu.Unlock()
	if !armed {
		return nil
	}
	select {
	case reads.entered <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	<-ctx.Done()
	return ctx.Err()
}

func (reads *transportBlockedReads) Read(ctx context.Context, profileID string) (domainprofile.Snapshot, error) {
	if err := reads.beforeRead(ctx); err != nil {
		return domainprofile.Snapshot{}, err
	}
	return integrationReadProfile(ctx, reads.url, profileID)
}

func (reads *transportBlockedReads) ResolveNickname(ctx context.Context, nicknameKey string) (profilestore.NicknameResolution, error) {
	if err := reads.beforeRead(ctx); err != nil {
		return profilestore.NicknameResolution{}, err
	}
	return integrationResolveNickname(ctx, reads.url, nicknameKey)
}

func (reads *transportBlockedReads) Version(ctx context.Context, profileID string) (int64, error) {
	return integrationProfileVersion(ctx, reads.url, profileID)
}

func TestIntegrationTransportHTTPAdmissionIsFastAndCancelable(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	reads := &transportBlockedReads{url: db.url, entered: make(chan struct{}, 8)}
	app, err := newRuntimeFixtureWith(ctx, db.url, "../../../..", appClock{}, reads)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)

	login := httptest.NewRecorder()
	app.Handler().ServeHTTP(login, httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(`{"nickname":"Transport Slots"}`)))
	if login.Code != http.StatusOK {
		t.Fatalf("login=%d %s", login.Code, login.Body.String())
	}
	cookie := login.Result().Cookies()[0]
	reads.mu.Lock()
	reads.armed = true
	reads.mu.Unlock()

	responses := make(chan *httptest.ResponseRecorder, 8)
	for range 8 {
		go func() {
			out := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/api/state", nil)
			req.AddCookie(cookie)
			app.Handler().ServeHTTP(out, req)
			responses <- out
		}()
	}
	for range 8 {
		select {
		case <-reads.entered:
		case <-ctx.Done():
			t.Fatal("eight admitted handlers did not reach real SQL gate")
		}
	}
	started := time.Now()
	overloaded := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	req.AddCookie(cookie)
	app.Handler().ServeHTTP(overloaded, req)
	if elapsed := time.Since(started); elapsed > 250*time.Millisecond {
		t.Fatalf("ninth admission waited %s", elapsed)
	}
	if overloaded.Code != http.StatusServiceUnavailable || overloaded.Header().Get("Retry-After") != "1" {
		t.Fatalf("ninth admission=%d retry=%q", overloaded.Code, overloaded.Header().Get("Retry-After"))
	}
	for range 8 {
		select {
		case response := <-responses:
			if response.Code != http.StatusServiceUnavailable {
				t.Fatalf("cancelled SQL status=%d body=%s", response.Code, response.Body.String())
			}
		case <-ctx.Done():
			t.Fatal("admitted request did not leave after request timeout")
		}
	}
	reads.mu.Lock()
	reads.armed = false
	reads.mu.Unlock()

	locked := make(chan struct{})
	release := make(chan struct{})
	go func() {
		app.mu.Lock()
		close(locked)
		<-release
		app.mu.Unlock()
	}()
	<-locked
	mutexResponse := httptest.NewRecorder()
	mutexRequest := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	mutexRequest.AddCookie(cookie)
	started = time.Now()
	app.Handler().ServeHTTP(mutexResponse, mutexRequest)
	close(release)
	if mutexResponse.Code != http.StatusServiceUnavailable || time.Since(started) < 1800*time.Millisecond || time.Since(started) > 3*time.Second {
		t.Fatalf("mutex admission=%d elapsed=%s", mutexResponse.Code, time.Since(started))
	}
}

type transportUser struct {
	cookie    *http.Cookie
	profileID string
	sessionID string
}

type transportMatch struct {
	actor *matchapp.Owner
	users [2]transportUser
}

// transportDeadlineConn is a real TCP connection whose server-side WebSocket
// writes become deterministic backpressure after the HTTP upgrade. It honors
// the coder/websocket one-second write deadline, so this test does not depend
// on an operating system's socket-buffer autotuning.
type transportDeadlineConn struct {
	net.Conn
	mu        sync.Mutex
	blocking  bool
	deadline  time.Time
	closed    chan struct{}
	closeOnce sync.Once
}

func (connection *transportDeadlineConn) SetWriteDeadline(deadline time.Time) error {
	connection.mu.Lock()
	connection.deadline = deadline
	connection.mu.Unlock()
	return connection.Conn.SetWriteDeadline(deadline)
}

func (connection *transportDeadlineConn) blockWrites() {
	connection.mu.Lock()
	connection.blocking = true
	connection.mu.Unlock()
}

func (connection *transportDeadlineConn) SetDeadline(deadline time.Time) error {
	connection.mu.Lock()
	connection.deadline = deadline
	connection.mu.Unlock()
	return connection.Conn.SetDeadline(deadline)
}

func (connection *transportDeadlineConn) Close() error {
	connection.closeOnce.Do(func() { close(connection.closed) })
	return connection.Conn.Close()
}

func (connection *transportDeadlineConn) Write(value []byte) (int, error) {
	connection.mu.Lock()
	blocking, deadline := connection.blocking, connection.deadline
	connection.mu.Unlock()
	if !blocking {
		return connection.Conn.Write(value)
	}
	if deadline.IsZero() {
		<-connection.closed
		return 0, net.ErrClosed
	}
	wait := time.Until(deadline)
	if wait <= 0 {
		return 0, os.ErrDeadlineExceeded
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	<-timer.C
	return 0, os.ErrDeadlineExceeded
}

type transportDeadlineListener struct {
	net.Listener
	mu   sync.Mutex
	last *transportDeadlineConn
}

func (listener *transportDeadlineListener) Accept() (net.Conn, error) {
	connection, err := listener.Listener.Accept()
	if err != nil {
		return nil, err
	}
	wrapped := &transportDeadlineConn{Conn: connection, closed: make(chan struct{})}
	listener.mu.Lock()
	listener.last = wrapped
	listener.mu.Unlock()
	return wrapped, nil
}

func (listener *transportDeadlineListener) latest(t *testing.T) *transportDeadlineConn {
	t.Helper()
	listener.mu.Lock()
	defer listener.mu.Unlock()
	if listener.last == nil {
		t.Fatal("controlled listener accepted no connection")
	}
	return listener.last
}

func startTransportMatch(t *testing.T, app *runtimeFixture, label string) transportMatch {
	t.Helper()
	h := app.Handler()
	call := func(method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		out := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if cookie != nil {
			req.AddCookie(cookie)
		}
		h.ServeHTTP(out, req)
		return out
	}
	login := func(suffix string) transportUser {
		out := call(http.MethodPost, "/api/login", `{"nickname":"`+label+" "+suffix+`"}`, nil)
		if out.Code != http.StatusOK {
			t.Fatalf("login=%d %s", out.Code, out.Body.String())
		}
		cookie := out.Result().Cookies()[0]
		req := httptest.NewRequest(http.MethodGet, "/api/state", nil)
		req.AddCookie(cookie)
		result, err := app.resume(req)
		if err != nil {
			t.Fatal(err)
		}
		return transportUser{cookie: cookie, profileID: result.Profile.ID, sessionID: result.SessionID}
	}
	first, second := login("One"), login("Two")
	created := call(http.MethodPost, "/api/rooms/create", `{"location_code":"fields","capacity":2}`, first.cookie)
	if created.Code != http.StatusOK {
		t.Fatalf("create=%d %s", created.Code, created.Body.String())
	}
	var response struct {
		Room struct {
			ID string `json:"id"`
		} `json:"room"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &response); err != nil || response.Room.ID == "" {
		t.Fatalf("room=%s err=%v", created.Body.String(), err)
	}
	if out := call(http.MethodPost, "/api/rooms/join", `{"room_id":"`+response.Room.ID+`"}`, second.cookie); out.Code != http.StatusOK {
		t.Fatalf("join=%d %s", out.Code, out.Body.String())
	}
	for _, user := range []transportUser{first, second} {
		if out := call(http.MethodPost, "/api/ready", "", user.cookie); out.Code != http.StatusOK {
			t.Fatalf("ready=%d %s", out.Code, out.Body.String())
		}
	}
	app.mu.Lock()
	attempt := app.attempts[response.Room.ID]
	revision := attempt.revision
	app.mu.Unlock()
	app.beginCountdown(response.Room.ID, revision)
	app.mu.Lock()
	attempt = app.attempts[response.Room.ID]
	countdownRevision := attempt.revision
	state, err := matchapp.NewWorldOnMap(app.release, attempt.matchID, attempt.arenaCode, attempt.mapSeed, sortedReady(attempt.ready))
	profiles := sortedReady(attempt.ready)
	app.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	app.commitStart(response.Room.ID, countdownRevision, state, profiles)
	app.mu.Lock()
	actor := app.attempts[response.Room.ID].actor
	app.mu.Unlock()
	if actor == nil {
		t.Fatal("actor did not start")
	}
	return transportMatch{actor: actor, users: [2]transportUser{first, second}}
}

func transportEndpoint(server *httptest.Server) string {
	return "ws" + strings.TrimPrefix(server.URL, "http") + "/ws"
}

func dialTransport(t *testing.T, ctx context.Context, endpoint string, user transportUser, headers http.Header) *websocket.Conn {
	t.Helper()
	if headers == nil {
		headers = http.Header{}
	}
	headers.Set("Cookie", user.cookie.String())
	connection, _, err := websocket.Dial(ctx, endpoint, &websocket.DialOptions{HTTPHeader: headers})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	return connection
}

func awaitTransportClose(t *testing.T, connection *websocket.Conn, want websocket.StatusCode) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for {
		_, _, err := connection.Read(ctx)
		if err == nil {
			continue
		}
		if got := websocket.CloseStatus(err); got != want {
			t.Fatalf("close code=%d err=%v, want %d", got, err, want)
		}
		return
	}
}

func awaitFreeController(t *testing.T, app *runtimeFixture, user transportUser) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		connection, err := app.sessions.Attach(context.Background(), user.sessionID)
		if err == nil {
			_ = app.sessions.Detach(context.Background(), connection)
			return
		}
		if !errors.Is(err, session.ErrConnectionActive) {
			t.Fatalf("controller release: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("controller was not released")
}

func awaitPlayerCursor(t *testing.T, ctx context.Context, connection *websocket.Conn, want uint64) {
	t.Helper()
	deadline, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	for {
		_, body, err := connection.Read(deadline)
		if err != nil {
			t.Fatal(err)
		}
		var snapshot struct {
			ProtocolVersion int `json:"protocol_version"`
			Players         []struct {
				Cursor uint64 `json:"cursor"`
			} `json:"players"`
		}
		if err := json.Unmarshal(body, &snapshot); err != nil {
			t.Fatal(err)
		}
		if snapshot.ProtocolVersion != wireProtocolVersion {
			t.Fatalf("protocol version=%d", snapshot.ProtocolVersion)
		}
		for _, player := range snapshot.Players {
			if player.Cursor == want {
				return
			}
		}
	}
}

func TestIntegrationTransportWSGenerationShutdownJoinsSlowPeer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	app, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	match := startTransportMatch(t, app, "Generation Shutdown")

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	controlled := &transportDeadlineListener{Listener: listener}
	server := httptest.NewUnstartedServer(app.Handler())
	_ = server.Listener.Close()
	server.Listener = controlled
	server.Start()
	t.Cleanup(server.Close)

	slow := dialTransport(t, ctx, transportEndpoint(server), match.users[0], nil)
	t.Cleanup(func() { _ = slow.CloseNow() })
	// The peer completed its upgrade but stops accepting any server writes.
	// Shutdown must not retain it beyond the transport-owned handshake budget.
	controlled.latest(t).blockWrites()

	shutdownDone := make(chan struct{})
	started := time.Now()
	go func() {
		app.Close()
		close(shutdownDone)
	}()
	select {
	case <-shutdownDone:
		if elapsed := time.Since(started); elapsed > transport.CloseHandshakeBudget+2*time.Second {
			t.Fatalf("generation shutdown=%s, budget=%s", elapsed, transport.CloseHandshakeBudget)
		}
	case <-time.After(transport.CloseHandshakeBudget + 2*time.Second):
		t.Fatalf("generation shutdown did not join slow peer within %s", transport.CloseHandshakeBudget+2*time.Second)
	}
	select {
	case <-controlled.latest(t).closed:
	case <-time.After(time.Second):
		t.Fatal("slow raw transport remained open after generation shutdown")
	}
	joined := match.actor.IntegrationClientLifecycles()
	if len(joined) == 0 {
		t.Fatal("slow websocket was not retained by the stopped actor")
	}
	for name, done := range map[string]<-chan struct{}{
		"handler": joined[0].HandlerDone,
		"writer":  joined[0].WriterDone,
		"closer":  joined[0].CloserDone,
	} {
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatalf("slow websocket %s did not join", name)
		}
	}
}

func TestIntegrationTransportWSAdversarialFramesReleaseAndOtherMatchContinues(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	app, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	first := startTransportMatch(t, app, "Transport A")
	second := startTransportMatch(t, app, "Transport B")
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	controlled := &transportDeadlineListener{Listener: listener}
	server := httptest.NewUnstartedServer(app.Handler())
	_ = server.Listener.Close()
	server.Listener = controlled
	server.Start()
	t.Cleanup(server.Close)
	endpoint := transportEndpoint(server)

	for _, rejected := range []struct {
		name, suffix string
		headers      http.Header
		status       int
	}{
		{name: "unknown_version", suffix: "?v=2", status: http.StatusBadRequest},
		{name: "foreign_origin", headers: http.Header{"Origin": []string{"https://foreign.example"}}, status: http.StatusForbidden},
	} {
		t.Run(rejected.name, func(t *testing.T) {
			headers := make(http.Header, len(rejected.headers)+1)
			for name, values := range rejected.headers {
				headers[name] = append([]string(nil), values...)
			}
			headers.Set("Cookie", first.users[0].cookie.String())
			_, response, err := websocket.Dial(ctx, endpoint+rejected.suffix, &websocket.DialOptions{HTTPHeader: headers})
			if err == nil || response == nil || response.StatusCode != rejected.status {
				t.Fatalf("rejection err=%v status=%v", err, response)
			}
			awaitFreeController(t, app, first.users[0])
		})
	}

	for _, malformed := range []struct {
		name string
		kind websocket.MessageType
		body []byte
		code websocket.StatusCode
	}{
		{name: "binary", kind: websocket.MessageBinary, body: []byte(`{}`), code: websocket.StatusUnsupportedData},
		{name: "bad_shape", kind: websocket.MessageText, body: []byte(`{"type":"move","direction":"right","cursor":1}`), code: websocket.StatusUnsupportedData},
		{name: "oversized", kind: websocket.MessageText, body: []byte(`{"type":"bomb","cursor":1,"pad":"` + strings.Repeat("x", maxWSMessageBytes) + `"}`), code: websocket.StatusMessageTooBig},
	} {
		t.Run(malformed.name, func(t *testing.T) {
			connection := dialTransport(t, ctx, endpoint, first.users[0], nil)
			if err := connection.Write(ctx, malformed.kind, malformed.body); err != nil {
				t.Fatal(err)
			}
			awaitTransportClose(t, connection, malformed.code)
			awaitFreeController(t, app, first.users[0])
		})
	}

	// A real TCP connection is switched into deterministic server-side
	// backpressure only after its successful WebSocket upgrade.
	slow := dialTransport(t, ctx, endpoint, first.users[1], nil)
	controlled.latest(t).blockWrites()
	t.Cleanup(func() { _ = slow.CloseNow() })
	good := dialTransport(t, ctx, endpoint, second.users[0], nil)
	t.Cleanup(func() { _ = good.CloseNow() })
	if err := good.Write(ctx, websocket.MessageText, []byte(`{"type":"move","direction":"right","pressed":true,"cursor":1}`)); err != nil {
		t.Fatal(err)
	}
	awaitPlayerCursor(t, ctx, good, 1)
	awaitFreeController(t, app, first.users[1])

	// Flooding a first-match controller closes only that channel. The second
	// match stays writable after its own current snapshot has been observed.
	flood := dialTransport(t, ctx, endpoint, first.users[0], nil)
	for cursor := 1; cursor <= wsInputBurst+1; cursor++ {
		if err := flood.Write(ctx, websocket.MessageText, []byte(fmt.Sprintf(`{"type":"move","direction":"right","pressed":true,"cursor":%d}`, cursor))); err != nil {
			break
		}
	}
	awaitTransportClose(t, flood, websocket.StatusPolicyViolation)
	awaitFreeController(t, app, first.users[0])
	if err := good.Write(ctx, websocket.MessageText, []byte(`{"type":"move","direction":"left","pressed":true,"cursor":2}`)); err != nil {
		t.Fatalf("other match after flood: %v", err)
	}
	awaitPlayerCursor(t, ctx, good, 2)

	// A writer/reader transport failure releases the controller so a replacement
	// can attach. This uses a real hijacked connection, not session internals.
	victim := dialTransport(t, ctx, endpoint, second.users[1], nil)
	_ = victim.CloseNow()
	awaitFreeController(t, app, second.users[1])
	replacement := dialTransport(t, ctx, endpoint, second.users[1], nil)
	_ = replacement.CloseNow()
	awaitFreeController(t, app, second.users[1])

	// net/http clears its request deadline only on a successful hijack. This
	// healthy WS connection therefore survives more than the 15-second HTTP
	// write timeout while application heartbeats renew its idle session.
	healthyServer := httptest.NewUnstartedServer(app.Handler())
	healthyServer.Config.ReadHeaderTimeout = 5 * time.Second
	healthyServer.Config.ReadTimeout = 15 * time.Second
	healthyServer.Config.WriteTimeout = 15 * time.Second
	healthyServer.Config.IdleTimeout = 60 * time.Second
	healthyServer.Start()
	t.Cleanup(healthyServer.Close)
	healthy := dialTransport(t, ctx, transportEndpoint(healthyServer), second.users[1], nil)
	healthyCtx, healthyCancel := context.WithCancel(ctx)
	healthyFrames := make(chan struct{}, 1)
	healthyDone := make(chan struct{})
	go func() {
		defer close(healthyDone)
		for {
			_, _, err := healthy.Read(healthyCtx)
			if err != nil {
				return
			}
			select {
			case healthyFrames <- struct{}{}:
			default:
			}
		}
	}()
	t.Cleanup(func() {
		healthyCancel()
		_ = healthy.CloseNow()
		<-healthyDone
	})
	for range 4 {
		time.Sleep(4 * time.Second)
		for {
			select {
			case <-healthyFrames:
			default:
				goto heartbeat
			}
		}
	heartbeat:
		if err := healthy.Write(ctx, websocket.MessageText, []byte(`{"type":"heartbeat"}`)); err != nil {
			t.Fatalf("heartbeat after HTTP deadline: %v", err)
		}
		select {
		case <-healthyFrames:
		case <-time.After(time.Second):
			t.Fatal("healthy websocket stopped publishing after heartbeat")
		}
	}

	// Let the ordinary bomb fire and expire, replay its exact cursor, then stop
	// the actor before inspecting state. The replay cannot place a second bomb.
	bomber := dialTransport(t, ctx, endpoint, first.users[0], nil)
	if err := bomber.Write(ctx, websocket.MessageText, []byte(`{"type":"bomb","cursor":900}`)); err != nil {
		t.Fatal(err)
	}
	seenBomb := false
	var lastSequence uint64
	var lastAtUS int64
	bombDeadline, bombCancel := context.WithTimeout(ctx, 6*time.Second)
	defer bombCancel()
	for {
		_, body, err := bomber.Read(bombDeadline)
		if err != nil {
			t.Fatalf("wait bomb lifecycle: %v", err)
		}
		var snapshot struct {
			Sequence uint64            `json:"sequence"`
			AtUS     int64             `json:"at_us"`
			Bombs    []json.RawMessage `json:"bombs"`
		}
		if err := json.Unmarshal(body, &snapshot); err != nil {
			t.Fatal(err)
		}
		if len(snapshot.Bombs) != 0 {
			seenBomb = true
			continue
		}
		if seenBomb {
			lastSequence, lastAtUS = snapshot.Sequence, snapshot.AtUS
			break
		}
	}
	if err := bomber.Write(ctx, websocket.MessageText, []byte(`{"type":"bomb","cursor":900}`)); err != nil {
		t.Fatal(err)
	}
	replayDeadline, replayCancel := context.WithTimeout(ctx, 3*time.Second)
	defer replayCancel()
	for {
		_, body, err := bomber.Read(replayDeadline)
		if err != nil {
			t.Fatalf("wait replay receipt: %v", err)
		}
		var snapshot struct {
			Sequence  uint64            `json:"sequence"`
			AtUS      int64             `json:"at_us"`
			Bombs     []json.RawMessage `json:"bombs"`
			Equipment struct {
				Action struct {
					Cursor uint64 `json:"cursor"`
				} `json:"action"`
			} `json:"equipment"`
		}
		if err := json.Unmarshal(body, &snapshot); err != nil {
			t.Fatal(err)
		}
		if snapshot.Sequence <= lastSequence && snapshot.AtUS <= lastAtUS {
			continue
		}
		if len(snapshot.Bombs) != 0 || snapshot.Equipment.Action.Cursor != 900 {
			t.Fatalf("replay snapshot bombs=%d action_cursor=%d", len(snapshot.Bombs), snapshot.Equipment.Action.Cursor)
		}
		break
	}
	_ = bomber.CloseNow()
	time.Sleep(100 * time.Millisecond)
	first.actor.Stop()
	if got := first.actor.IntegrationAction(first.users[0].profileID).Cursor; got != 900 {
		t.Fatalf("bomb acknowledgement=%d", got)
	}
	if got := first.actor.IntegrationBombCount(); got != 0 {
		t.Fatalf("replayed bomb remained/was recreated: %d", got)
	}
}

func TestIntegrationTransportTypedAdmissionRejectsRevokedQueuedInput(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	app, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	match := startTransportMatch(t, app, "Typed Admission")
	// Stop the owner loop after real match/session admission, then control one
	// Step so the queued old view is revoked before actor-side application.
	match.actor.Stop()
	first, err := app.sessions.Attach(ctx, match.users[0].sessionID)
	if err != nil || !first.Admission().Active() {
		t.Fatalf("first attach=%+v err=%v", first, err)
	}
	if !match.actor.IntegrationSubmit(matchapp.IntegrationInput{ProfileID: match.users[0].profileID, SessionID: match.users[0].sessionID, Controller: first.Admission(), ControllerBound: true, Kind: "move", Direction: "right", Pressed: true, Cursor: 1}) {
		t.Fatal("actor input busy")
	}
	if err := app.sessions.Detach(ctx, first); err != nil {
		t.Fatal(err)
	}
	replacement, err := app.sessions.Attach(ctx, match.users[0].sessionID)
	if err != nil || !replacement.Admission().Active() || first.Admission().Active() {
		t.Fatalf("replacement=%+v first-active=%t err=%v", replacement, first.Admission().Active(), err)
	}
	match.actor.IntegrationStepNow()
	if got := match.actor.IntegrationCursor(match.users[0].profileID); got != 0 {
		t.Fatalf("revoked queued input advanced cursor=%d", got)
	}
	if err := app.sessions.Detach(ctx, replacement); err != nil {
		t.Fatal(err)
	}
}
