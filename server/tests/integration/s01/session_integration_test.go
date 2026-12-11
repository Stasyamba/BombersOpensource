//go:build integration

package s01_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app/ownership"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	"github.com/Stasyamba/BombersOpensource/server/internal/identity"
	"github.com/Stasyamba/BombersOpensource/server/internal/identity/nickname"
	domain "github.com/Stasyamba/BombersOpensource/server/internal/profile"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	storagepool "github.com/Stasyamba/BombersOpensource/server/internal/storage/pool"
	profilestore "github.com/Stasyamba/BombersOpensource/server/internal/storage/profile"
	sessionstore "github.com/Stasyamba/BombersOpensource/server/internal/storage/session"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"go.uber.org/goleak"
)

const (
	databasePrefix    = "bombers_s01_"
	runtimeGeneration = int64(7)
)

var errPreparedRollback = errors.New("s01 controlled rollback after prepared profile and session")

type fixture struct {
	Version               string `json:"version"`
	TokenBytes            int    `json:"token_bytes"`
	HeartbeatSeconds      int    `json:"heartbeat_seconds"`
	InactivityUS          int64  `json:"inactivity_microseconds"`
	FirstExpiredUS        int64  `json:"first_expired_microseconds"`
	TokenHash             string `json:"token_hash"`
	ActiveSessionError    string `json:"active_session_error"`
	ConnectionActiveError string `json:"connection_active_error"`
	Operation             struct {
		KeyPrefix     string `json:"key_prefix"`
		HashDomain    string `json:"hash_domain"`
		Kind          string `json:"kind"`
		OutcomeStatus string `json:"outcome_status"`
		OutboxType    string `json:"outbox_type"`
	} `json:"operation"`
	Starter struct {
		Experience        int64    `json:"experience"`
		Level             int16    `json:"level"`
		Gold              int64    `json:"gold"`
		Crystal           int64    `json:"crystal"`
		Premium           int64    `json:"premium"`
		Energy            int64    `json:"energy"`
		OwnedCharacters   []string `json:"owned_characters"`
		SelectedCharacter string   `json:"selected_character"`
	} `json:"starter"`
}

type temporaryDatabase struct {
	admin *pgx.Conn
	conn  *pgx.Conn
	name  string
	url   string
}

func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}

func TestIntegrationS01NicknameInputsAreD04Valid(t *testing.T) {
	tests := []struct {
		name string
		raw  string
	}{
		{name: "initial_login", raw: "Бомбер"},
		{name: "occupied_nickname", raw: "Занятый ник"},
		{name: "occupied_nickname_fold", raw: "занятый ник"},
		{name: "occupied_channel", raw: "Занятый канал"},
		{name: "rollback", raw: "Откат"},
		{name: "random_source", raw: "Случайность"},
		{name: "boundary_29999", raw: "Граница 29999"},
		{name: "boundary_30", raw: "Граница 30"},
		{name: "boundary_late", raw: "Граница поздно"},
		{name: "first_deadline", raw: "Первый срок"},
		{name: "second_deadline", raw: "Второй срок"},
		{name: "deadline_race", raw: "Гонка срока"},
		{name: "idle_heartbeat", raw: "Неподвижный"},
		{name: "authenticated_activity", raw: "Запрос"},
		{name: "resume", raw: "Возврат"},
		{name: "relogin", raw: "Повторный вход"},
		{name: "relogin_fold", raw: "повторный вход"},
		{name: "stale_proof", raw: "Старое доказательство"},
		{name: "lost_ownership", raw: "Потерянное владение"},
		{name: "old_generation", raw: "Старая эпоха процесса"},
		{name: "live_ownership", raw: "Живое владение"},
		{name: "stopped_ownership", raw: "Остановленное владение"},
		{name: "recovery_gate", raw: "Восстановление"},
		{name: "manager_stop", raw: "Остановка"},
		{name: "after_stop", raw: "После остановки"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_ = validLoginRequest(t, test.raw)
		})
	}
}

func TestIntegrationS01OwnershipFixturesRefreshOnlyHealthyProof(t *testing.T) {
	clock := newManualClock(time.Now())
	healthy := validOwnership(clock)
	initial := healthy.Snapshot()
	clock.Advance(30 * time.Second)
	refreshed := healthy.Snapshot()
	if !refreshed.ValidAt(clock.Now()) || !refreshed.LastProof.Equal(clock.Now()) || !refreshed.LastProof.After(initial.LastProof) {
		t.Fatalf("healthy ownership did not refresh with controlled clock: initial=%+v refreshed=%+v now=%v", initial, refreshed, clock.Now())
	}

	stale := ownership.ReadyState{InstanceID: uuid(1), Generation: runtimeGeneration, LastProof: clock.Now().Add(-ownership.MaximumProofAge - time.Nanosecond), Ready: true}
	static := &mutableOwnership{state: stale}
	clock.Advance(30 * time.Second)
	if got := static.Snapshot(); got != stale || got.ValidAt(clock.Now()) {
		t.Fatalf("explicit stale ownership was refreshed: got=%+v want=%+v", got, stale)
	}
}

func TestIntegrationS01K01ConcurrentLoginOneProfileGiftReceiptAndControl(t *testing.T) {
	f, ctx, database := setup(t, true)
	clock := newManualClock(time.Now())
	pool := openPool(t, ctx, database.url)
	operations := operation.New(pool)
	manager := newManagerWith(t, clock, true, validOwnership(clock), operations, newProfileReader(pool), &tokens{})

	start := make(chan struct{})
	type reply struct {
		result session.LoginResult
		err    error
	}
	replies := make(chan reply, 2)
	request := validLoginRequest(t, "Бомбер")
	var ready sync.WaitGroup
	ready.Add(2)
	for range 2 {
		go func() {
			ready.Done()
			<-start
			result, err := manager.Login(ctx, request)
			replies <- reply{result: result, err: err}
		}()
	}
	ready.Wait()
	close(start)
	first, second := <-replies, <-replies
	if (first.err == nil) == (second.err == nil) {
		t.Fatalf("concurrent login errors=(%v,%v), want one success and ErrSessionActive", first.err, second.err)
	}
	accepted, refused := first, second
	if accepted.err != nil {
		accepted, refused = second, first
	}
	if !errors.Is(refused.err, session.ErrSessionActive) {
		t.Fatalf("second active login error=%v, want ErrSessionActive", refused.err)
	}

	assertStarterAndSingleGift(t, ctx, database.conn, accepted.result, f)
	assertD03LoginReceipt(t, ctx, database.conn, operations, accepted.result, f)
	assertNoRawTokenDurable(t, ctx, database.conn, accepted.result.Token)

	firstConnection := mustAttach(t, ctx, manager, accepted.result.SessionID)
	clock.Advance(20 * time.Second)
	if _, err := manager.Attach(ctx, accepted.result.SessionID); !errors.Is(err, session.ErrConnectionActive) {
		t.Fatalf("second control channel error=%v, want ErrConnectionActive", err)
	}
	if err := manager.Activity(ctx, firstConnection, session.AuthenticatedRequest); err != nil {
		t.Fatalf("first control remains usable after refusal: %v", err)
	}
	clock.Advance(30 * time.Second)
	if expired, err := manager.Expire(ctx); err != nil || len(expired) != 0 {
		t.Fatalf("refusal displaced first channel or failed to extend deadline: expirations=%v error=%v", expired, err)
	}
	assertActiveSession(t, ctx, database.conn, accepted.result.SessionID, accepted.result.Profile.ID)
}

