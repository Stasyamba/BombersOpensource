package session

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app/ownership"
	"github.com/Stasyamba/BombersOpensource/server/internal/identity"
	"github.com/Stasyamba/BombersOpensource/server/internal/identity/nickname"
	domain "github.com/Stasyamba/BombersOpensource/server/internal/profile"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	profilestore "github.com/Stasyamba/BombersOpensource/server/internal/storage/profile"
	sessionstore "github.com/Stasyamba/BombersOpensource/server/internal/storage/session"
	"github.com/jackc/pgx/v5"
)

type loginRecoveryReads struct {
	profile domain.Snapshot
	found   bool
	active  bool
}

func (r *loginRecoveryReads) Read(context.Context, string) (domain.Snapshot, error) {
	return r.profile, nil
}

func (r *loginRecoveryReads) ResolveNickname(context.Context, string) (profilestore.NicknameResolution, error) {
	return profilestore.NicknameResolution{Found: r.found, Profile: r.profile, Active: r.active}, nil
}

func (r *loginRecoveryReads) ResolveExternal(context.Context, identity.External) (profilestore.NicknameResolution, error) {
	return profilestore.NicknameResolution{Found: r.found, Profile: r.profile, Active: r.active, ExternalOnly: r.found}, nil
}

type increasingLoginIDs struct{ next int }

func (ids *increasingLoginIDs) NewID() (string, error) {
	ids.next++
	return fmt.Sprintf("login-id-%d", ids.next), nil
}

func newLoginRecoveryManager(t *testing.T, reads *loginRecoveryReads, durable *fakeDurableStore) (*Manager, *resumeClock, *resumeOwnership) {
	t.Helper()
	now := time.Now()
	clock := &resumeClock{now: now}
	owner := &resumeOwnership{state: ownership.ReadyState{InstanceID: resumeTestInstanceID, Generation: 1, LastProof: now, Ready: true}}
	manager, err := New(Config{
		Durable: durable, ProfileReader: reads, Ownership: owner, AdmissionReady: true,
		Clock: clock, IDs: &increasingLoginIDs{}, Tokens: rand.Reader,
	})
	if err != nil {
		t.Fatal(err)
	}
	return manager, clock, owner
}

