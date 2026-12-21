package session

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app/ownership"
	domain "github.com/Stasyamba/BombersOpensource/server/internal/profile"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	profilestore "github.com/Stasyamba/BombersOpensource/server/internal/storage/profile"
	sessionstore "github.com/Stasyamba/BombersOpensource/server/internal/storage/session"
	"github.com/jackc/pgx/v5"
)

type resumeClock struct {
	mu  sync.Mutex
	now time.Time
}

type resumeIDs struct{}

func (resumeIDs) NewID() (string, error) { return "00000000-0000-0000-0000-000000000004", nil }

const resumeTestInstanceID = "00000000-0000-0000-0000-000000000002"

func (clock *resumeClock) Now() time.Time {
	clock.mu.Lock()
	defer clock.mu.Unlock()
	return clock.now
}
func (clock *resumeClock) Set(now time.Time) {
	clock.mu.Lock()
	clock.now = now
	clock.mu.Unlock()
}

type resumeOwnership struct {
	mu    sync.Mutex
	state ownership.ReadyState
}

func (source *resumeOwnership) Snapshot() ownership.ReadyState {
	source.mu.Lock()
	defer source.mu.Unlock()
	return source.state
}
func (source *resumeOwnership) Set(state ownership.ReadyState) {
	source.mu.Lock()
	source.state = state
	source.mu.Unlock()
}

type fakeDurableStore struct {
	first   func(context.Context, sessionstore.FirstLoginInput) (sessionstore.LoginReceipt, error)
	known   func(context.Context, sessionstore.KnownLoginInput) (operation.EffectReceipt, error)
	resolve func(context.Context, sessionstore.LoginOutcomeKey) error
	timeout func(context.Context, sessionstore.TimeoutInput) (operation.EffectReceipt, error)
}

func (store *fakeDurableStore) FirstLogin(ctx context.Context, input sessionstore.FirstLoginInput) (sessionstore.LoginReceipt, error) {
	if store.first != nil {
		return store.first(ctx, input)
	}
	return sessionstore.LoginReceipt{Profile: domain.Snapshot{ID: input.ProfileID}}, nil
}
func (store *fakeDurableStore) KnownLogin(ctx context.Context, input sessionstore.KnownLoginInput) (operation.EffectReceipt, error) {
	if store.known != nil {
		return store.known(ctx, input)
	}
	return operation.EffectReceipt{}, nil
}
func (store *fakeDurableStore) ResolveLogin(ctx context.Context, key sessionstore.LoginOutcomeKey) error {
	if store.resolve != nil {
		return store.resolve(ctx, key)
	}
	return pgx.ErrNoRows
}
func (store *fakeDurableStore) Timeout(ctx context.Context, input sessionstore.TimeoutInput) (operation.EffectReceipt, error) {
	if store.timeout != nil {
		return store.timeout(ctx, input)
	}
	return operation.EffectReceipt{}, nil
}

type gatedResumeReads struct {
	entered chan struct{}
	release chan struct{}
}

