package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/matchmaking"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/ownership"
	roomapp "github.com/Stasyamba/BombersOpensource/server/internal/app/room"
	room "github.com/Stasyamba/BombersOpensource/server/internal/app/room/registry"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/Stasyamba/BombersOpensource/server/internal/botbehavior"
	"github.com/Stasyamba/BombersOpensource/server/internal/botcontrol"
	"github.com/Stasyamba/BombersOpensource/server/internal/botpool"
	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	domainprofile "github.com/Stasyamba/BombersOpensource/server/internal/profile"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/botassignments"
	catalogstore "github.com/Stasyamba/BombersOpensource/server/internal/storage/catalog"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/energy"
	lootstore "github.com/Stasyamba/BombersOpensource/server/internal/storage/loot"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/offline"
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

// generation owns process resources and their shutdown order. Application
// owners contain no pool, socket registry, archive, or HTTP handler.
type generation struct {
	coordinator *roomapp.Coordinator
	sessions    *session.Manager
	owner       *ownership.Manager
	sockets     *transport.SocketRegistry
	telemetry   *telemetryRuntime
	pool        *storagepool.Pool
	closeOnce   sync.Once
}

func (g *generation) Health() error { return g.coordinator.Health() }
func (g *generation) Close() {
	g.closeOnce.Do(func() {
		g.coordinator.BeginStop()
		g.sockets.CloseAndJoin()
		g.coordinator.Join()
		_ = g.sessions.Close(context.Background())
		_ = g.owner.Stop(context.Background())
		g.telemetry.close()
		g.pool.Close()
	})
}

type wallClock struct{}

func (wallClock) Now() time.Time { return time.Now() }

type sessionIDs struct{}

func (sessionIDs) NewID() (string, error) { return uuid.NewString(), nil }

type locations struct{ release catalog.Release }

func (l locations) Available(profile domainprofile.Snapshot, code string) bool {
	location, ok := l.release.Location(code)
	return ok && int(profile.Level) >= location.RequiredLevel
}

func newGeneration(ctx context.Context, databaseURL, contentRoot string, options TelemetryOptions) (*runningApp, error) {
	return newGenerationWithDistribution(ctx, databaseURL, contentRoot, options, playableDistributionProviders())
}

func playableDistributionProviders() app.DistributionProviders {
	return app.DistributionProviders{}
}

func nicknameLoginPolicy(providers app.DistributionProviders) (bool, error) {
	nicknameLogin := true
	if setting := os.Getenv("BOMBERS_LEGACY_NICKNAME_LOGIN"); setting != "" {
		var err error
		nicknameLogin, err = strconv.ParseBool(setting)
		if err != nil {
			return false, fmt.Errorf("BOMBERS_LEGACY_NICKNAME_LOGIN must be a boolean")
		}
	}
	if !nicknameLogin && len(providers.Logins) == 0 {
		return false, fmt.Errorf("at least one login provider is required when nickname login is disabled")
	}
	if err := providers.ValidateLogins(); err != nil {
		return false, err
	}
	return nicknameLogin, nil
}