func TestCancelledUnknownLoginRecoversExactSession(t *testing.T) {
	for _, test := range []struct {
		name      string
		external  bool
		known     bool
		deferRead bool
	}{
		{name: "first nickname"},
		{name: "known nickname", known: true},
		{name: "first external", external: true},
		{name: "known external", external: true, known: true},
		{name: "temporarily unavailable receipt", deferRead: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			name, err := nickname.Normalize("Interrupted Login")
			if err != nil {
				t.Fatal(err)
			}
			reads := &loginRecoveryReads{profile: domain.Snapshot{ID: "previous-profile", Nickname: name}, found: test.known}
			var committed sessionstore.LoginOutcomeKey
			var writes int
			closed := ""
			offline := test.deferRead
			durable := &fakeDurableStore{
				first: func(_ context.Context, input sessionstore.FirstLoginInput) (sessionstore.LoginReceipt, error) {
					reads.profile = domain.Snapshot{ID: input.ProfileID, Nickname: input.Nickname}
					writes++
					reads.active, reads.found = true, true
					committed = loginOutcomeKey(input.OperationKey, input.ProfileID, input.SessionID)
					cancel()
					return sessionstore.LoginReceipt{}, operation.ErrOutcomeUnknown
				},
				known: func(_ context.Context, input sessionstore.KnownLoginInput) (operation.EffectReceipt, error) {
					writes++
					reads.active = true
					if writes == 1 {
						committed = loginOutcomeKey(input.OperationKey, input.ProfileID, input.SessionID)
						cancel()
						return operation.EffectReceipt{}, operation.ErrOutcomeUnknown
					}
					return operation.EffectReceipt{}, nil
				},
				resolve: func(ctx context.Context, key sessionstore.LoginOutcomeKey) error {
					if ctx.Err() != nil || key != committed {
						t.Fatalf("recovery context or key invalid: %v %+v", ctx.Err(), key)
					}
					if _, bounded := ctx.Deadline(); !bounded {
						t.Fatal("login recovery lacks a deadline")
					}
					if offline {
						return errors.New("receipt read unavailable")
					}
					return nil
				},
				timeout: func(ctx context.Context, input sessionstore.TimeoutInput) (operation.EffectReceipt, error) {
					if ctx.Err() != nil || input.SessionID != committed.SessionID || input.ProfileID != committed.ProfileID || input.OperationKey != "session:timeout:"+committed.SessionID {
						t.Fatalf("unexpected recovery timeout: ctx=%v input=%+v", ctx.Err(), input)
					}
					closed, reads.active = input.SessionID, false
					return operation.EffectReceipt{}, nil
				},
			}
			manager, _, _ := newLoginRecoveryManager(t, reads, durable)
			login := func(ctx context.Context) (LoginResult, error) {
				if test.external {
					return manager.LoginExternal(ctx, identity.External{Provider: "account", Subject: "person"}, name.Display, nil)
				}
				return manager.Login(ctx, LoginRequest{Nickname: name.Display})
			}
			if first, err := login(ctx); !errors.Is(err, context.Canceled) && !errors.Is(err, operation.ErrOutcomeUnknown) || first.SessionID != "" {
				t.Fatalf("cancelled login = %+v, %v", first, err)
			}
			if test.deferRead {
				if len(manager.pendingLogins) != 1 || !reads.active {
					t.Fatal("unresolved login was discarded")
				}
				offline = false
				if events, err := manager.Expire(t.Context()); err != nil || len(events) != 0 {
					t.Fatalf("recovery sweep = %+v, %v", events, err)
				}
			}
			if closed != committed.SessionID || len(manager.pendingLogins) != 0 {
				t.Fatalf("durable orphan was not cleaned: closed=%q pending=%d", closed, len(manager.pendingLogins))
			}
			next, err := login(t.Context())
			if err != nil || next.SessionID == committed.SessionID || next.Profile.ID != committed.ProfileID || writes != 2 {
				t.Fatalf("retry = %+v, %v; writes=%d", next, err, writes)
			}
		})
	}
}

func TestConfirmedExpiryEvictsSessionAndFencesLobbyCleanup(t *testing.T) {
	name, err := nickname.Normalize("Repeated Login")
	if err != nil {
		t.Fatal(err)
	}
	reads := &loginRecoveryReads{profile: domain.Snapshot{ID: "retained-profile", Nickname: name}, found: true}
	durable := &fakeDurableStore{}
	manager, clock, owner := newLoginRecoveryManager(t, reads, durable)
	for range 128 {
		login, err := manager.Login(t.Context(), LoginRequest{Nickname: name.Display})
		if err != nil {
			t.Fatal(err)
		}
		connection, err := manager.Attach(t.Context(), login.SessionID)
		if err != nil {
			t.Fatal(err)
		}
		binding, err := manager.BindActor(reads.profile.ID)
		if err != nil {
			t.Fatal(err)
		}
		now := clock.Now().Add(InactivityTimeout + time.Microsecond)
		clock.Set(now)
		owner.Set(ownership.ReadyState{InstanceID: resumeTestInstanceID, Generation: 1, LastProof: now, Ready: true})
		events, err := manager.ExpireForLobby(t.Context())
		if err != nil || len(events) != 1 || events[0].SessionID != login.SessionID {
			t.Fatalf("expire = %+v, %v", events, err)
		}
		if len(manager.sessions)+len(manager.byProfile)+len(manager.byNickname)+len(manager.byToken) != 0 {
			t.Fatal("expired session left indexed state")
		}
		if _, expired := binding.Deadline.Expired(); !expired || connection.Active() {
			t.Fatal("expired session retained actor or connection authority")
		}
		if _, err := manager.ResumeIdentity(t.Context(), login.Token); !errors.Is(err, ErrExpired) {
			t.Fatalf("old token error = %v", err)
		}
		if _, err := manager.Login(t.Context(), LoginRequest{Nickname: name.Display}); !errors.Is(err, ErrSessionActive) {
			t.Fatalf("admission during lobby cleanup = %v", err)
		}
		manager.AcknowledgeLobbyExpiry(events[0])
	}
	if len(manager.expiryCleanup) != 0 {
		t.Fatal("acknowledged expiry left a cleanup fence")
	}
}

