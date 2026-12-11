//go:build integration

package room

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	application "github.com/Stasyamba/BombersOpensource/server/internal/app"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/match"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/Stasyamba/BombersOpensource/server/internal/game"
	domainprofile "github.com/Stasyamba/BombersOpensource/server/internal/profile"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/energy"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/preparation"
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

type readyLockContext struct {
	context.Context
	armed   atomic.Bool
	entered chan struct{}
	release chan struct{}
}

func (ctx *readyLockContext) Err() error {
	if ctx.armed.CompareAndSwap(true, false) {
		close(ctx.entered)
		select {
		case <-ctx.release:
		case <-ctx.Context.Done():
		}
	}
	return ctx.Context.Err()
}

type readyLockReader struct{ *gatedHTTPActivityReads }

func (r readyLockReader) Read(ctx context.Context, profileID string) (domainprofile.Snapshot, error) {
	profile, err := r.gatedHTTPActivityReads.Read(ctx, profileID)
	if gate, ok := ctx.(*readyLockContext); ok && err == nil {
		gate.armed.Store(true)
	}
	return profile, err
}

func TestIntegrationRooms_ReadyCannotReserveAfterLeave(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	runtime, err := newRuntimeFixtureWith(ctx, db.url, "../../../..", appClock{}, readyLockReader{&gatedHTTPActivityReads{url: db.url}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(runtime.Close)
	for _, test := range []struct {
		name   string
		rejoin bool
	}{
		{name: "room deleted"},
		{name: "same room rejoined", rejoin: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			login, err := runtime.sessions.Login(ctx, session.LoginRequest{Nickname: "Ready " + test.name})
			if err != nil {
				t.Fatal(err)
			}
			room, err := runtime.CreateRoom(ctx, login.Token, application.CreateRoomCommand{LocationCode: "fields", Capacity: 2})
			if err != nil {
				t.Fatal(err)
			}
			if test.rejoin {
				other, err := runtime.sessions.Login(ctx, session.LoginRequest{Nickname: "Ready Remaining"})
				if err != nil {
					t.Fatal(err)
				}
				if err := runtime.JoinRoom(ctx, other.Token, application.JoinRoomCommand{RoomID: room.ID}); err != nil {
					t.Fatal(err)
				}
			}
			readyCtx := &readyLockContext{Context: ctx, entered: make(chan struct{}), release: make(chan struct{})}
			result := make(chan error, 1)
			go func() { result <- runtime.ReadyProfile(readyCtx, login.Token) }()
			select {
			case <-readyCtx.entered:
			case <-ctx.Done():
				t.Fatal("Ready never reached the lobby lock")
			}
			err = runtime.LeaveRoom(ctx, login.Token, false)
			if err == nil && test.rejoin {
				err = runtime.JoinRoom(ctx, login.Token, application.JoinRoomCommand{RoomID: room.ID})
			}
			close(readyCtx.release)
			if err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-result:
				if !errors.Is(err, application.ErrRoomRequired) {
					t.Fatalf("late Ready result = %v", err)
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			if _, found := runtime.rooms.Room(room.ID); found != test.rejoin {
				t.Fatalf("room exists=%t, want %t", found, test.rejoin)
			}
			runtime.mu.Lock()
			attempt := runtime.attempts[room.ID]
			prepared := attempt != nil && attempt.matchID != ""
			runtime.mu.Unlock()
			var reservations int
			if err := db.conn.QueryRow(ctx, "SELECT count(*) FROM energy_reservations WHERE profile_id=$1", login.Profile.ID).Scan(&reservations); err != nil {
				t.Fatal(err)
			}
			if prepared || reservations != 0 {
				t.Fatalf("late Ready recreated preparation: prepared=%v reservations=%d", prepared, reservations)
			}
		})
	}
}

type gatedStartStore struct {
	*preparation.Store
	allowResolution bool
	uncommitted     bool
	inputs          []preparation.StartInput
}

func (store *gatedStartStore) Start(ctx context.Context, input preparation.StartInput) (preparation.StartReceipt, error) {
	store.inputs = append(store.inputs, input)
	if store.uncommitted && len(store.inputs) == 1 {
		return preparation.StartReceipt{}, operation.ErrOutcomeUnknown
	}
	return store.Store.Start(ctx, input)
}

func (store *gatedStartStore) ResolveStart(ctx context.Context, input preparation.StartInput) (preparation.StartReceipt, error) {
	if !store.allowResolution {
		return preparation.StartReceipt{}, errors.New("temporary receipt read failure")
	}
	return store.Store.ResolveStart(ctx, input)
}

func TestIntegrationRooms_UnknownStartKeepsCountdownUntilResolution(t *testing.T) {
	for _, test := range []struct {
		name      string
		committed bool
	}{
		{name: "lost reply after COMMIT", committed: true},
		{name: "uncommitted start rejected on replay"},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			db := newGearDatabase(t, ctx)
			runtime, err := newRuntimeFixture(ctx, db.url, "../../../..")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(runtime.Close)

			login := func(name string) session.LoginResult {
				t.Helper()
				result, err := runtime.sessions.Login(ctx, session.LoginRequest{Nickname: name})
				if err != nil {
					t.Fatal(err)
				}
				return result
			}
			first, second, third := login("Start Host"), login("Start Guest"), login("Start Late")
			room, err := runtime.CreateRoom(ctx, first.Token, application.CreateRoomCommand{LocationCode: "fields", Capacity: 3})
			if err != nil {
				t.Fatal(err)
			}
			if err := runtime.JoinRoom(ctx, second.Token, application.JoinRoomCommand{RoomID: room.ID}); err != nil {
				t.Fatal(err)
			}
			for _, participant := range []session.LoginResult{first, second} {
				if err := runtime.ReadyProfile(ctx, participant.Token); err != nil {
					t.Fatal(err)
				}
			}

			runtime.mu.Lock()
			gatherRevision := runtime.attempts[room.ID].revision
			runtime.mu.Unlock()
			runtime.beginCountdown(room.ID, gatherRevision)
			runtime.mu.Lock()
			attempt := runtime.attempts[room.ID]
			profiles, countdownRevision := sortedReady(attempt.ready), attempt.revision
			var lost atomic.Bool
			ops := operation.NewForIntegrationTests(runtime.pool, operation.IntegrationFaults{AfterCommit: func(context.Context, int) error {
				if test.committed && lost.CompareAndSwap(false, true) {
					return operation.ErrCommitResponseLost
				}
				return nil
			}})
			store := &gatedStartStore{Store: preparation.New(ops, energy.New(ops)), uncommitted: !test.committed}
			runtime.preparation = store
			runtime.mu.Unlock()
			runtime.commitStart(room.ID, countdownRevision, game.World{}, profiles)

			runtime.mu.Lock()
			pending, phase := attempt.pendingStart, attempt.phase
			leaveOnExpiry := runtime.releaseBeforeLeaveLocked(ctx, room.ID, first.Profile.ID)
			runtime.mu.Unlock()
			if pending == nil || phase != "countdown" || !errors.Is(leaveOnExpiry, application.ErrBusy) {
				t.Fatalf("pending start lost countdown fence: phase=%s pending=%t cleanup=%v", phase, pending != nil, leaveOnExpiry)
			}
			roomView, _ := runtime.rooms.Room(room.ID)
			if roomView.Started {
				t.Fatal("unresolved start appeared as playing")
			}
			if err := runtime.LeaveRoom(ctx, second.Token, false); !errors.Is(err, application.ErrBusy) {
				t.Fatalf("Leave during unresolved start = %v", err)
			}
			if err := runtime.JoinRoom(ctx, third.Token, application.JoinRoomCommand{RoomID: room.ID}); !errors.Is(err, application.ErrMatchStarted) {
				t.Fatalf("Join during unresolved start = %v", err)
			}
			if !test.committed {
				if _, err := db.conn.Exec(ctx, "UPDATE profiles SET version=version+1 WHERE id=$1", first.Profile.ID); err != nil {
					t.Fatal(err)
				}
			}

			runtime.mu.Lock()
			store.allowResolution = true
			runtime.mu.Unlock()
			runtime.retryStart(room.ID, pending)
			runtime.retryStart(room.ID, pending)
			runtime.mu.Lock()
			phase, active, stillPending, readyCount := attempt.phase, attempt.actor, attempt.pendingStart, len(attempt.ready)
			writes := append([]preparation.StartInput(nil), store.inputs...)
			runtime.mu.Unlock()

			var dbPhase string
			var startedAt *time.Time
			var receipts, committed, released int
			for _, query := range []struct {
				sql  string
				arg  string
				dest []any
			}{
				{"SELECT state,started_at FROM matches WHERE id=$1", pending.input.MatchID, []any{&dbPhase, &startedAt}},
				{"SELECT count(*) FROM operations WHERE operation_key=$1", pending.input.Operation.OperationKey, []any{&receipts}},
				{"SELECT count(*) FILTER (WHERE state='committed'),count(*) FILTER (WHERE state='released') FROM energy_reservations WHERE match_id=$1", pending.input.MatchID, []any{&committed, &released}},
			} {
				if err := db.conn.QueryRow(ctx, query.sql, query.arg).Scan(query.dest...); err != nil {
					t.Fatal(err)
				}
			}
			if stillPending != nil {
				t.Fatal("start remained pending after a conclusive outcome")
			}
			if test.committed {
				if !lost.Load() || phase != "playing" || active == nil || dbPhase != "running" || startedAt == nil ||
					!startedAt.Equal(pending.input.StartedAt.Truncate(time.Microsecond)) || receipts != 1 || committed != 2 || released != 0 || len(writes) != 1 {
					t.Fatalf("resolved commit phase=%s/%s actor=%t start=%v wanted=%v receipts=%d committed=%d released=%d writes=%d",
						phase, dbPhase, active != nil, startedAt, pending.input.StartedAt, receipts, committed, released, len(writes))
				}
			} else {
				if phase != "lobby" || active != nil || readyCount != 0 || dbPhase != "preparing" || startedAt != nil ||
					receipts != 0 || committed != 0 || released != 2 || len(writes) != 2 ||
					!writes[0].StartedAt.Equal(writes[1].StartedAt) || writes[0].Operation.OperationKey != writes[1].Operation.OperationKey {
					t.Fatalf("rejected commit phase=%s/%s actor=%t ready=%d start=%v receipts=%d committed=%d released=%d writes=%d",
						phase, dbPhase, active != nil, readyCount, startedAt, receipts, committed, released, len(writes))
				}
			}
		})
	}
}