func TestIntegrationS01K01DelayedSessionActiveDoesNotExtendOriginalDeadline(t *testing.T) {
	_, ctx, database := setup(t, true)
	clock := newManualClock(time.Now())
	manager := newManager(t, ctx, database.url, clock, true)
	login := mustLogin(t, ctx, manager, "Занятый ник")
	connection := mustAttach(t, ctx, manager, login.SessionID)
	started := clock.Now()

	clock.Advance(20 * time.Second)
	if _, err := manager.Login(ctx, validLoginRequest(t, "занятый ник")); !errors.Is(err, session.ErrSessionActive) {
		t.Fatalf("delayed duplicate Login error=%v, want ErrSessionActive", err)
	}
	clock.Advance(10 * time.Second)
	if err := manager.Activity(ctx, connection, session.ActivityKind(255)); !errors.Is(err, session.ErrInvalidActivity) {
		t.Fatalf("original controller at exact deadline error=%v, want ErrInvalidActivity", err)
	}
	clock.Advance(time.Microsecond)
	expired, err := manager.Expire(ctx)
	if err != nil {
		t.Fatalf("Expire after delayed duplicate Login: %v", err)
	}
	assertOneExpiration(t, expired, login, started.Add(session.InactivityTimeout))
	if repeated, err := manager.Expire(ctx); err != nil || len(repeated) != 0 {
		t.Fatalf("repeated expiry after duplicate Login=(%v,%v), want empty/nil", repeated, err)
	}
}

func TestIntegrationS01K01DelayedConnectionActiveDoesNotExtendOriginalDeadline(t *testing.T) {
	_, ctx, database := setup(t, true)
	clock := newManualClock(time.Now())
	manager := newManager(t, ctx, database.url, clock, true)
	login := mustLogin(t, ctx, manager, "Занятый канал")
	first := mustAttach(t, ctx, manager, login.SessionID)
	started := clock.Now()

	clock.Advance(20 * time.Second)
	if _, err := manager.Attach(ctx, login.SessionID); !errors.Is(err, session.ErrConnectionActive) {
		t.Fatalf("delayed second Attach error=%v, want ErrConnectionActive", err)
	}
	clock.Advance(10 * time.Second)
	if _, err := manager.Attach(ctx, login.SessionID); !errors.Is(err, session.ErrConnectionActive) {
		t.Fatalf("second Attach at exact original deadline error=%v, want ErrConnectionActive", err)
	}
	if err := manager.Activity(ctx, first, session.ActivityKind(255)); !errors.Is(err, session.ErrInvalidActivity) {
		t.Fatalf("original controller after refused Attach error=%v, want ErrInvalidActivity", err)
	}
	clock.Advance(time.Microsecond)
	expired, err := manager.Expire(ctx)
	if err != nil {
		t.Fatalf("Expire after delayed second Attach: %v", err)
	}
	assertOneExpiration(t, expired, login, started.Add(session.InactivityTimeout))
	if repeated, err := manager.Expire(ctx); err != nil || len(repeated) != 0 {
		t.Fatalf("repeated expiry after second Attach=(%v,%v), want empty/nil", repeated, err)
	}
}

func TestIntegrationS01K01D03RollbackAfterPreparedProfileAndSession(t *testing.T) {
	f, ctx, database := setup(t, true)
	clock := newManualClock(time.Now())
	rawToken := bytes.Repeat([]byte{0xa5}, f.TokenBytes)
	prepared := false
	var preparedErr error
	pool := openPool(t, ctx, database.url)
	operations := operation.NewForIntegrationTests(pool, operation.IntegrationFaults{
		BeforeCommit: func(ctx context.Context, tx pgx.Tx, attempt int) error {
			prepared = true
			preparedErr = inspectPreparedLogin(ctx, tx, rawToken, f, attempt)
			return errPreparedRollback
		},
	})
	manager := newManagerWith(t, clock, true, validOwnership(clock), operations, newProfileReader(pool), bytes.NewReader(rawToken))

	_, err := manager.Login(ctx, validLoginRequest(t, "Откат"))
	if !prepared {
		t.Fatal("D03 BeforeCommit hook was not reached after profile and session staging")
	}
	if preparedErr != nil {
		t.Fatalf("prepared D03 transaction is incomplete: %v", preparedErr)
	}
	if !errors.Is(err, errPreparedRollback) {
		t.Fatalf("login rollback error=%v, want controlled D03 sentinel", err)
	}
	assertLoginRowCounts(t, ctx, database.conn, loginRowCounts{})
	assertNoRawTokenDurable(t, ctx, database.conn, rawToken)
}

func TestIntegrationS01CancelledLoginReconcilesCommittedSession(t *testing.T) {
	_, ctx, db := setup(t, true)
	clock := newManualClock(time.Now())
	pool := openPool(t, ctx, db.url)
	var loseReply context.CancelFunc
	ops := operation.NewForIntegrationTests(pool, operation.IntegrationFaults{AfterCommit: func(context.Context, int) error {
		if loseReply == nil {
			return nil
		}
		cancel := loseReply
		loseReply = nil
		cancel()
		return operation.ErrCommitResponseLost
	}})
	manager := newManagerWith(t, clock, true, validOwnership(clock), ops, profilestore.NewReader(pool, profilestore.New()), &tokens{})
	for _, tc := range []struct {
		name     string
		external bool
		known    bool
	}{
		{name: "First Nickname"},
		{name: "Known Nickname", known: true},
		{name: "First Verified", external: true},
		{name: "Known Verified", external: true, known: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			login := func(loginCtx context.Context) (session.LoginResult, error) {
				if tc.external {
					return manager.LoginExternal(loginCtx, identity.External{Provider: "test-authority", Subject: tc.name}, tc.name, nil)
				}
				return manager.Login(loginCtx, validLoginRequest(t, tc.name))
			}
			var known string
			if tc.known {
				first, err := login(ctx)
				if err != nil {
					t.Fatal(err)
				}
				known = first.Profile.ID
				clock.Advance(session.InactivityTimeout + time.Microsecond)
				if _, err := manager.Expire(ctx); err != nil {
					t.Fatal(err)
				}
			}

			request, cancel := context.WithCancel(ctx)
			defer cancel()
			loseReply = cancel
			result, err := login(request)
			if !errors.Is(err, context.Canceled) || result.SessionID != "" || loseReply != nil {
				t.Fatalf("cancelled login = %+v, %v", result, err)
			}
			next, err := login(ctx)
			if err != nil || known != "" && next.Profile.ID != known {
				t.Fatalf("repeat login = %+v, %v", next, err)
			}
			var sessionCount, activeCount, gifts int
			if err := db.conn.QueryRow(ctx, "SELECT count(*), count(*) FILTER (WHERE ended_at IS NULL) FROM sessions WHERE profile_id=$1", next.Profile.ID).Scan(&sessionCount, &activeCount); err != nil {
				t.Fatal(err)
			}
			if err := db.conn.QueryRow(ctx, "SELECT count(*) FROM outbox_events WHERE profile_id=$1 AND type='profile.created'", next.Profile.ID).Scan(&gifts); err != nil {
				t.Fatal(err)
			}
			wantSessions := 2
			if tc.known {
				wantSessions++
			}
			if sessionCount != wantSessions || activeCount != 1 || gifts != 1 {
				t.Fatalf("durable sessions/active/gifts = %d/%d/%d want %d/1/1", sessionCount, activeCount, gifts, wantSessions)
			}
			clock.Advance(session.InactivityTimeout + time.Microsecond)
			if _, err := manager.Expire(ctx); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestIntegrationS01K01TokenSourceFailuresLeaveNoState(t *testing.T) {
	tests := []struct {
		name   string
		reader io.Reader
		want   error
	}{
		{name: "short_read", reader: bytes.NewReader(bytes.Repeat([]byte{0x31}, session.TokenBytes-1)), want: io.ErrUnexpectedEOF},
		{name: "source_error", reader: errorReader{err: errRandomSource}, want: errRandomSource},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, ctx, database := setup(t, true)
			clock := newManualClock(time.Now())
			pool := openPool(t, ctx, database.url)
			manager := newManagerWith(t, clock, true, validOwnership(clock), operation.New(pool), newProfileReader(pool), test.reader)
			_, err := manager.Login(ctx, validLoginRequest(t, "Случайность"))
			if !errors.Is(err, test.want) {
				t.Fatalf("token source error=%v, want %v", err, test.want)
			}
			assertLoginRowCounts(t, ctx, database.conn, loginRowCounts{})
		})
	}
}

func TestIntegrationS01K02ExactInactivityBoundaries(t *testing.T) {
	tests := []struct {
		name           string
		nickname       string
		advance        time.Duration
		activityErr    error
		wantExpiration bool
	}{
		{name: "29_999_seconds_is_active", nickname: "Граница 29999", advance: 29*time.Second + 999*time.Millisecond},
		{name: "exactly_30_seconds_is_active", nickname: "Граница 30", advance: 30 * time.Second},
		{name: "30_000_001_microseconds_expires_before_activity", nickname: "Граница поздно", advance: 30*time.Second + time.Microsecond, activityErr: session.ErrExpired, wantExpiration: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, ctx, database := setup(t, true)
			clock := newManualClock(time.Now())
			manager := newManager(t, ctx, database.url, clock, true)
			login := mustLogin(t, ctx, manager, test.nickname)
			connection := mustAttach(t, ctx, manager, login.SessionID)
			started := clock.Now()
			clock.Advance(test.advance)
			err := manager.Activity(ctx, connection, session.ApplicationHeartbeat)
			if !errors.Is(err, test.activityErr) {
				t.Fatalf("Activity after %v error=%v, want %v", test.advance, err, test.activityErr)
			}
			expired, expireErr := manager.Expire(ctx)
			if expireErr != nil {
				t.Fatalf("Expire after %v: %v", test.advance, expireErr)
			}
			if !test.wantExpiration {
				if len(expired) != 0 {
					t.Fatalf("Expire after accepted boundary returned %v, want none", expired)
				}
				return
			}
			assertOneExpiration(t, expired, login, started.Add(session.InactivityTimeout))
			if repeated, err := manager.Expire(ctx); err != nil || len(repeated) != 0 {
				t.Fatalf("repeated expiry=(%v,%v), want empty/nil", repeated, err)
			}
			assertEndedSession(t, ctx, database.conn, login.SessionID, "timeout")
		})
	}
}