func TestUnknownLoginReplaysOriginalIntentWhenReceiptNotVisible(t *testing.T) {
	name, err := nickname.Normalize("Stable Login")
	if err != nil {
		t.Fatal(err)
	}
	reads := &loginRecoveryReads{profile: domain.Snapshot{ID: "known-profile", Nickname: name}, found: true}
	requests := []sessionstore.KnownLoginInput{}
	durable := &fakeDurableStore{
		known: func(ctx context.Context, input sessionstore.KnownLoginInput) (operation.EffectReceipt, error) {
			requests = append(requests, input)
			if len(requests) == 1 {
				return operation.EffectReceipt{}, operation.ErrOutcomeUnknown
			}
			if ctx.Err() != nil {
				t.Fatal(ctx.Err())
			}
			return operation.EffectReceipt{}, nil
		},
		resolve: func(context.Context, sessionstore.LoginOutcomeKey) error { return pgx.ErrNoRows },
	}
	manager, _, _ := newLoginRecoveryManager(t, reads, durable)
	login, err := manager.Login(t.Context(), LoginRequest{Nickname: name.Display})
	if err != nil || len(requests) != 2 {
		t.Fatalf("login=%+v requests=%+v err=%v", login, requests, err)
	}
	if requests[0].OperationKey != requests[1].OperationKey || requests[0].SessionID != requests[1].SessionID || requests[0].TokenHash != requests[1].TokenHash {
		t.Fatalf("login intent changed on replay: %+v", requests)
	}
}

func TestCommittedLoginIsReconciledWhenAdmissionFenceCloses(t *testing.T) {
	name, err := nickname.Normalize("Ownership Recovery")
	if err != nil {
		t.Fatal(err)
	}
	reads := &loginRecoveryReads{profile: domain.Snapshot{ID: "known-profile", Nickname: name}, found: true}
	durable := &fakeDurableStore{}
	manager, clock, owner := newLoginRecoveryManager(t, reads, durable)
	var committed sessionstore.LoginOutcomeKey
	durable.known = func(_ context.Context, input sessionstore.KnownLoginInput) (operation.EffectReceipt, error) {
		reads.active = true
		committed = loginOutcomeKey(input.OperationKey, input.ProfileID, input.SessionID)
		owner.Set(ownership.ReadyState{InstanceID: resumeTestInstanceID, Generation: 1})
		return operation.EffectReceipt{}, nil
	}
	durable.resolve = func(_ context.Context, key sessionstore.LoginOutcomeKey) error {
		if key != committed {
			t.Fatalf("recovered %+v, want %+v", key, committed)
		}
		return nil
	}
	durable.timeout = func(_ context.Context, input sessionstore.TimeoutInput) (operation.EffectReceipt, error) {
		if input.SessionID != committed.SessionID {
			t.Fatalf("closed %q, want %q", input.SessionID, committed.SessionID)
		}
		reads.active = false
		return operation.EffectReceipt{}, nil
	}
	if result, err := manager.Login(t.Context(), LoginRequest{Nickname: name.Display}); !errors.Is(err, ErrNotReady) || result.SessionID != "" {
		t.Fatalf("login while fence closed = %+v, %v", result, err)
	}
	owner.Set(ownership.ReadyState{InstanceID: resumeTestInstanceID, Generation: 1, LastProof: clock.Now(), Ready: true})
	if _, err := manager.Expire(t.Context()); err != nil || len(manager.pendingLogins) != 0 || reads.active {
		t.Fatalf("reconciliation after restoring admission = %v, pending=%d active=%t", err, len(manager.pendingLogins), reads.active)
	}
	durable.known = nil
	if _, err := manager.Login(t.Context(), LoginRequest{Nickname: name.Display}); err != nil {
		t.Fatal(err)
	}
}
