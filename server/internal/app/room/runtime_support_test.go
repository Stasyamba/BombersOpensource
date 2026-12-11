//go:build integration

package room

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"sync"
	"time"

	application "github.com/Stasyamba/BombersOpensource/server/internal/app"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/ownership"
	room "github.com/Stasyamba/BombersOpensource/server/internal/app/room/registry"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	domainprofile "github.com/Stasyamba/BombersOpensource/server/internal/profile"
	catalogstore "github.com/Stasyamba/BombersOpensource/server/internal/storage/catalog"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/energy"
	lootstore "github.com/Stasyamba/BombersOpensource/server/internal/storage/loot"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	outboxstore "github.com/Stasyamba/BombersOpensource/server/internal/storage/outbox"
	storageowner "github.com/Stasyamba/BombersOpensource/server/internal/storage/ownership"
	storagepool "github.com/Stasyamba/BombersOpensource/server/internal/storage/pool"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/preparation"
	profilestore "github.com/Stasyamba/BombersOpensource/server/internal/storage/profile"
	storageprogression "github.com/Stasyamba/BombersOpensource/server/internal/storage/progression"
	purchasestore "github.com/Stasyamba/BombersOpensource/server/internal/storage/purchase"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/quicksearch"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/recovery"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/requeue"
	resultstore "github.com/Stasyamba/BombersOpensource/server/internal/storage/result"
	sessionstore "github.com/Stasyamba/BombersOpensource/server/internal/storage/session"
	telemetryarchive "github.com/Stasyamba/BombersOpensource/server/internal/telemetry"
	"github.com/Stasyamba/BombersOpensource/server/internal/transport"
	"github.com/google/uuid"
)

// runtimeFixture is the historical integration fixture composition. Production
// resources and shutdown are assembled independently in cmd/playable. The
// fixture uses the same application owners, stores and transport handlers;
// only its clock/profile-reader injection differs.
type runtimeFixture struct {
	*Coordinator
	pool             *storagepool.Pool
	ops              *operation.Store
	profiles         *profilestore.Store
	sessions         *session.Manager
	owner            *ownership.Manager
	profilesOwner    *application.ProfileService
	notifications    *application.NotificationService
	transportSockets *transport.SocketRegistry
	closeOnce        sync.Once
	handlerOnce      sync.Once
	handler          http.Handler
}

const cookieName = "bombers_playable"

const maxNotificationCursorLength = 512 // Existing transport contract.
const notificationJobLimit = application.NotificationJobLimit

var errSessionCredential = errors.New("session credential is missing or invalid")

const (
	wireProtocolVersion = 1
	maxWSMessageBytes   = 4 << 10
	wsInputBurst        = 30
)

type testLocations struct{ release catalog.Release }

func (locations testLocations) Available(profile domainprofile.Snapshot, code string) bool {
	location, ok := locations.release.Location(code)
	return ok && int(profile.Level) >= location.RequiredLevel
}

type appClock struct{}

func (appClock) Now() time.Time { return time.Now() }

type appIDs struct{}

func (appIDs) NewID() (string, error) { return uuid.NewString(), nil }

func newRuntimeFixture(ctx context.Context, databaseURL, contentRoot string) (*runtimeFixture, error) {
	return newRuntimeFixtureWith(ctx, databaseURL, contentRoot, appClock{}, nil)
}