func TestIntegrationS01K02DifferentLogicalDeadlinesAndRepeatedExpiry(t *testing.T) {
	_, ctx, database := setup(t, true)
	clock := newManualClock(time.Now())
	manager := newManager(t, ctx, database.url, clock, true)
	first := mustLogin(t, ctx, manager, "Первый срок")
	firstStarted := clock.Now()
	clock.Advance(10 * time.Second)
	second := mustLogin(t, ctx, manager, "Второй срок")
	secondStarted := clock.Now()

	clock.Advance(20*time.Second + time.Microsecond)
	expired, err := manager.Expire(ctx)
	if err != nil {
		t.Fatalf("first logical expiry: %v", err)
	}
	assertOneExpiration(t, expired, first, firstStarted.Add(session.InactivityTimeout))
	assertActiveSession(t, ctx, database.conn, second.SessionID, second.Profile.ID)
	if repeated, err := manager.Expire(ctx); err != nil || len(repeated) != 0 {
		t.Fatalf("repeated first expiry=(%v,%v), want empty/nil", repeated, err)
	}

	clock.Advance(10 * time.Second)
	expired, err = manager.Expire(ctx)
	if err != nil {
		t.Fatalf("second logical expiry: %v", err)
	}
	assertOneExpiration(t, expired, second, secondStarted.Add(session.InactivityTimeout))
}

func TestIntegrationS01K02LateActivityRacesExpiryWithoutResurrection(t *testing.T) {
	_, ctx, database := setup(t, true)
	clock := newManualClock(time.Now())
	manager := newManager(t, ctx, database.url, clock, true)
	login := mustLogin(t, ctx, manager, "Гонка срока")
	connection := mustAttach(t, ctx, manager, login.SessionID)
	started := clock.Now()
	clock.Advance(30*time.Second + time.Microsecond)

	const callers = 8
	start := make(chan struct{})
	type expiryReply struct {
		expirations []session.Expiration
		err         error
	}
	activities := make(chan error, callers)
	expiries := make(chan expiryReply, callers)
	var ready sync.WaitGroup
	ready.Add(callers * 2)
	for range callers {
		go func() {
			ready.Done()
			<-start
			activities <- manager.Activity(ctx, connection, session.AuthenticatedRequest)
		}()
		go func() {
			ready.Done()
			<-start
			got, err := manager.Expire(ctx)
			expiries <- expiryReply{expirations: got, err: err}
		}()
	}
	ready.Wait()
	close(start)
	for range callers {
		if err := <-activities; !errors.Is(err, session.ErrExpired) {
			t.Fatalf("late racing Activity error=%v, want ErrExpired", err)
		}
	}
	var emitted []session.Expiration
	for range callers {
		reply := <-expiries
		if reply.err != nil {
			t.Fatalf("racing Expire: %v", reply.err)
		}
		emitted = append(emitted, reply.expirations...)
	}
	assertOneExpiration(t, emitted, login, started.Add(session.InactivityTimeout))
	if repeated, err := manager.Expire(ctx); err != nil || len(repeated) != 0 {
		t.Fatalf("expiry after race=(%v,%v), want empty/nil", repeated, err)
	}
}

func TestIntegrationS01K03ApplicationHeartbeatPreservesIdlePlayerAndPongDoesNot(t *testing.T) {
	_, ctx, database := setup(t, true)
	clock := newManualClock(time.Now())
	manager := newManager(t, ctx, database.url, clock, true)
	login := mustLogin(t, ctx, manager, "Неподвижный")
	connection := mustAttach(t, ctx, manager, login.SessionID)
	clock.Advance(25 * time.Second)
	if err := manager.Activity(ctx, connection, session.ApplicationHeartbeat); err != nil {
		t.Fatalf("application heartbeat: %v", err)
	}
	heartbeatAt := clock.Now()
	clock.Advance(session.InactivityTimeout - time.Microsecond)
	if expired, err := manager.Expire(ctx); err != nil || len(expired) != 0 {
		t.Fatalf("heartbeat failed to preserve idle session=(%v,%v)", expired, err)
	}
	if err := manager.Activity(ctx, connection, session.TransportPong); err != nil {
		t.Fatalf("transport pong handling: %v", err)
	}
	clock.Advance(2 * time.Microsecond)
	expired, err := manager.Expire(ctx)
	if err != nil {
		t.Fatalf("expire after pong-only interval: %v", err)
	}
	assertOneExpiration(t, expired, login, heartbeatAt.Add(session.InactivityTimeout))
}

func TestIntegrationS01K03AuthenticatedActivityExtendsButInvalidKindDoesNot(t *testing.T) {
	_, ctx, database := setup(t, true)
	clock := newManualClock(time.Now())
	manager := newManager(t, ctx, database.url, clock, true)
	login := mustLogin(t, ctx, manager, "Запрос")
	connection := mustAttach(t, ctx, manager, login.SessionID)
	clock.Advance(20 * time.Second)
	if err := manager.Activity(ctx, connection, session.AuthenticatedRequest); err != nil {
		t.Fatalf("authenticated activity: %v", err)
	}
	requestAt := clock.Now()
	clock.Advance(session.InactivityTimeout - time.Microsecond)
	if err := manager.Activity(ctx, connection, session.ActivityKind(255)); !errors.Is(err, session.ErrInvalidActivity) {
		t.Fatalf("invalid activity error=%v, want ErrInvalidActivity", err)
	}
	clock.Advance(2 * time.Microsecond)
	expired, err := manager.Expire(ctx)
	if err != nil {
		t.Fatalf("expire after invalid activity: %v", err)
	}
	assertOneExpiration(t, expired, login, requestAt.Add(session.InactivityTimeout))
}

