package session_test

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app/ownership"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	domain "github.com/Stasyamba/BombersOpensource/server/internal/profile"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	profilestore "github.com/Stasyamba/BombersOpensource/server/internal/storage/profile"
	sessionstore "github.com/Stasyamba/BombersOpensource/server/internal/storage/session"
	"go.uber.org/goleak"
)

func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}

func TestNew_S01RequiresCompleteDependencies(t *testing.T) {
	clock := fixedClock{at: time.Now()}
	valid := session.Config{
		Durable:        fixedDurable{},
		ProfileReader:  fixedProfileReader{},
		Ownership:      fixedOwnership{state: ownership.ReadyState{InstanceID: testUUID, Generation: 7, LastProof: clock.Now(), Ready: true}},
		AdmissionReady: true,
		Clock:          clock,
		IDs:            fixedIDs{},
		Tokens:         bytes.NewReader(make([]byte, session.TokenBytes)),
	}
	if _, err := session.New(valid); err != nil {
		t.Fatalf("New with complete dependency set: %v", err)
	}

	tests := []struct {
		name   string
		mutate func(*session.Config)
	}{
		// operations and profiles are preserved historical leaf IDs; both are now represented by Durable.
		{name: "operations", mutate: func(config *session.Config) { config.Durable = nil }},
		{name: "profiles", mutate: func(config *session.Config) { config.Durable = nil }},
		// read_transactions is the preserved historical leaf ID; it now removes the typed reader.
		{name: "read_transactions", mutate: func(config *session.Config) { config.ProfileReader = nil }},
		{name: "ownership", mutate: func(config *session.Config) { config.Ownership = nil }},
		{name: "clock", mutate: func(config *session.Config) { config.Clock = nil }},
		{name: "ids", mutate: func(config *session.Config) { config.IDs = nil }},
		{name: "tokens", mutate: func(config *session.Config) { config.Tokens = nil }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			config := valid
			test.mutate(&config)
			if _, err := session.New(config); !errors.Is(err, session.ErrInvalidConfig) {
				t.Fatalf("New without %s error=%v, want ErrInvalidConfig", test.name, err)
			}
		})
	}
}

func TestS01ContractConstants(t *testing.T) {
	if session.TokenBytes != 32 {
		t.Fatalf("TokenBytes=%d, want 32", session.TokenBytes)
	}
	if session.InactivityTimeout != 30*time.Second {
		t.Fatalf("InactivityTimeout=%v, want 30s", session.InactivityTimeout)
	}
	if session.ApplicationHeartbeat == 0 || session.ApplicationHeartbeat == session.AuthenticatedRequest || session.ApplicationHeartbeat == session.TransportPong || session.AuthenticatedRequest == session.TransportPong {
		t.Fatal("ActivityKind values must be distinct non-zero public values")
	}
}

const testUUID = "00000000-0000-0000-0000-000000000001"

type fixedClock struct{ at time.Time }

func (clock fixedClock) Now() time.Time { return clock.at }

type fixedOwnership struct{ state ownership.ReadyState }

func (source fixedOwnership) Snapshot() ownership.ReadyState { return source.state }

type fixedIDs struct{}

func (fixedIDs) NewID() (string, error) { return testUUID, nil }

type fixedProfileReader struct{}

func (fixedProfileReader) Read(context.Context, string) (domain.Snapshot, error) {
	return domain.Snapshot{}, nil
}
func (fixedProfileReader) ResolveNickname(context.Context, string) (profilestore.NicknameResolution, error) {
	return profilestore.NicknameResolution{}, nil
}

type fixedDurable struct{}

func (fixedDurable) FirstLogin(context.Context, sessionstore.FirstLoginInput) (sessionstore.LoginReceipt, error) {
	return sessionstore.LoginReceipt{}, nil
}
func (fixedDurable) KnownLogin(context.Context, sessionstore.KnownLoginInput) (operation.EffectReceipt, error) {
	return operation.EffectReceipt{}, nil
}
func (fixedDurable) ResolveLogin(context.Context, sessionstore.LoginOutcomeKey) error { return nil }
func (fixedDurable) Timeout(context.Context, sessionstore.TimeoutInput) (operation.EffectReceipt, error) {
	return operation.EffectReceipt{}, nil
}