func (reads *gatedResumeReads) wait(ctx context.Context) error {
	close(reads.entered)
	select {
	case <-reads.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (reads *gatedResumeReads) Read(ctx context.Context, _ string) (domain.Snapshot, error) {
	return domain.Snapshot{}, reads.wait(ctx)
}

func (reads *gatedResumeReads) ResolveNickname(ctx context.Context, _ string) (profilestore.NicknameResolution, error) {
	return profilestore.NicknameResolution{}, reads.wait(ctx)
}

func newGatedResumeManager() (*Manager, []byte, *resumeClock, *resumeOwnership, *gatedResumeReads) {
	now := time.Date(2026, 9, 16, 12, 0, 0, 0, time.UTC)
	clock := &resumeClock{now: now}
	owner := &resumeOwnership{state: ownership.ReadyState{InstanceID: resumeTestInstanceID, Generation: 1, LastProof: now, Ready: true}}
	reads := &gatedResumeReads{entered: make(chan struct{}), release: make(chan struct{})}
	token := []byte("resume-test-token")
	hash := sha256.Sum256(token)
	state := &sessionState{id: "session", token: append([]byte(nil), token...), deadline: now.Add(InactivityTimeout), profile: domain.Snapshot{ID: "profile", Version: 7}}
	manager := &Manager{durable: &fakeDurableStore{}, profileReader: reads, ownership: owner, ready: true, clock: clock, byProfile: map[string]string{"profile": "session"}, sessions: map[string]*sessionState{"session": state}, byToken: map[[sha256.Size]byte]string{hash: "session"}}
	return manager, token, clock, owner, reads
}

func awaitResumeRead(t *testing.T, reads *gatedResumeReads) {
	t.Helper()
	select {
	case <-reads.entered:
	case <-time.After(time.Second):
		t.Fatal("Resume did not reach the profile read gate")
	}
}

func TestResumeProfileReadDoesNotBlockExistingControllerActivity(t *testing.T) {
	manager, token, _, _, reads := newGatedResumeManager()
	controller, err := manager.Attach(context.Background(), "session")
	if err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() { _, err := manager.Resume(context.Background(), token); result <- err }()
	awaitResumeRead(t, reads)

	activity := make(chan error, 1)
	go func() { activity <- manager.Activity(context.Background(), controller, AuthenticatedRequest) }()
	select {
	case err := <-activity:
		if err != nil {
			t.Fatalf("controller activity while Resume read blocks: %v", err)
		}
	case <-time.After(100 * time.Millisecond):
		close(reads.release)
		t.Fatal("controller activity waited for the profile read")
	}
	close(reads.release)
	if err := <-result; err != nil {
		t.Fatalf("Resume after read release: %v", err)
	}
}

func TestResumeIdentityDoesNotWaitForProfileReadOrRefreshDeadline(t *testing.T) {
	manager, token, _, _, reads := newGatedResumeManager()
	deadline := manager.sessions["session"].deadline
	result := make(chan error, 1)
	go func() { _, err := manager.Resume(context.Background(), token); result <- err }()
	awaitResumeRead(t, reads)

	identity := make(chan struct {
		value SessionIdentity
		err   error
	}, 1)
	go func() {
		value, err := manager.ResumeIdentity(context.Background(), token)
		identity <- struct {
			value SessionIdentity
			err   error
		}{value, err}
	}()
	select {
	case got := <-identity:
		if got.err != nil || got.value.SessionID != "session" || got.value.ProfileID != "profile" {
			t.Fatalf("identity=%+v err=%v", got.value, got.err)
		}
	case <-time.After(100 * time.Millisecond):
		close(reads.release)
		t.Fatal("ResumeIdentity waited for the profile read")
	}
	if got := manager.sessions["session"].deadline; !got.Equal(deadline) {
		t.Fatalf("identity changed deadline from %v to %v", deadline, got)
	}
	close(reads.release)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}

func TestResumeLateProfileReadCannotPassFreshFence(t *testing.T) {
	tests := []struct {
		name   string
		change func(*Manager, *resumeClock, *resumeOwnership)
		want   error
	}{
		{name: "expired", change: func(_ *Manager, clock *resumeClock, owner *resumeOwnership) {
			now := clock.Now().Add(InactivityTimeout + time.Nanosecond)
			clock.Set(now)
			owner.Set(ownership.ReadyState{InstanceID: resumeTestInstanceID, Generation: 1, LastProof: now, Ready: true})
		}, want: ErrExpired},
		{name: "closed", change: func(manager *Manager, _ *resumeClock, _ *resumeOwnership) { _ = manager.Close(context.Background()) }, want: ErrStopped},
		{name: "owner_lost", change: func(_ *Manager, clock *resumeClock, owner *resumeOwnership) {
			owner.Set(ownership.ReadyState{InstanceID: resumeTestInstanceID, Generation: 1, LastProof: clock.Now(), Ready: true, Lost: true})
		}, want: ErrNotReady},
		{name: "owner_replaced_ready", change: func(_ *Manager, clock *resumeClock, owner *resumeOwnership) {
			owner.Set(ownership.ReadyState{InstanceID: "00000000-0000-0000-0000-000000000003", Generation: 2, LastProof: clock.Now(), Ready: true})
		}, want: ErrNotReady},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			manager, token, clock, owner, reads := newGatedResumeManager()
			result := make(chan error, 1)
			go func() { _, err := manager.Resume(context.Background(), token); result <- err }()
			awaitResumeRead(t, reads)
			test.change(manager, clock, owner)
			close(reads.release)
			if err := <-result; !errors.Is(err, test.want) {
				t.Fatalf("Resume error=%v, want %v", err, test.want)
			}
		})
	}
}