func TestIntegrationS01K04FullResumeAndConcurrentReconnect(t *testing.T) {
	_, ctx, database := setup(t, true)
	clock := newManualClock(time.Now())
	pool := openPool(t, ctx, database.url)
	reads := newProfileReader(pool)
	manager := newManagerWith(t, clock, true, validOwnership(clock), operation.New(pool), reads, &tokens{})
	login := mustLogin(t, ctx, manager, "Возврат")
	want := mutateDurableProfile(t, ctx, database.conn, login.Profile)
	beforeReads := reads.Snapshot()
	beforeWrites := snapshotResumeWrites(t, ctx, database.conn, want.ID)

	resumed, err := manager.Resume(ctx, login.Token)
	if err != nil {
		t.Fatalf("resume existing session: %v", err)
	}
	if resumed.SessionID != login.SessionID || !bytes.Equal(resumed.Token, login.Token) || !sameProfile(resumed.Profile, want) {
		t.Fatalf("resume changed session/token/durable profile: got=%+v want=%+v", resumed, want)
	}
	afterReads := reads.Snapshot()
	if afterReads.Calls != beforeReads.Calls+1 || afterReads.D05Boundaries != beforeReads.D05Boundaries+1 || afterReads.Isolation != "repeatable read" || afterReads.ReadOnly != "on" {
		t.Fatalf("Resume read transaction observation before=%+v after=%+v, want one D05 boundary under read-only REPEATABLE READ", beforeReads, afterReads)
	}
	afterWrites := snapshotResumeWrites(t, ctx, database.conn, want.ID)
	if afterWrites != beforeWrites {
		t.Fatalf("Resume created a write, operation, version, journal, outbox, or session row: before=%+v after=%+v", beforeWrites, afterWrites)
	}

	first := mustAttach(t, ctx, manager, login.SessionID)
	if err := manager.Detach(ctx, first); err != nil {
		t.Fatalf("detach first channel: %v", err)
	}
	type attachReply struct {
		connection session.Connection
		err        error
	}
	start := make(chan struct{})
	replies := make(chan attachReply, 2)
	var ready sync.WaitGroup
	ready.Add(2)
	for range 2 {
		go func() {
			ready.Done()
			<-start
			connection, err := manager.Attach(ctx, login.SessionID)
			replies <- attachReply{connection: connection, err: err}
		}()
	}
	ready.Wait()
	close(start)
	left, right := <-replies, <-replies
	if (left.err == nil) == (right.err == nil) {
		t.Fatalf("concurrent reconnect errors=(%v,%v), want one success", left.err, right.err)
	}
	winner, loser := left, right
	if winner.err != nil {
		winner, loser = right, left
	}
	if !errors.Is(loser.err, session.ErrConnectionActive) {
		t.Fatalf("concurrent reconnect loser error=%v, want ErrConnectionActive", loser.err)
	}
	if winner.connection.Epoch <= first.Epoch {
		t.Fatalf("replacement epoch=%d, want greater than %d", winner.connection.Epoch, first.Epoch)
	}
	if err := manager.Activity(ctx, first, session.AuthenticatedRequest); !errors.Is(err, session.ErrOldEpoch) {
		t.Fatalf("old epoch activity error=%v, want ErrOldEpoch", err)
	}
	if err := manager.Activity(ctx, winner.connection, session.AuthenticatedRequest); err != nil {
		t.Fatalf("winning reconnect lost authority: %v", err)
	}
}

func TestIntegrationS01K04TimeoutReloginPreservesProfileAndRejectsOldSession(t *testing.T) {
	_, ctx, database := setup(t, true)
	clock := newManualClock(time.Now())
	manager := newManager(t, ctx, database.url, clock, true)
	old := mustLogin(t, ctx, manager, "Повторный вход")
	want := mutateDurableProfile(t, ctx, database.conn, old.Profile)
	oldConnection := mustAttach(t, ctx, manager, old.SessionID)
	clock.Advance(30*time.Second + time.Microsecond)
	if err := manager.Activity(ctx, oldConnection, session.ApplicationHeartbeat); !errors.Is(err, session.ErrExpired) {
		t.Fatalf("first late old-session event error=%v, want ErrExpired", err)
	}
	if expired, err := manager.Expire(ctx); err != nil || len(expired) != 1 {
		t.Fatalf("expire old session=(%v,%v), want one", expired, err)
	}

	current := mustLogin(t, ctx, manager, "повторный вход")
	if current.SessionID == old.SessionID || bytes.Equal(current.Token, old.Token) {
		t.Fatal("post-timeout login reused old session identity or token")
	}
	if !sameProfile(current.Profile, want) {
		t.Fatalf("post-timeout login reset durable profile: got=%+v want=%+v", current.Profile, want)
	}
	if err := manager.Activity(ctx, oldConnection, session.AuthenticatedRequest); !errors.Is(err, session.ErrExpired) {
		t.Fatalf("late old-session event error=%v, want ErrExpired", err)
	}
	assertActiveSession(t, ctx, database.conn, current.SessionID, want.ID)
	assertOneProfileGiftAndActiveSession(t, ctx, database.conn, want.ID)
}

func TestIntegrationS01K04DynamicOwnershipAdmission(t *testing.T) {
	_, ctx, database := setup(t, true)
	clock := newManualClock(time.Now())
	source := &mutableOwnership{state: validOwnership(clock).Snapshot()}
	pool := openPool(t, ctx, database.url)
	manager := newManagerWith(t, clock, true, source, operation.New(pool), newProfileReader(pool), &tokens{})

	source.Store(ownership.ReadyState{InstanceID: uuid(1), Generation: runtimeGeneration, LastProof: clock.Now().Add(-ownership.MaximumProofAge - time.Nanosecond), Ready: true})
	assertLoginNotReady(t, ctx, manager, "Старое доказательство")
	source.Store(ownership.ReadyState{InstanceID: uuid(1), Generation: runtimeGeneration, LastProof: clock.Now(), Ready: true, Lost: true})
	assertLoginNotReady(t, ctx, manager, "Потерянное владение")
	source.Store(ownership.ReadyState{InstanceID: uuid(1), Generation: runtimeGeneration - 1, LastProof: clock.Now(), Ready: true})
	assertLoginNotReady(t, ctx, manager, "Старая эпоха процесса")
	assertLoginRowCounts(t, ctx, database.conn, loginRowCounts{})

	source.Store(ownership.ReadyState{InstanceID: uuid(1), Generation: runtimeGeneration, LastProof: clock.Now(), Ready: true})
	login := mustLogin(t, ctx, manager, "Живое владение")
	assertActiveSession(t, ctx, database.conn, login.SessionID, login.Profile.ID)
	source.Store(ownership.ReadyState{InstanceID: uuid(1), Generation: runtimeGeneration, LastProof: clock.Now(), Ready: false})
	assertLoginNotReady(t, ctx, manager, "Остановленное владение")
	var runtimeState string
	if err := database.conn.QueryRow(ctx, "SELECT state FROM runtime_control WHERE id=1").Scan(&runtimeState); err != nil || runtimeState != "serving" {
		t.Fatalf("dynamic ownership checks changed actual runtime state=%q error=%v, want serving", runtimeState, err)
	}
}

func TestIntegrationS01K04RecoveryAdmissionKeepsRuntimeRecovering(t *testing.T) {
	_, ctx, database := setup(t, false)
	clock := newManualClock(time.Now())
	freshProof := validOwnership(clock)
	pool := openPool(t, ctx, database.url)
	manager := newManagerWith(t, clock, false, freshProof, operation.New(pool), newProfileReader(pool), &tokens{})
	assertLoginNotReady(t, ctx, manager, "Восстановление")
	assertLoginRowCounts(t, ctx, database.conn, loginRowCounts{})
	var runtimeState string
	if err := database.conn.QueryRow(ctx, "SELECT state FROM runtime_control WHERE id=1").Scan(&runtimeState); err != nil || runtimeState != "recovering" {
		t.Fatalf("session admission changed actual runtime state=%q error=%v, want recovering", runtimeState, err)
	}
}

func TestIntegrationS01K04ConcurrentCloseJoinsExpiryWorkAndIsIdempotent(t *testing.T) {
	_, ctx, database := setup(t, true)
	clock := newManualClock(time.Now())
	manager := newManager(t, ctx, database.url, clock, true)
	_ = mustLogin(t, ctx, manager, "Остановка")

	const callers = 8
	start := make(chan struct{})
	closeErrors := make(chan error, callers)
	expireErrors := make(chan error, callers)
	var ready sync.WaitGroup
	ready.Add(callers * 2)
	for range callers {
		go func() {
			ready.Done()
			<-start
			closeErrors <- manager.Close(ctx)
		}()
		go func() {
			ready.Done()
			<-start
			_, err := manager.Expire(ctx)
			expireErrors <- err
		}()
	}
	ready.Wait()
	close(start)
	for range callers {
		if err := <-closeErrors; err != nil {
			t.Fatalf("concurrent Close: %v", err)
		}
		if err := <-expireErrors; err != nil && !errors.Is(err, session.ErrStopped) {
			t.Fatalf("Expire racing Close error=%v, want nil or ErrStopped", err)
		}
	}
	if err := manager.Close(ctx); err != nil {
		t.Fatalf("repeated Close: %v", err)
	}
	if _, err := manager.Login(ctx, validLoginRequest(t, "После остановки")); !errors.Is(err, session.ErrStopped) {
		t.Fatalf("Login after Close error=%v, want ErrStopped", err)
	}
	if _, err := manager.Expire(ctx); !errors.Is(err, session.ErrStopped) {
		t.Fatalf("Expire after Close error=%v, want ErrStopped", err)
	}
}

