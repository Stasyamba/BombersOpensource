package room

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/match"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/matchmaking"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/ownership"
	lobbyroom "github.com/Stasyamba/BombersOpensource/server/internal/app/room/registry"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/Stasyamba/BombersOpensource/server/internal/botbehavior"
	"github.com/Stasyamba/BombersOpensource/server/internal/botcontrol"
	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	domainprofile "github.com/Stasyamba/BombersOpensource/server/internal/profile"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/botassignments"
	lootstore "github.com/Stasyamba/BombersOpensource/server/internal/storage/loot"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/preparation"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/quicksearch"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/requeue"
	resultstore "github.com/Stasyamba/BombersOpensource/server/internal/storage/result"
	telemetryarchive "github.com/Stasyamba/BombersOpensource/server/internal/telemetry"
)

// CoordinatorDependencies explicitly names the durable and in-memory services
// used by room preparation. It deliberately excludes HTTP, sockets, pool and
// telemetry archive ownership, which remain bootstrap/transport concerns.
// CoordinatorProfileReader is the explicit profile read/version seam needed
// while a room is being prepared. It is independent of HTTP transport.
type CoordinatorProfileReader interface {
	session.ProfileReader
	Version(context.Context, string) (int64, error)
}

type preparationStore interface {
	Create(context.Context, preparation.CreateInput) error
	Ready(context.Context, preparation.ReadyInput) (preparation.ReadyReceipt, error)
	ResolveReady(context.Context, preparation.ReadyInput) (preparation.ReadyReceipt, error)
	Leave(context.Context, preparation.LeaveInput) (preparation.LeaveReceipt, error)
	Start(context.Context, preparation.StartInput) (preparation.StartReceipt, error)
	ResolveStart(context.Context, preparation.StartInput) (preparation.StartReceipt, error)
}

type QuickAttemptStore interface {
	Used(context.Context, string, string) (bool, error)
	Reserve(context.Context, string, string, int64, time.Time) (bool, error)
	AbortUnlinked(context.Context, quicksearch.ReserveIntent, string, time.Time) error
	Link(context.Context, string, string, string, string, time.Time) error
	Cancel(context.Context, string, string, int64, time.Time) error
	Finish(context.Context, string, string, string, string, time.Time) error
	Latest(context.Context, string) (quicksearch.Record, bool, error)
}

type RequeueStore interface {
	Resolved(context.Context, requeue.Input) (bool, error)
	Release(context.Context, requeue.Input, time.Time) error
}

type CoordinatorDependencies struct {
	Requeue        RequeueStore
	Sessions       *session.Manager
	Owner          *ownership.Manager
	Preparation    *preparation.Store
	Results        *resultstore.Store
	ResultReader   *resultstore.Reader
	Loot           *lootstore.Store
	ProfileReader  CoordinatorProfileReader
	Release        catalog.Release
	Clock          session.Clock
	Rooms          *lobbyroom.Registry
	ActorMetrics   *telemetryarchive.ActorMetrics
	QuickPolicy    matchmaking.Config
	BotProfiles    []domainprofile.Snapshot
	Bots           botcontrol.Dispatcher
	QuickAttempts  QuickAttemptStore
	BotAssignments *botassignments.Store
	BotCatalog     *botbehavior.OrdinaryCatalog

	RememberParticipation func(string, []session.ActorBinding)
	ExtendParticipation   func(string)
}

// Coordinator is the sole owner of room composition, preparation attempts,
// actors and their lifecycle work. It has no transport, HTTP or pool handle.
type Coordinator struct {
	requeue               RequeueStore
	sessions              *session.Manager
	owner                 *ownership.Manager
	preparation           preparationStore
	results               *resultstore.Store
	resultReader          *resultstore.Reader
	loot                  *lootstore.Store
	profileReader         CoordinatorProfileReader
	release               catalog.Release
	clock                 session.Clock
	rooms                 *lobbyroom.Registry
	botCatalog            *botbehavior.OrdinaryCatalog
	quickPolicy           matchmaking.Config
	botProfiles           []domainprofile.Snapshot
	bots                  botcontrol.Dispatcher
	quickAttempts         QuickAttemptStore
	assignmentStore       *botassignments.Store
	quickByProfile        map[string]*quickSearch
	quickRooms            map[string]*quickRoom
	quickBotShortfalls    atomic.Uint64
	quickReserveAborts    []quickReserveAbort
	quickReserveAbortLive bool
	quickReserveRetryAt   time.Time
	botHeld               map[string]string
	botQuarantine         map[string]string
	botAssignments        map[string]*botAssignment

	telemetryProcessMetrics *telemetryarchive.ActorMetrics
	telemetryClock          telemetryarchive.Clock
	rememberParticipation   func(string, []session.ActorBinding)
	extendParticipation     func(string)

	mu            sync.Mutex
	attempts      map[string]*roomAttempt
	actorRooms    map[*match.Owner]string
	activeActors  activeActorIndex
	pendingExpiry map[string]session.Expiration
	workers       sync.WaitGroup
	stopping      bool
	done          chan struct{}
}