func TestMergeResumedProfileDoesNotRegressSessionSnapshot(t *testing.T) {
	state := &sessionState{profile: domain.Snapshot{ID: "profile", Version: 9}}
	manager := &Manager{}
	manager.mergeResumedProfileLocked(state, domain.Snapshot{ID: "profile", Version: 8})
	if state.profile.Version != 9 {
		t.Fatalf("older read regressed profile version to %d", state.profile.Version)
	}
}

func TestLoginProfileReadDoesNotBlockUnrelatedControllerActivity(t *testing.T) {
	manager, _, _, _, reads := newGatedResumeManager()
	controller, err := manager.Attach(context.Background(), "session")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() { _, err := manager.Login(ctx, LoginRequest{Nickname: "Login Gate"}); result <- err }()
	awaitResumeRead(t, reads)
	if err := manager.Activity(context.Background(), controller, AuthenticatedRequest); err != nil {
		t.Fatalf("controller activity while Login read blocks: %v", err)
	}
	cancel()
	close(reads.release)
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("Login error=%v, want context.Canceled", err)
	}
}

func TestExpiryEffectDoesNotBlockUnrelatedControllerOrReviveAfterClose(t *testing.T) {
	manager, _, clock, owner, _ := newGatedResumeManager()
	other := &sessionState{id: "other", deadline: clock.Now().Add(3 * InactivityTimeout), profile: domain.Snapshot{ID: "other-profile"}}
	manager.sessions[other.id] = other
	controller, err := manager.Attach(context.Background(), other.id)
	if err != nil {
		t.Fatal(err)
	}
	now := clock.Now().Add(InactivityTimeout + time.Nanosecond)
	clock.Set(now)
	owner.Set(ownership.ReadyState{InstanceID: resumeTestInstanceID, Generation: 1, LastProof: now, Ready: true})
	entered := make(chan struct{})
	release := make(chan struct{})
	manager.durable = &fakeDurableStore{timeout: func(context.Context, sessionstore.TimeoutInput) (operation.EffectReceipt, error) {
		close(entered)
		<-release
		return operation.EffectReceipt{}, nil
	}}
	result := make(chan error, 1)
	go func() { _, err := manager.Expire(context.Background()); result <- err }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("Expire did not reach the durable effect gate")
	}
	if err := manager.Activity(context.Background(), controller, AuthenticatedRequest); err != nil {
		t.Fatalf("unrelated controller activity while Expire effect blocks: %v", err)
	}
	if err := manager.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-result; !errors.Is(err, ErrStopped) {
		t.Fatalf("Expire after close error=%v, want ErrStopped", err)
	}
	if manager.sessions["session"] == nil {
		t.Fatal("late expiry completion revived or ended session after Close")
	}
}

func TestBindMatchUsesOneStrictDeadlineEpoch(t *testing.T) {
	manager, _, clock, owner, _ := newGatedResumeManager()
	deadline := manager.sessions["session"].deadline
	clock.Set(deadline)
	owner.Set(ownership.ReadyState{InstanceID: resumeTestInstanceID, Generation: 1, LastProof: deadline, Ready: true})
	bindings, epoch, err := manager.BindMatch([]string{"profile"})
	if err != nil || len(bindings) != 1 || bindings[0].SessionID != "session" || !epoch.Equal(deadline) {
		t.Fatalf("exact-boundary bind=%+v epoch=%v err=%v", bindings, epoch, err)
	}
	late := deadline.Add(time.Nanosecond)
	clock.Set(late)
	owner.Set(ownership.ReadyState{InstanceID: resumeTestInstanceID, Generation: 1, LastProof: late, Ready: true})
	if _, _, err := manager.BindMatch([]string{"profile"}); !errors.Is(err, ErrExpired) {
		t.Fatalf("late bind error=%v, want ErrExpired", err)
	}
}

func TestExpireReturnsCommittedPrefixAndRetriesRemainingDeadline(t *testing.T) {
	manager, _, clock, owner, _ := newGatedResumeManager()
	manager.sessions["other"] = &sessionState{id: "other", deadline: clock.Now().Add(InactivityTimeout), profile: domain.Snapshot{ID: "other-profile"}}
	now := clock.Now().Add(InactivityTimeout + time.Nanosecond)
	clock.Set(now)
	owner.Set(ownership.ReadyState{InstanceID: resumeTestInstanceID, Generation: 1, LastProof: now, Ready: true})
	calls := 0
	manager.durable = &fakeDurableStore{timeout: func(context.Context, sessionstore.TimeoutInput) (operation.EffectReceipt, error) {
		calls++
		if calls == 2 {
			return operation.EffectReceipt{}, errors.New("durable timeout fault")
		}
		return operation.EffectReceipt{}, nil
	}}
	prefix, err := manager.Expire(context.Background())
	if err == nil || len(prefix) != 1 {
		t.Fatalf("first expiry prefix=%+v err=%v, want one committed event and fault", prefix, err)
	}
	manager.durable = &fakeDurableStore{}
	retry, err := manager.Expire(context.Background())
	if err != nil || len(retry) != 1 {
		t.Fatalf("retry expiry=%+v err=%v, want remaining event", retry, err)
	}
}