func setup(t *testing.T, serving bool) (fixture, context.Context, *temporaryDatabase) {
	t.Helper()
	f := loadFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	database := newTemporaryDatabase(t, ctx)
	applyMigrations(t, ctx, database.url)
	for _, pair := range [][2]string{{"joe", "character"}, {"r2-d3", "character"}, {"zombie", "character"}, {"dynamite", "item"}, {"smoke", "item"}} {
		mustExec(t, ctx, database.conn, "INSERT INTO catalog_entities (code,kind) VALUES ($1,$2)", pair[0], pair[1])
	}
	state := "recovering"
	if serving {
		state = "serving"
	}
	mustExec(t, ctx, database.conn, "INSERT INTO runtime_control (id,generation,instance_id,started_at,state) VALUES (1,$1,$2,$3,$4)", runtimeGeneration, uuid(1), time.Now().UTC(), state)
	return f, ctx, database
}

type readObservation struct {
	Calls         int
	D05Boundaries int
	Isolation     string
	ReadOnly      string
}

type profileReader struct {
	reader *profilestore.Reader
	mu     sync.Mutex
	readObservation
}

func newProfileReader(pool *storagepool.Pool) *profileReader {
	source := &profileReader{}
	source.reader = profilestore.NewReaderForIntegrationTests(pool, profilestore.New(), source)
	return source
}

func (source *profileReader) Read(ctx context.Context, profileID string) (domain.Snapshot, error) {
	return source.reader.Read(ctx, profileID)
}

func (source *profileReader) ResolveNickname(ctx context.Context, nicknameKey string) (profilestore.NicknameResolution, error) {
	return source.reader.ResolveNickname(ctx, nicknameKey)
}

// Transaction and SnapshotRead are called by the integration-only observer
// around the production Reader transaction and D05 materialization boundary.
func (source *profileReader) Transaction(isolation, readOnly string) {
	source.mu.Lock()
	source.Calls++
	source.Isolation = isolation
	source.ReadOnly = readOnly
	source.mu.Unlock()
}

func (source *profileReader) SnapshotRead() {
	source.mu.Lock()
	source.D05Boundaries++
	source.mu.Unlock()
}

func (source *profileReader) Snapshot() readObservation {
	source.mu.Lock()
	defer source.mu.Unlock()
	return source.readObservation
}

func newManager(t *testing.T, ctx context.Context, dsn string, clock *manualClock, admission bool) *session.Manager {
	t.Helper()
	pool := openPool(t, ctx, dsn)
	return newManagerWith(t, clock, admission, validOwnership(clock), operation.New(pool), newProfileReader(pool), &tokens{})
}

func newManagerWith(t *testing.T, clock *manualClock, admission bool, source session.OwnershipSource, operations *operation.Store, reader session.ProfileReader, tokenSource io.Reader) *session.Manager {
	t.Helper()
	manager, err := session.New(session.Config{
		Durable: sessionstore.New(operations, profilestore.New()), ProfileReader: reader, Ownership: source,
		AdmissionReady: admission, Clock: clock, IDs: &ids{}, Tokens: tokenSource, Starter: legacyStarter(),
	})
	if err != nil {
		t.Fatalf("construct S01 manager: %v", err)
	}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := manager.Close(cleanup); err != nil {
			t.Errorf("cleanup S01 manager: %v", err)
		}
	})
	return manager
}

func legacyStarter() catalog.StarterProfile {
	return catalog.StarterProfile{Level: 1, Premium: 100, Energy: 40, OwnedCharacterCodes: []string{"joe", "r2-d3"}, SelectedCharacter: "joe"}
}

func mustLogin(t *testing.T, ctx context.Context, manager *session.Manager, nickname string) session.LoginResult {
	t.Helper()
	result, err := manager.Login(ctx, validLoginRequest(t, nickname))
	if err != nil {
		t.Fatalf("login %q: %v", nickname, err)
	}
	return result
}

func mustAttach(t *testing.T, ctx context.Context, manager *session.Manager, sessionID string) session.Connection {
	t.Helper()
	connection, err := manager.Attach(ctx, sessionID)
	if err != nil {
		t.Fatalf("attach %s: %v", sessionID, err)
	}
	return connection
}

func assertLoginNotReady(t *testing.T, ctx context.Context, manager *session.Manager, nickname string) {
	t.Helper()
	if _, err := manager.Login(ctx, validLoginRequest(t, nickname)); !errors.Is(err, session.ErrNotReady) {
		t.Fatalf("Login %q error=%v, want ErrNotReady", nickname, err)
	}
}

func validLoginRequest(t *testing.T, raw string) session.LoginRequest {
	t.Helper()
	if _, err := nickname.Normalize(raw); err != nil {
		t.Fatalf("S01 non-nickname oracle uses D04-invalid raw nickname %q: %v", raw, err)
	}
	return session.LoginRequest{Nickname: raw}
}

type loginRowCounts struct {
	operations        int
	profiles          int
	characters        int
	wallets           int
	energy            int
	items             int
	sessions          int
	walletEntries     int
	outbox            int
	activeSessions    int
	premiumWalletRows int
}

func inspectPreparedLogin(ctx context.Context, tx pgx.Tx, rawToken []byte, f fixture, attempt int) error {
	if attempt != 1 {
		return fmt.Errorf("D03 attempt=%d, want 1", attempt)
	}
	want := loginRowCounts{operations: 1, profiles: 1, characters: len(f.Starter.OwnedCharacters), wallets: 3, energy: 1, sessions: 1, outbox: 1, activeSessions: 1, premiumWalletRows: 1}
	if err := compareLoginRowCounts(ctx, tx, want); err != nil {
		return err
	}
	var tokenHash []byte
	var generation, version int64
	var receiptJSON json.RawMessage
	if err := tx.QueryRow(ctx, `SELECT s.token_hash,s.owner_generation,p.version,o.result
		FROM sessions s JOIN profiles p ON p.id=s.profile_id JOIN operations o ON o.request_profile_id=p.id`).Scan(&tokenHash, &generation, &version, &receiptJSON); err != nil {
		return fmt.Errorf("read prepared session/profile/receipt: %w", err)
	}
	hash := sha256.Sum256(rawToken)
	if !bytes.Equal(tokenHash, hash[:]) || bytes.Equal(tokenHash, rawToken) || generation != runtimeGeneration || version != 1 {
		return fmt.Errorf("prepared token/generation/version mismatch")
	}
	var receipt operation.EffectReceipt
	if err := json.Unmarshal(receiptJSON, &receipt); err != nil {
		return fmt.Errorf("decode prepared receipt: %w", err)
	}
	if receipt.Format != operation.EffectReceiptFormat || len(receipt.Profiles) != 1 || receipt.Profiles[0].Version != 1 || len(receipt.Profiles[0].Outboxes) != 1 || receipt.Profiles[0].Outboxes[0].Type != f.Operation.OutboxType {
		return fmt.Errorf("prepared receipt incomplete: %+v", receipt)
	}
	return nil
}