// newRuntimeFixtureWith permits integration tests to control session time and pause the
// real profile read. Production always supplies the defaults through
// newRuntimeFixture.
func newRuntimeFixtureWith(ctx context.Context, databaseURL, contentRoot string, clock session.Clock, profileReader CoordinatorProfileReader) (*runtimeFixture, error) {
	pool, err := storagepool.Open(ctx, storagepool.Config{ConnectionString: databaseURL, MaxConns: 8, MaxConnIdleTime: time.Minute, MaxConnLifetime: time.Hour, MaxConnLifetimeJitter: time.Minute, AcquireTimeout: time.Second, SQLTimeout: 2 * time.Second})
	if err != nil {
		return nil, err
	}
	fys := os.DirFS(contentRoot)
	release, err := catalog.LoadFirstRelease(fys)
	if err != nil {
		pool.Close()
		return nil, err
	}
	raw, err := fs.ReadFile(fys, catalog.FirstReleasePath)
	if err != nil {
		pool.Close()
		return nil, err
	}
	if err := catalogstore.Seed(ctx, pool, release, raw); err != nil {
		pool.Close()
		return nil, err
	}
	owner, err := ownership.New(storageowner.New(pool), ownership.Config{InstanceID: uuid.NewString()})
	if err != nil {
		pool.Close()
		return nil, err
	}
	if _, err := owner.Acquire(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	ops := operation.New(pool)
	energyStore := energy.New(ops)
	profiles := profilestore.New()
	progressionStore := storageprogression.New(energyStore)
	results := resultstore.New(ops, energyStore, progressionStore)
	if err := recovery.PriorGeneration(ctx, pool, results, owner.Snapshot().Generation); err != nil {
		_ = owner.Stop(context.Background())
		pool.Close()
		return nil, err
	}
	coordinatorReader := profilestore.NewReader(pool, profiles)
	if profileReader == nil {
		profileReader = coordinatorReader
	}
	purchases := purchasestore.New(ops)
	readProfile := application.ProfileReader(func(ctx context.Context, profileID string) (domainprofile.Snapshot, error) {
		return profileReader.Read(ctx, profileID)
	})
	generation := application.Generation(func() int64 { return owner.Snapshot().Generation })
	purchaseService, err := application.NewPurchase(application.PurchaseConfig{Release: release, Purchases: purchases, ReadProfile: readProfile, Generation: generation})
	if err != nil {
		_ = owner.Stop(context.Background())
		pool.Close()
		return nil, err
	}
	characterService, err := application.NewCharacter(application.CharacterConfig{Release: release, Purchases: purchases, ReadProfile: readProfile, Generation: generation})
	if err != nil {
		_ = owner.Stop(context.Background())
		pool.Close()
		return nil, err
	}
	sessions, err := session.New(session.Config{Durable: sessionstore.New(ops, profiles), ProfileReader: profileReader, Ownership: owner, AdmissionReady: true, Clock: clock, IDs: appIDs{}, Tokens: rand.Reader, Starter: release.Manifest().Starter})
	if err != nil {
		_ = owner.Stop(context.Background())
		pool.Close()
		return nil, err
	}
	passwords, err := room.NewArgon2ID(room.Argon2IDConfig{MaxConcurrent: 2})
	if err != nil {
		_ = sessions.Close(context.Background())
		_ = owner.Stop(context.Background())
		pool.Close()
		return nil, err
	}
	registry, err := room.New(room.Config{Sessions: sessions, Locations: testLocations{release: release}, Passwords: passwords, Now: clock.Now})
	if err != nil {
		_ = sessions.Close(context.Background())
		_ = owner.Stop(context.Background())
		pool.Close()
		return nil, err
	}
	outbox := outboxstore.New(pool)
	app := &runtimeFixture{pool: pool, ops: ops, profiles: profiles, sessions: sessions, owner: owner, notifications: application.NewNotificationService(sessions, outbox), transportSockets: transport.NewSocketRegistry()}
	history := application.NewTelemetryHistory()

	coordinator, err := NewCoordinator(CoordinatorDependencies{Requeue: requeue.New(pool),
		Sessions: sessions, Owner: owner, Preparation: preparation.New(ops, energyStore), Results: results, ResultReader: resultstore.NewReader(pool), Loot: lootstore.New(ops), ProfileReader: coordinatorReader, Release: release, Clock: clock, Rooms: registry, ActorMetrics: &telemetryarchive.ActorMetrics{},
		QuickAttempts: quicksearch.New(pool), RememberParticipation: history.Remember, ExtendParticipation: history.Extend,
	})
	if err != nil {
		_ = sessions.Close(context.Background())
		_ = owner.Stop(context.Background())
		pool.Close()
		return nil, err
	}
	app.Coordinator = coordinator
	app.profilesOwner = application.NewProfileService(application.ProfileDependencies{ControlsIntro: coordinatorReader, Sessions: sessions, Purchase: purchaseService, Character: characterService, Release: release, Clock: clock, Gate: app})
	coordinator.Start(telemetryarchive.Clock{})
	return app, nil
}
func (a *runtimeFixture) Close() {
	a.closeOnce.Do(func() {
		if a.Coordinator != nil {
			a.BeginStop()
		}
		if a.transportSockets != nil {
			a.transportSockets.CloseAndJoin()
		}
		if a.Coordinator != nil {
			a.Join()
		}
		_ = a.sessions.Close(context.Background())
		_ = a.owner.Stop(context.Background())

		a.pool.Close()
	})
}

func (a *runtimeFixture) Handler() http.Handler {
	a.handlerOnce.Do(func() { a.handler = a.newHandler() })
	return a.handler
}

func (a *runtimeFixture) newHandler() http.Handler {
	return transport.NewHandler(transport.Services{Health: a.Coordinator, Profiles: a.profilesOwner, State: a.Coordinator, Lobby: a.Coordinator, Rooms: a.Coordinator, Notifications: a.notifications, Matches: a.Coordinator, Sockets: a.transportSockets})
}

func (a *runtimeFixture) resume(r *http.Request) (session.LoginResult, error) {
	token, err := sessionToken(r)
	if err != nil {
		return session.LoginResult{}, err
	}
	return a.sessions.ResumeActivity(r.Context(), token)
}

func sessionToken(r *http.Request) ([]byte, error) {
	cookie, err := r.Cookie(cookieNameFor(r))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errSessionCredential, err)
	}
	token, err := base64.RawURLEncoding.DecodeString(cookie.Value)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errSessionCredential, err)
	}
	return token, nil
}
func contextID(r *http.Request) string {
	value := r.PathValue("context")
	if len(value) < 12 || len(value) > 80 {
		return ""
	}
	for _, r := range value {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
			return ""
		}
	}
	return value
}
func cookieNameFor(r *http.Request) string {
	if value := contextID(r); value != "" {
		return cookieName + "_" + value
	}
	return cookieName
}