func NewCoordinator(deps CoordinatorDependencies) (*Coordinator, error) {
	if deps.Sessions == nil || deps.Owner == nil || deps.Preparation == nil || deps.Results == nil || deps.ResultReader == nil || deps.Loot == nil || deps.ProfileReader == nil || deps.Clock == nil || deps.Rooms == nil || deps.QuickAttempts == nil || deps.RememberParticipation == nil || deps.ExtendParticipation == nil {
		return nil, errors.New("playable room coordinator: invalid dependencies")
	}
	if deps.QuickPolicy.FirstBotDelay <= 0 || deps.QuickPolicy.NextBotInterval <= 0 || deps.QuickPolicy.FallbackWait <= 0 {
		deps.QuickPolicy = matchmaking.DefaultConfig()
	}
	return &Coordinator{
		requeue:  deps.Requeue,
		sessions: deps.Sessions, owner: deps.Owner, preparation: deps.Preparation,
		results: deps.Results, resultReader: deps.ResultReader, loot: deps.Loot, profileReader: deps.ProfileReader,
		release: deps.Release, clock: deps.Clock, rooms: deps.Rooms,
		botCatalog: deps.BotCatalog, quickPolicy: deps.QuickPolicy, botProfiles: deps.BotProfiles, bots: deps.Bots, quickAttempts: deps.QuickAttempts, assignmentStore: deps.BotAssignments,
		quickByProfile: map[string]*quickSearch{}, quickRooms: map[string]*quickRoom{}, botHeld: map[string]string{}, botQuarantine: map[string]string{}, botAssignments: map[string]*botAssignment{},
		telemetryProcessMetrics: deps.ActorMetrics,
		rememberParticipation:   deps.RememberParticipation,
		extendParticipation:     deps.ExtendParticipation, attempts: map[string]*roomAttempt{},
		actorRooms: map[*match.Owner]string{}, activeActors: newActiveActorIndex(),
		pendingExpiry: map[string]session.Expiration{}, done: make(chan struct{}),
	}, nil
}

// QuickBotShortfalls counts rooms in which a due bot assignment found no
// eligible free profile. Actual time-to-start remains in quick_search_attempts.
func (c *Coordinator) QuickBotShortfalls() uint64 {
	return c.quickBotShortfalls.Load()
}

func (c *Coordinator) readProfile(ctx context.Context, profileID string) (domainprofile.Snapshot, error) {
	return c.profileReader.Read(ctx, profileID)
}
func (c *Coordinator) profileVersion(profileID string) (int64, error) {
	return c.profileReader.Version(context.Background(), profileID)
}

// Start publishes the completed bootstrap clock before launching lifecycle work.
// Bootstrap calls it once, before serving requests.
func (c *Coordinator) Start(clock telemetryarchive.Clock) {
	c.mu.Lock()
	c.telemetryClock = clock
	c.startLifecycleLocked(c.expireLoop)
	c.startLifecycleLocked(c.quickLoop)
	c.mu.Unlock()
}

// BeginStop revokes lifecycle admission and stops every actor. The outer
// composition may then close transport sockets before Join waits all work.
func (c *Coordinator) BeginStop() {
	c.mu.Lock()
	if c.stopping {
		c.mu.Unlock()
		return
	}
	c.stopping = true
	close(c.done)
	actors := make([]*match.Owner, 0, len(c.actorRooms))
	for actor := range c.actorRooms {
		actors = append(actors, actor)
	}
	c.actorRooms = map[*match.Owner]string{}
	c.activeActors.clear()
	c.mu.Unlock()
	for _, actor := range actors {
		actor.StopAndRequestTerminal(app.MatchTerminalGenerationStopped)
	}
}

func (c *Coordinator) Join() { c.workers.Wait() }