func assertStarterAndSingleGift(t *testing.T, ctx context.Context, conn *pgx.Conn, result session.LoginResult, f fixture) {
	t.Helper()
	if len(result.Token) != f.TokenBytes {
		t.Fatalf("opaque token length=%d, want %d", len(result.Token), f.TokenBytes)
	}
	assertStarterSnapshot(t, result.Profile, f)
	want := loginRowCounts{operations: 1, profiles: 1, characters: len(f.Starter.OwnedCharacters), wallets: 3, energy: 1, sessions: 1, outbox: 1, activeSessions: 1, premiumWalletRows: 1}
	assertLoginRowCounts(t, ctx, conn, want)

	var gold, crystal, premium, energy int64
	var reserved int32
	var anchor *time.Time
	if err := conn.QueryRow(ctx, `SELECT
		(SELECT balance FROM wallets WHERE profile_id=$1 AND currency='gold'),
		(SELECT balance FROM wallets WHERE profile_id=$1 AND currency='crystal'),
		(SELECT balance FROM wallets WHERE profile_id=$1 AND currency='premium'),
		e.units,e.reserved_units,e.regen_anchor_at
		FROM profile_energy e WHERE e.profile_id=$1`, result.Profile.ID).Scan(&gold, &crystal, &premium, &energy, &reserved, &anchor); err != nil {
		t.Fatalf("read complete starter balances: %v", err)
	}
	if gold != f.Starter.Gold || crystal != f.Starter.Crystal || premium != f.Starter.Premium || energy != f.Starter.Energy || reserved != 0 || anchor != nil {
		t.Fatalf("starter balances/energy=%d/%d/%d/%d/%d/%v", gold, crystal, premium, energy, reserved, anchor)
	}
	var characters []string
	if err := conn.QueryRow(ctx, "SELECT array_agg(character_code ORDER BY character_code) FROM profile_characters WHERE profile_id=$1", result.Profile.ID).Scan(&characters); err != nil {
		t.Fatalf("read starter characters: %v", err)
	}
	wantCharacters := append([]string(nil), f.Starter.OwnedCharacters...)
	slices.Sort(wantCharacters)
	if !slices.Equal(characters, wantCharacters) {
		t.Fatalf("starter characters=%v, want %v", characters, wantCharacters)
	}
}

func assertStarterSnapshot(t *testing.T, got domain.Snapshot, f fixture) {
	t.Helper()
	wantCharacters := append([]string(nil), f.Starter.OwnedCharacters...)
	slices.Sort(wantCharacters)
	if got.ID == "" || got.Nickname.Display == "" || got.Nickname.Key == "" || got.SelectedCharacterCode != f.Starter.SelectedCharacter || got.Experience != f.Starter.Experience || got.Level != f.Starter.Level || got.Version != 1 || got.Wallets != (domain.Wallets{Gold: f.Starter.Gold, Crystal: f.Starter.Crystal, Premium: f.Starter.Premium}) || got.Energy.Units != f.Starter.Energy || got.Energy.ReservedUses != 0 || got.Energy.RegenAnchorAt != nil || !slices.Equal(got.OwnedCharacters, wantCharacters) || len(got.OwnedItems) != 0 || got.CreatedAt.IsZero() || !got.UpdatedAt.Equal(got.CreatedAt) {
		t.Fatalf("starter snapshot differs from S01/D05 contract: %+v", got)
	}
}

func assertD03LoginReceipt(t *testing.T, ctx context.Context, conn *pgx.Conn, store *operation.Store, result session.LoginResult, f fixture) {
	t.Helper()
	var operationID, operationKey, kind, requester string
	var requestHash []byte
	var stored json.RawMessage
	var operationCreated time.Time
	if err := conn.QueryRow(ctx, "SELECT id,operation_key,kind,request_profile_id,request_hash,result,created_at FROM operations").Scan(&operationID, &operationKey, &kind, &requester, &requestHash, &stored, &operationCreated); err != nil {
		t.Fatalf("read D03 login operation: %v", err)
	}
	wantKey := f.Operation.KeyPrefix + result.SessionID
	wantHash := sha256.Sum256([]byte(f.Operation.HashDomain + result.Profile.Nickname.Key + "\n" + result.SessionID))
	if operationKey != wantKey || kind != f.Operation.Kind || requester != result.Profile.ID || !bytes.Equal(requestHash, wantHash[:]) {
		t.Fatalf("D03 metadata key/kind/requester/hash=%q/%q/%q/%x", operationKey, kind, requester, requestHash)
	}
	var receipt operation.EffectReceipt
	if err := json.Unmarshal(stored, &receipt); err != nil {
		t.Fatalf("decode durable login receipt: %v", err)
	}
	assertLoginReceiptValue(t, receipt, operationID, result, f)
	resolved, err := store.ResolveEffect(ctx, wantKey)
	if err != nil {
		t.Fatalf("ResolveEffect login receipt: %v", err)
	}
	if !sameReceipt(receipt, resolved) {
		t.Fatalf("stored/resolved login receipts differ: stored=%+v resolved=%+v", receipt, resolved)
	}

	outbox := receipt.Profiles[0].Outboxes[0]
	var outboxOperation, outboxProfile, outboxType string
	var outboxVersion int64
	var outboxPayload json.RawMessage
	var outboxCreated time.Time
	var delivered *time.Time
	var attempts int
	if err := conn.QueryRow(ctx, "SELECT operation_id,profile_id,profile_version,type,payload,created_at,delivered_at,attempts FROM outbox_events WHERE id=$1", outbox.ID).Scan(&outboxOperation, &outboxProfile, &outboxVersion, &outboxType, &outboxPayload, &outboxCreated, &delivered, &attempts); err != nil {
		t.Fatalf("read login outbox: %v", err)
	}
	wantPayload, _ := json.Marshal(map[string]string{"profile_id": result.Profile.ID})
	if outboxOperation != operationID || outboxProfile != result.Profile.ID || outboxVersion != 1 || outboxType != f.Operation.OutboxType || !jsonEqual(outboxPayload, wantPayload) || !outboxCreated.Equal(operationCreated) || delivered != nil || attempts != 0 {
		t.Fatalf("login outbox metadata/payload mismatch")
	}
	var profileCreated, profileUpdated, sessionCreated time.Time
	if err := conn.QueryRow(ctx, "SELECT p.created_at,p.updated_at,s.created_at FROM profiles p JOIN sessions s ON s.profile_id=p.id WHERE p.id=$1", result.Profile.ID).Scan(&profileCreated, &profileUpdated, &sessionCreated); err != nil {
		t.Fatalf("read atomic login timestamps: %v", err)
	}
	if !profileCreated.Equal(operationCreated) || !profileUpdated.Equal(operationCreated) || !sessionCreated.Equal(operationCreated) {
		t.Fatalf("operation/profile/session timestamps are not one D03 effect time")
	}
}

func assertLoginReceiptValue(t *testing.T, receipt operation.EffectReceipt, operationID string, result session.LoginResult, f fixture) {
	t.Helper()
	if receipt.Format != operation.EffectReceiptFormat || receipt.OperationID != operationID || receipt.Replay || len(receipt.Profiles) != 1 || receipt.Profiles[0].ProfileID != result.Profile.ID || receipt.Profiles[0].Version != 1 || len(receipt.Profiles[0].Outboxes) != 1 || receipt.Profiles[0].Outboxes[0].Type != f.Operation.OutboxType {
		t.Fatalf("incomplete D03 login receipt: %+v", receipt)
	}
	wantOutcome, _ := json.Marshal(map[string]string{"profile_id": result.Profile.ID, "session_id": result.SessionID, "status": f.Operation.OutcomeStatus})
	wantPayload, _ := json.Marshal(map[string]string{"profile_id": result.Profile.ID})
	if !jsonEqual(receipt.Outcome, wantOutcome) || !jsonEqual(receipt.Profiles[0].Outboxes[0].Payload, wantPayload) {
		t.Fatalf("login receipt outcome/outbox=%s/%s, want %s/%s", receipt.Outcome, receipt.Profiles[0].Outboxes[0].Payload, wantOutcome, wantPayload)
	}
}