type startVersionGate struct {
	CoordinatorProfileReader
	available atomic.Bool
	failures  atomic.Int32
}

func (r *startVersionGate) Version(ctx context.Context, profileID string) (int64, error) {
	if !r.available.Load() {
		r.failures.Add(1)
		return 0, context.DeadlineExceeded
	}
	return r.CoordinatorProfileReader.Version(ctx, profileID)
}

func TestIntegrationRooms_RetryCountdownAfterVersionReadFailure(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	runtime, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(runtime.Close)

	host, err := runtime.sessions.Login(ctx, session.LoginRequest{Nickname: "Version Host"})
	if err != nil {
		t.Fatal(err)
	}
	guest, err := runtime.sessions.Login(ctx, session.LoginRequest{Nickname: "Version Guest"})
	if err != nil {
		t.Fatal(err)
	}
	room, err := runtime.CreateRoom(ctx, host.Token, application.CreateRoomCommand{LocationCode: "fields", Capacity: 2})
	if err != nil {
		t.Fatal(err)
	}
	if err := runtime.JoinRoom(ctx, guest.Token, application.JoinRoomCommand{RoomID: room.ID}); err != nil {
		t.Fatal(err)
	}
	for _, player := range []session.LoginResult{host, guest} {
		if err := runtime.ReadyProfile(ctx, player.Token); err != nil {
			t.Fatal(err)
		}
	}

	runtime.mu.Lock()
	gatherRevision := runtime.attempts[room.ID].revision
	runtime.mu.Unlock()
	runtime.beginCountdown(room.ID, gatherRevision)
	runtime.mu.Lock()
	attempt := runtime.attempts[room.ID]
	// Invoke the deadline directly and invalidate the original timer so only
	// the continuation scheduled by a failed version read can finish it.
	attempt.revision++
	revision, profiles, matchID := attempt.revision, sortedReady(attempt.ready), attempt.matchID
	reader := &startVersionGate{CoordinatorProfileReader: runtime.profileReader}
	runtime.profileReader = reader
	runtime.mu.Unlock()

	runtime.commitStart(room.ID, revision, game.World{}, profiles)
	runtime.mu.Lock()
	phase, stillPending, readyCount := attempt.phase, attempt.pendingStart, len(attempt.ready)
	runtime.mu.Unlock()
	if phase != "countdown" || stillPending != nil || readyCount != 2 || reader.failures.Load() == 0 {
		t.Fatalf("failed version read left phase=%s pending=%t ready=%d failures=%d", phase, stillPending != nil, readyCount, reader.failures.Load())
	}
	var startReceipts int
	if err := db.conn.QueryRow(ctx, "SELECT count(*) FROM operations WHERE operation_key=$1", "room:start:"+matchID).Scan(&startReceipts); err != nil {
		t.Fatal(err)
	}
	if startReceipts != 0 {
		t.Fatal("version read failure wrote a start operation")
	}

	reader.available.Store(true)
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		runtime.mu.Lock()
		actor, phase := attempt.actor, attempt.phase
		runtime.mu.Unlock()
		if phase == "playing" && actor != nil && actor.MatchID() == matchID {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("countdown did not recover: phase=%s: %v", phase, ctx.Err())
		case <-ticker.C:
		}
	}
	var state string
	var committed int
	if err := db.conn.QueryRow(ctx, "SELECT state,(SELECT count(*) FROM energy_reservations WHERE match_id=$1 AND state='committed') FROM matches WHERE id=$1", matchID).Scan(&state, &committed); err != nil {
		t.Fatal(err)
	}
	if state != "running" || committed != 2 {
		t.Fatalf("durable match=%s committed reservations=%d", state, committed)
	}
}