func TestLoginAfterCloseDoesNotBeginProfileIOOrEffect(t *testing.T) {
	manager, _, _, _, reads := newGatedResumeManager()
	manager.ids = resumeIDs{}
	manager.tokens = bytes.NewReader(make([]byte, TokenBytes))
	effectCalled := false
	manager.durable = &fakeDurableStore{first: func(context.Context, sessionstore.FirstLoginInput) (sessionstore.LoginReceipt, error) {
		effectCalled = true
		return sessionstore.LoginReceipt{}, nil
	}}
	if err := manager.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Login(context.Background(), LoginRequest{Nickname: "Closed Login"}); !errors.Is(err, ErrStopped) {
		t.Fatalf("Login after Close error=%v, want ErrStopped", err)
	}
	select {
	case <-reads.entered:
		t.Fatal("Login after Close started profile I/O")
	default:
	}
	if effectCalled {
		t.Fatal("Login after Close started a durable effect")
	}
}

func TestBlockedLoginCompletionAfterCloseDoesNotPublishOrEffect(t *testing.T) {
	manager, _, _, _, reads := newGatedResumeManager()
	manager.ids = resumeIDs{}
	manager.tokens = bytes.NewReader(make([]byte, TokenBytes))
	effectCalled := false
	manager.durable = &fakeDurableStore{first: func(context.Context, sessionstore.FirstLoginInput) (sessionstore.LoginReceipt, error) {
		effectCalled = true
		return sessionstore.LoginReceipt{}, nil
	}}
	result := make(chan error, 1)
	go func() {
		_, err := manager.Login(context.Background(), LoginRequest{Nickname: "Blocked Login"})
		result <- err
	}()
	awaitResumeRead(t, reads)
	if err := manager.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	close(reads.release)
	if err := <-result; !errors.Is(err, ErrStopped) {
		t.Fatalf("late Login error=%v, want ErrStopped", err)
	}
	if effectCalled || len(manager.byNickname) != 0 || len(manager.byToken) != 1 {
		t.Fatalf("late Login published session: effect=%t nicknames=%d tokens=%d", effectCalled, len(manager.byNickname), len(manager.byToken))
	}
}

func TestKnownLoginCreationFailureDoesNotPublishSession(t *testing.T) {
	writeFailure := errors.New("login write failed")
	for _, stage := range []string{"token", "storage"} {
		t.Run(stage, func(t *testing.T) {
			manager, _, _, _, _ := newGatedResumeManager()
			manager.ids = resumeIDs{}
			profile := domain.Snapshot{ID: "known-profile"}
			manager.profileReader = &loginRecoveryReads{profile: profile, found: true}
			want := writeFailure
			manager.tokens = bytes.NewReader(make([]byte, TokenBytes))
			if stage == "token" {
				manager.tokens = bytes.NewReader(nil)
				want = io.EOF
			}
			effects := 0
			manager.durable = &fakeDurableStore{known: func(context.Context, sessionstore.KnownLoginInput) (operation.EffectReceipt, error) {
				effects++
				return operation.EffectReceipt{}, writeFailure
			}}
			result, err := manager.Login(context.Background(), LoginRequest{Nickname: "KnownLogin"})
			if !errors.Is(err, want) {
				t.Fatalf("failed %s creation returned result=%+v err=%v, want %v", stage, result, err, want)
			}
			if len(manager.sessions) != 1 || len(manager.byToken) != 1 || len(manager.byNickname) != 0 || result.SessionID != "" || len(result.Token) != 0 {
				t.Fatal("failed known login published a session or token")
			}
			if stage == "token" && effects != 0 || stage == "storage" && effects != 1 {
				t.Fatalf("%s failure executed %d effects", stage, effects)
			}
		})
	}
}