func assertNoRawTokenDurable(t *testing.T, ctx context.Context, conn *pgx.Conn, raw []byte) {
	t.Helper()
	var rawSessionHashes, rawRequestHashes int
	if err := conn.QueryRow(ctx, "SELECT count(*) FROM sessions WHERE token_hash=$1", raw).Scan(&rawSessionHashes); err != nil {
		t.Fatal(err)
	}
	if err := conn.QueryRow(ctx, "SELECT count(*) FROM operations WHERE request_hash=$1", raw).Scan(&rawRequestHashes); err != nil {
		t.Fatal(err)
	}
	encoded := []string{hex.EncodeToString(raw), base64.StdEncoding.EncodeToString(raw), base64.RawStdEncoding.EncodeToString(raw)}
	var textualLeaks int
	for _, value := range encoded {
		var count int
		if err := conn.QueryRow(ctx, `SELECT
			(SELECT count(*) FROM operations WHERE position($1 in result::text)>0) +
			(SELECT count(*) FROM outbox_events WHERE position($1 in payload::text)>0)`, value).Scan(&count); err != nil {
			t.Fatal(err)
		}
		textualLeaks += count
	}
	if rawSessionHashes != 0 || rawRequestHashes != 0 || textualLeaks != 0 {
		t.Fatalf("raw token leaked: session_hashes=%d request_hashes=%d textual=%d", rawSessionHashes, rawRequestHashes, textualLeaks)
	}
}

func assertLoginRowCounts(t *testing.T, ctx context.Context, conn interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, want loginRowCounts) {
	t.Helper()
	if err := compareLoginRowCounts(ctx, conn, want); err != nil {
		t.Fatal(err)
	}
}

func compareLoginRowCounts(ctx context.Context, conn interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, want loginRowCounts) error {
	queries := []struct {
		query string
		want  int
		name  string
	}{
		{"SELECT count(*) FROM operations", want.operations, "operations"},
		{"SELECT count(*) FROM profiles", want.profiles, "profiles"},
		{"SELECT count(*) FROM profile_characters", want.characters, "profile_characters"},
		{"SELECT count(*) FROM wallets", want.wallets, "wallets"},
		{"SELECT count(*) FROM profile_energy", want.energy, "profile_energy"},
		{"SELECT count(*) FROM profile_items", want.items, "profile_items"},
		{"SELECT count(*) FROM sessions", want.sessions, "sessions"},
		{"SELECT count(*) FROM wallet_entries", want.walletEntries, "wallet_entries"},
		{"SELECT count(*) FROM outbox_events", want.outbox, "outbox_events"},
		{"SELECT count(*) FROM sessions WHERE ended_at IS NULL", want.activeSessions, "active_sessions"},
		{"SELECT count(*) FROM wallets WHERE currency='premium' AND balance=100", want.premiumWalletRows, "premium_100_rows"},
	}
	for _, check := range queries {
		var got int
		if err := conn.QueryRow(ctx, check.query).Scan(&got); err != nil {
			return fmt.Errorf("count %s: %w", check.name, err)
		}
		if got != check.want {
			return fmt.Errorf("%s rows=%d, want %d", check.name, got, check.want)
		}
	}
	return nil
}

func assertActiveSession(t *testing.T, ctx context.Context, conn *pgx.Conn, sessionID, profileID string) {
	t.Helper()
	var gotProfile string
	if err := conn.QueryRow(ctx, "SELECT profile_id FROM sessions WHERE id=$1 AND ended_at IS NULL", sessionID).Scan(&gotProfile); err != nil || gotProfile != profileID {
		t.Fatalf("active session profile=%q err=%v, want %q", gotProfile, err, profileID)
	}
}

func assertEndedSession(t *testing.T, ctx context.Context, conn *pgx.Conn, sessionID, reason string) {
	t.Helper()
	var ended *time.Time
	var gotReason *string
	if err := conn.QueryRow(ctx, "SELECT ended_at,end_reason FROM sessions WHERE id=$1", sessionID).Scan(&ended, &gotReason); err != nil || ended == nil || gotReason == nil || *gotReason != reason {
		t.Fatalf("ended session ended/reason=%v/%v err=%v, want %s", ended, gotReason, err, reason)
	}
}

func assertOneExpiration(t *testing.T, got []session.Expiration, login session.LoginResult, deadline time.Time) {
	t.Helper()
	if len(got) != 1 || got[0].SessionID != login.SessionID || got[0].ProfileID != login.Profile.ID || !got[0].Deadline.Equal(deadline) {
		t.Fatalf("expirations=%+v, want session/profile/deadline=%s/%s/%v", got, login.SessionID, login.Profile.ID, deadline)
	}
}

func mutateDurableProfile(t *testing.T, ctx context.Context, conn *pgx.Conn, before domain.Snapshot) domain.Snapshot {
	t.Helper()
	var acquisitionOperation string
	if err := conn.QueryRow(ctx, "SELECT id FROM operations WHERE request_profile_id=$1 ORDER BY created_at LIMIT 1", before.ID).Scan(&acquisitionOperation); err != nil {
		t.Fatalf("read acquisition operation: %v", err)
	}
	updatedAt := before.UpdatedAt.Add(2 * time.Hour)
	regenAnchor := updatedAt.Add(-time.Minute)
	mustExec(t, ctx, conn, "INSERT INTO profile_characters (profile_id,character_code,acquired_operation_id,acquired_at) VALUES ($1,'zombie',$2,$3)", before.ID, acquisitionOperation, updatedAt)
	mustExec(t, ctx, conn, "INSERT INTO profile_items (profile_id,item_code,owned_uses) VALUES ($1,'dynamite',3),($1,'smoke',4)", before.ID)
	mustExec(t, ctx, conn, "UPDATE profiles SET selected_character_code='zombie',experience=275,level=3,version=4,updated_at=$1 WHERE id=$2", updatedAt, before.ID)
	mustExec(t, ctx, conn, "UPDATE wallets SET balance=88 WHERE profile_id=$1 AND currency='gold'", before.ID)
	mustExec(t, ctx, conn, "UPDATE wallets SET balance=89 WHERE profile_id=$1 AND currency='crystal'", before.ID)
	mustExec(t, ctx, conn, "UPDATE wallets SET balance=63 WHERE profile_id=$1 AND currency='premium'", before.ID)
	mustExec(t, ctx, conn, "UPDATE profile_energy SET units=37,reserved_units=0,regen_anchor_at=$1 WHERE profile_id=$2", regenAnchor, before.ID)
	want := before
	want.SelectedCharacterCode = "zombie"
	want.Experience = 275
	want.Level = 3
	want.Version = 4
	want.Wallets = domain.Wallets{Gold: 88, Crystal: 89, Premium: 63}
	want.Energy = domain.Energy{Units: 37, ReservedUses: 0, RegenAnchorAt: &regenAnchor}
	want.OwnedCharacters = []string{"joe", "r2-d3", "zombie"}
	want.OwnedItems = []domain.OwnedItem{{Code: "dynamite", OwnedUses: 3}, {Code: "smoke", OwnedUses: 4}}
	want.UpdatedAt = updatedAt
	return want
}

type resumeWriteSnapshot struct {
	Operations     int
	Sessions       int
	ActiveSessions int
	WalletEntries  int
	EnergyEntries  int
	Outboxes       int
	ProfileVersion int64
	ProfileUpdated time.Time
	CharacterRows  int
	ItemRows       int
	WalletRows     int
	EnergyRows     int
}