// The common server shares one profile owner, session manager and match
// coordinator for every registered distribution authority and merchant.
func newGenerationWithDistribution(ctx context.Context, databaseURL, contentRoot string, options TelemetryOptions, providers app.DistributionProviders) (*runningApp, error) {
	nicknameLogin, err := nicknameLoginPolicy(providers)
	if err != nil {
		return nil, err
	}
	quickPolicy, botPoolSize, err := quickRuntimeConfig()
	if err != nil {
		return nil, err
	}
	botCatalog, err := botbehavior.LoadOrdinaryCatalog(os.Getenv("BOMBERS_BOT_CATALOG"))
	if err != nil {
		return nil, err
	}
	var botDispatcher botcontrol.Dispatcher
	gameBotToken := os.Getenv("BOMBERS_BOTS_GAME_TOKEN")
	if endpoint := os.Getenv("BOMBERS_BOTS_URL"); endpoint != "" {
		if gameBotToken == "" {
			return nil, fmt.Errorf("BOMBERS_BOTS_GAME_TOKEN required with BOMBERS_BOTS_URL")
		}
		botDispatcher, err = botcontrol.NewClient(endpoint, os.Getenv("BOMBERS_BOTS_CONTROL_TOKEN"))
		if err != nil {
			return nil, err
		}
	}
	pool, err := storagepool.Open(ctx, storagepool.Config{ConnectionString: databaseURL, MaxConns: 8, MaxConnIdleTime: time.Minute, MaxConnLifetime: time.Hour, MaxConnLifetimeJitter: time.Minute, AcquireTimeout: time.Second, SQLTimeout: 2 * time.Second})
	if err != nil {
		return nil, err
	}
	success := false
	defer func() {
		if !success {
			pool.Close()
		}
	}()
	content := os.DirFS(contentRoot)
	release, err := catalog.LoadFirstRelease(content)
	if err != nil {
		return nil, err
	}
	if err := botpool.ValidateAppearanceCatalog(release.Manifest()); err != nil {
		return nil, err
	}
	if err := requireEarlyProgressCutover(ctx, pool); err != nil {
		return nil, err
	}
	raw, err := fs.ReadFile(content, catalog.FirstReleasePath)
	if err != nil {
		return nil, err
	}
	if err := catalogstore.Seed(ctx, pool, release, raw); err != nil {
		return nil, err
	}
	owner, err := ownership.New(storageowner.New(pool), ownership.Config{InstanceID: uuid.NewString()})
	if err != nil {
		return nil, err
	}
	if _, err := owner.Acquire(ctx); err != nil {
		return nil, err
	}
	if err := offline.RequireActive(ctx, pool); err != nil {
		_ = owner.Stop(context.Background())
		return nil, err
	}
	quickAttempts := quicksearch.New(pool)
	if err := quickAttempts.Recover(ctx, owner.Snapshot().Generation, time.Now().UTC()); err != nil {
		return nil, err
	}
	assignmentStore := botassignments.New(pool)
	if err := assignmentStore.Recover(ctx, owner.Snapshot().Generation, time.Now().UTC()); err != nil {
		return nil, err
	}
	defer func() {
		if !success {
			_ = owner.Stop(context.Background())
		}
	}()
	operations := operation.New(pool)
	energyStore := energy.New(operations)
	profiles := profilestore.New()
	progression := storageprogression.New(energyStore)
	results := resultstore.New(operations, energyStore, progression)
	if err := recovery.PriorGeneration(ctx, pool, results, owner.Snapshot().Generation); err != nil {
		return nil, err
	}
	reader := profilestore.NewReader(pool, profiles)
	purchases := purchasestore.New(operations)
	readProfile := app.ProfileReader(reader.Read)
	ownerGeneration := app.Generation(func() int64 { return owner.Snapshot().Generation })
	purchase, err := app.NewPurchase(app.PurchaseConfig{Release: release, Purchases: purchases, ReadProfile: readProfile, Generation: ownerGeneration})
	if err != nil {
		return nil, err
	}
	character, err := app.NewCharacter(app.CharacterConfig{Release: release, Purchases: purchases, ReadProfile: readProfile, Generation: ownerGeneration})
	if err != nil {
		return nil, err
	}
	clock := wallClock{}
	sessions, err := session.New(session.Config{Durable: sessionstore.New(operations, profiles), ProfileReader: reader, Ownership: owner, AdmissionReady: true, Clock: clock, IDs: sessionIDs{}, Tokens: rand.Reader, Starter: release.Manifest().Starter})
	if err != nil {
		return nil, err
	}
	defer func() {
		if !success {
			_ = sessions.Close(context.Background())
		}
	}()
	// Names must be reserved before human admission even when the external
	// executor is disabled. Otherwise a partial pool leaves manifest names
	// available to a human and cannot be completed on the next startup.
	if botPoolSize != botpool.Size {
		return nil, fmt.Errorf("named bot pool requires exactly %d slots", botpool.Size)
	}
	botProfiles, err := sessions.ProvisionNamedBots(ctx, release.Manifest().Levels)
	if err != nil {
		return nil, err
	}
	passwords, err := room.NewArgon2ID(room.Argon2IDConfig{MaxConcurrent: 2})
	if err != nil {
		return nil, err
	}
	registry, err := room.New(room.Config{Sessions: sessions, Locations: locations{release: release}, Passwords: passwords, Now: clock.Now})
	if err != nil {
		return nil, err
	}
	history := app.NewTelemetryHistory()
	diagnostics := &telemetryRuntime{telemetryProcessMetrics: &telemetryarchive.ActorMetrics{}}
	coordinator, err := roomapp.NewCoordinator(roomapp.CoordinatorDependencies{Requeue: requeue.New(pool),
		Sessions: sessions, Owner: owner, Preparation: preparation.New(operations, energyStore), Results: results, ResultReader: resultstore.NewReader(pool), Loot: lootstore.New(operations), ProfileReader: reader,
		Release: release, Clock: clock, Rooms: registry, ActorMetrics: diagnostics.telemetryProcessMetrics,
		BotCatalog: botCatalog, QuickPolicy: quickPolicy, BotProfiles: botProfiles, Bots: botDispatcher, QuickAttempts: quickAttempts, BotAssignments: assignmentStore,
		RememberParticipation: history.Remember, ExtendParticipation: history.Extend,
	})
	if err != nil {
		return nil, err
	}
	profileService := app.NewProfileService(app.ProfileDependencies{ControlsIntro: reader, Sessions: sessions, Purchase: purchase, Character: character, Release: release, Clock: clock, Gate: coordinator})
	distribution, err := app.NewDistribution(profileService, operations, ownerGeneration, providers)
	if err != nil {
		return nil, err
	}
	notifications := app.NewNotificationService(sessions, outboxstore.New(pool))
	authorization := app.NewTelemetryAccess(sessions, coordinator, history, options.DiagnosticsToken)
	if err := diagnostics.enable(options, authorization, coordinator.QuickBotShortfalls); err != nil {
		log.Printf("telemetry disabled: %v", err)
	}
	coordinator.Start(diagnostics.telemetryClock)
	sockets := transport.NewSocketRegistry()
	var receiver http.Handler
	if diagnostics.telemetryReceiver != nil {
		receiver = diagnostics.telemetryReceiver.Handler()
	}
	handler := transport.NewHandler(transport.Services{Health: coordinator, Profiles: profileService, Distribution: distribution, DisableNicknameLogin: !nicknameLogin, State: coordinator, Lobby: coordinator, Rooms: coordinator, Notifications: notifications, Matches: coordinator, Sockets: sockets, Telemetry: receiver, BotAdmission: coordinator, BotGameToken: gameBotToken})
	service := &generation{coordinator: coordinator, sessions: sessions, owner: owner, sockets: sockets, telemetry: diagnostics, pool: pool}
	success = true
	return &runningApp{service: service, handler: handler}, nil
}

func quickRuntimeConfig() (matchmaking.Config, int, error) {
	cfg := matchmaking.DefaultConfig()
	for _, entry := range []struct {
		name   string
		target *time.Duration
	}{{"BOMBERS_QUICK_FIRST_BOT_DELAY", &cfg.FirstBotDelay}, {"BOMBERS_QUICK_NEXT_BOT_INTERVAL", &cfg.NextBotInterval}, {"BOMBERS_QUICK_FALLBACK_WAIT", &cfg.FallbackWait}} {
		if raw := os.Getenv(entry.name); raw != "" {
			v, err := time.ParseDuration(raw)
			if err != nil || v < 100*time.Millisecond || v > time.Minute {
				return cfg, 0, fmt.Errorf("invalid %s", entry.name)
			}
			*entry.target = v
		}
	}
	size := botpool.Size
	if raw := os.Getenv("BOMBERS_BOT_POOL_SIZE"); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 1 || v > botpool.Size {
			return cfg, 0, fmt.Errorf("invalid BOMBERS_BOT_POOL_SIZE")
		}
		size = v
	}
	return cfg, size, nil
}