func snapshotResumeWrites(t *testing.T, ctx context.Context, conn *pgx.Conn, profileID string) resumeWriteSnapshot {
	t.Helper()
	var snapshot resumeWriteSnapshot
	err := conn.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM operations),
		(SELECT count(*) FROM sessions),
		(SELECT count(*) FROM sessions WHERE ended_at IS NULL),
		(SELECT count(*) FROM wallet_entries),
		(SELECT count(*) FROM energy_entries),
		(SELECT count(*) FROM outbox_events),
		p.version,p.updated_at,
		(SELECT count(*) FROM profile_characters WHERE profile_id=p.id),
		(SELECT count(*) FROM profile_items WHERE profile_id=p.id),
		(SELECT count(*) FROM wallets WHERE profile_id=p.id),
		(SELECT count(*) FROM profile_energy WHERE profile_id=p.id)
		FROM profiles p WHERE p.id=$1`, profileID).Scan(
		&snapshot.Operations, &snapshot.Sessions, &snapshot.ActiveSessions,
		&snapshot.WalletEntries, &snapshot.EnergyEntries, &snapshot.Outboxes,
		&snapshot.ProfileVersion, &snapshot.ProfileUpdated, &snapshot.CharacterRows,
		&snapshot.ItemRows, &snapshot.WalletRows, &snapshot.EnergyRows,
	)
	if err != nil {
		t.Fatalf("snapshot durable Resume write surfaces: %v", err)
	}
	return snapshot
}

func assertOneProfileGiftAndActiveSession(t *testing.T, ctx context.Context, conn *pgx.Conn, profileID string) {
	t.Helper()
	var profiles, activeSessions, premium int
	if err := conn.QueryRow(ctx, "SELECT count(*) FROM profiles WHERE id=$1", profileID).Scan(&profiles); err != nil {
		t.Fatal(err)
	}
	if err := conn.QueryRow(ctx, "SELECT count(*) FROM sessions WHERE profile_id=$1 AND ended_at IS NULL", profileID).Scan(&activeSessions); err != nil {
		t.Fatal(err)
	}
	if err := conn.QueryRow(ctx, "SELECT balance FROM wallets WHERE profile_id=$1 AND currency='premium'", profileID).Scan(&premium); err != nil {
		t.Fatal(err)
	}
	if profiles != 1 || activeSessions != 1 || premium != 63 {
		t.Fatalf("relogin profile/active/premium=%d/%d/%d, want 1/1/63", profiles, activeSessions, premium)
	}
}

func sameProfile(left, right domain.Snapshot) bool {
	return left.ID == right.ID && left.Nickname == right.Nickname && left.SelectedCharacterCode == right.SelectedCharacterCode && left.Experience == right.Experience && left.Level == right.Level && left.Version == right.Version && left.Wallets == right.Wallets && left.Energy.Units == right.Energy.Units && left.Energy.ReservedUses == right.Energy.ReservedUses && sameOptionalTime(left.Energy.RegenAnchorAt, right.Energy.RegenAnchorAt) && left.CreatedAt.Equal(right.CreatedAt) && left.UpdatedAt.Equal(right.UpdatedAt) && slices.Equal(left.OwnedCharacters, right.OwnedCharacters) && slices.Equal(left.OwnedItems, right.OwnedItems)
}

func sameOptionalTime(left, right *time.Time) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return left.Equal(*right)
}

func sameReceipt(left, right operation.EffectReceipt) bool {
	left.Replay, right.Replay = false, false
	leftJSON, leftErr := json.Marshal(left)
	rightJSON, rightErr := json.Marshal(right)
	return leftErr == nil && rightErr == nil && bytes.Equal(leftJSON, rightJSON)
}

func jsonEqual(left, right []byte) bool {
	var leftValue, rightValue any
	return json.Unmarshal(left, &leftValue) == nil && json.Unmarshal(right, &rightValue) == nil && reflect.DeepEqual(leftValue, rightValue)
}

func loadFixture(t *testing.T) fixture {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(serverRoot(t), "..", "tests", "fixtures", "S01", "session-contract.json"))
	if err != nil {
		t.Fatal(err)
	}
	var f fixture
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	if f.Version != "s01-session/v1" || f.TokenBytes != 32 || f.HeartbeatSeconds != 5 || f.InactivityUS != 30_000_000 || f.FirstExpiredUS != 30_000_001 || f.TokenHash != "sha256" || f.ActiveSessionError != session.ErrSessionActive.Error() || f.ConnectionActiveError != session.ErrConnectionActive.Error() || f.Operation.KeyPrefix == "" || f.Operation.HashDomain == "" || f.Operation.Kind == "" || f.Operation.OutboxType == "" || f.Starter.Premium != 100 || f.Starter.Energy != 40 || len(f.Starter.OwnedCharacters) != 2 {
		t.Fatal("invalid S01 fixture")
	}
	return f
}

func newTemporaryDatabase(t *testing.T, ctx context.Context) *temporaryDatabase {
	t.Helper()
	base := os.Getenv("TEST_DATABASE_URL")
	if base == "" {
		t.Fatal("TEST_DATABASE_URL is required")
	}
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatalf("connect test admin: %v", err)
	}
	name := databasePrefix + fmt.Sprintf("%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	parsed.Path, parsed.RawPath = "/"+name, ""
	conn, err := pgx.Connect(ctx, parsed.String())
	if err != nil {
		t.Fatal(err)
	}
	database := &temporaryDatabase{admin: admin, conn: conn, name: name, url: parsed.String()}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = database.conn.Close(cleanup)
		_, _ = database.admin.Exec(cleanup, "DROP DATABASE "+pgx.Identifier{database.name}.Sanitize())
		_ = database.admin.Close(cleanup)
	})
	return database
}

func applyMigrations(t *testing.T, ctx context.Context, dsn string) {
	t.Helper()
	goose := os.Getenv("GOOSE_BIN")
	if goose == "" {
		goose = "goose"
	}
	cmd := exec.CommandContext(ctx, goose, "-dir", filepath.Join(serverRoot(t), "db", "migrations"), "postgres", "up")
	cmd.Env = append(os.Environ(), "GOOSE_DBSTRING="+dsn)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("goose migrations: %v %s", err, strings.ReplaceAll(string(output), dsn, "[TEST_DATABASE_URL]"))
	}
}

func openPool(t *testing.T, ctx context.Context, dsn string) *storagepool.Pool {
	t.Helper()
	pool, err := storagepool.Open(ctx, storagepool.Config{ConnectionString: dsn, MaxConns: 8, MaxConnIdleTime: time.Minute, MaxConnLifetime: 2 * time.Minute, AcquireTimeout: time.Second, SQLTimeout: time.Second})
	if err != nil {
		t.Fatalf("open D02 pool: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func mustExec(t *testing.T, ctx context.Context, conn interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}, query string, args ...any) {
	t.Helper()
	if _, err := conn.Exec(ctx, query, args...); err != nil {
		t.Fatalf("SQL: %v", err)
	}
}

func serverRoot(t *testing.T) string {
	t.Helper()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Clean(filepath.Join(cwd, "../../.."))
}

func uuid(n int) string { return fmt.Sprintf("00000000-0000-0000-0000-%012x", n) }

type manualClock struct {
	mu sync.RWMutex
	at time.Time
}

func newManualClock(at time.Time) *manualClock { return &manualClock{at: at} }
func (clock *manualClock) Now() time.Time {
	clock.mu.RLock()
	defer clock.mu.RUnlock()
	return clock.at
}
func (clock *manualClock) Advance(duration time.Duration) {
	clock.mu.Lock()
	clock.at = clock.at.Add(duration)
	clock.mu.Unlock()
}

type mutableOwnership struct {
	mu    sync.RWMutex
	state ownership.ReadyState
}

type healthyOwnership struct {
	clock *manualClock
}

func validOwnership(clock *manualClock) *healthyOwnership {
	return &healthyOwnership{clock: clock}
}

func (source *healthyOwnership) Snapshot() ownership.ReadyState {
	return ownership.ReadyState{InstanceID: uuid(1), Generation: runtimeGeneration, LastProof: source.clock.Now(), Ready: true}
}

func (source *mutableOwnership) Snapshot() ownership.ReadyState {
	source.mu.RLock()
	defer source.mu.RUnlock()
	return source.state
}

func (source *mutableOwnership) Store(state ownership.ReadyState) {
	source.mu.Lock()
	source.state = state
	source.mu.Unlock()
}

type ids struct {
	mu   sync.Mutex
	next int
}

func (source *ids) NewID() (string, error) {
	source.mu.Lock()
	defer source.mu.Unlock()
	source.next++
	return uuid(10_000 + source.next), nil
}

type tokens struct {
	mu   sync.Mutex
	next byte
}

func (source *tokens) Read(p []byte) (int, error) {
	source.mu.Lock()
	defer source.mu.Unlock()
	source.next++
	for index := range p {
		p[index] = source.next
	}
	return len(p), nil
}

var errRandomSource = errors.New("s01 controlled random source failure")

type errorReader struct{ err error }

func (reader errorReader) Read([]byte) (int, error) { return 0, reader.err }
