package match

import (
	"context"
	"errors"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/Stasyamba/BombersOpensource/server/internal/botcontrol"
	telemetryarchive "github.com/Stasyamba/BombersOpensource/server/internal/telemetry"
)

var ErrControlBusy = errors.New("match: control mailbox is full")

type ForfeitAck uint8

const (
	ForfeitAccepted ForfeitAck = iota + 1
	ForfeitAlreadyAccepted
	ForfeitExpired
	ForfeitRejected
)

type Config struct {
	ArenaCode  string
	StartedAt  time.Time
	Clock      telemetryarchive.Clock
	Metrics    *telemetryarchive.ActorMetrics
	Seed       uint64
	Characters map[string]string
	Colors     map[string]string
	Levels     map[string]int16
	BotTypes   map[string]string
}

// Configure applies immutable room facts before Run. It must not race the owner loop.
func (a *Owner) Configure(config Config) {
	a.startedAt = config.StartedAt
	if config.ArenaCode != "" {
		a.arenaCode = config.ArenaCode
	}
	if config.Clock.Epoch != "" {
		a.telemetryClock = config.Clock
	}
	if config.Metrics != nil {
		a.telemetryMetrics = config.Metrics
	}
	a.random = rand.New(rand.NewPCG(config.Seed, config.Seed^0x9e3779b97f4a7c15))
	for profileID, character := range config.Characters {
		a.characters[profileID] = character
	}
	for profileID, color := range config.Colors {
		a.colors[profileID] = color
	}
	for profileID, kind := range config.BotTypes {
		a.botTypes[profileID] = botcontrol.PublicBotType(kind)
	}
	for profileID, level := range config.Levels {
		a.levels[profileID] = level
	}
}

// BindSessions records the committed session generation before Run. It must not race the owner loop.
func (a *Owner) BindSessions(bindings []session.ActorBinding, startedAt time.Time) {
	a.bindSessions(bindings, startedAt)
}
func (a *Owner) Run()                               { a.run() }
func (a *Owner) Stop()                              { a.stop() }
func (a *Owner) Lost() <-chan struct{}              { return a.lost }
func (a *Owner) Finished() <-chan struct{}          { return a.finished }
func (a *Owner) DurableEvents() <-chan DurableEvent { return a.durable }
func (a *Owner) MatchID() string                    { return a.matchID }
func (a *Owner) Authorizes(profileID, sessionID string) bool {
	return a.authorizes(profileID, sessionID)
}

// Preview returns the countdown snapshot before Run starts.
func (a *Owner) Preview() app.MatchView { return a.preview() }

func (a *Owner) SubmitForfeit(profileID string) error {
	select {
	case <-a.finished:
		return app.ErrMatchUnavailable
	case a.inputs <- input{profileID: profileID, kind: "forfeit"}:
		return nil
	default:
		return app.ErrMatchBusy
	}
}

func (a *Owner) RequestForfeit(ctx context.Context, profileID, sessionID string) (ForfeitAck, error) {
	return a.requestForfeit(ctx, profileID, sessionID)
}

// StopAndRequestTerminal establishes that the owner loop has stopped before
// traversing subscriptions. It prevents an external lifecycle caller from
// racing a registration against terminal delivery.
func (a *Owner) StopAndRequestTerminal(cause app.MatchTerminalCause) {
	a.Stop()
	for _, group := range a.subscriptions {
		for client := range group {
			client.requestClose(cause)
		}
	}
	// Stop closed admission under the same gate as register. An accepted add
	// may still be queued if the loop selected done first; no later add can
	// arrive after this drain. Remove notifications need no terminal delivery.
	for {
		select {
		case registration := <-a.subscriptionChanges:
			if registration.add {
				registration.subscription.requestClose(cause)
			}
		default:
			return
		}
	}
}

// Connect attaches one verified session to the owner. The caller has already
// established room membership; this method owns only bounded match admission.
func (a *Owner) Connect(ctx context.Context, sessions *session.Manager, identity session.SessionIdentity) (app.MatchConnection, error) {
	// Same narrow gate as RevokeParticipation: an admission retained across HTTP
	// Upgrade cannot attach after release. No lobby mutex or SQL on this path.
	a.registrationMu.Lock()
	defer a.registrationMu.Unlock()
	if a.registrationStopped || ownerFinished(a) {
		return nil, app.ErrMatchUnavailable
	}
	if a.revokedAdmissions[identity.ProfileID] == identity.SessionID {
		return nil, app.ErrMatchNotParticipant
	}

	connection, err := sessions.Attach(ctx, identity.SessionID)
	if err != nil {
		return nil, app.SessionFailure(err)
	}
	if ownerFinished(a) {
		_ = sessions.Detach(context.Background(), connection)
		return nil, app.ErrMatchUnavailable
	}
	client := &subscription{out: make(chan app.MatchView, 1), done: make(chan struct{}), closes: make(chan app.MatchTerminal, 1), metrics: a.telemetryMetrics}
	if err := a.registerLocked(identity.ProfileID, client); err != nil {
		_ = sessions.Detach(context.Background(), connection)
		return nil, err
	}
	return &Connection{sessions: sessions, identity: identity, owner: a, session: connection, subscription: client}, nil
}

// RevokeParticipation fences every retained admission for this exact old owner.
// It is called only after durable release, outside the realtime owner loop.
func (a *Owner) RevokeParticipation(profileID, sessionID string) {
	a.registrationMu.Lock()
	defer a.registrationMu.Unlock()
	if a.revokedAdmissions == nil {
		a.revokedAdmissions = make(map[string]string)
	}
	a.revokedAdmissions[profileID] = sessionID
}

// CloseAdmissions fences an old terminal owner before its room is unpublished.
// Existing subscriptions may finish their ordinary close sequence independently.
func (a *Owner) CloseAdmissions() {
	a.registrationMu.Lock()
	a.registrationStopped = true
	a.registrationMu.Unlock()
}

func (a *Owner) register(profileID string, client *subscription) error {
	a.registrationMu.Lock()
	defer a.registrationMu.Unlock()
	return a.registerLocked(profileID, client)
}
func (a *Owner) registerLocked(profileID string, client *subscription) error {
	if a.registrationStopped {
		return app.ErrMatchUnavailable
	}
	select {
	case <-a.finished:
		return app.ErrMatchUnavailable
	case a.subscriptionChanges <- subscriptionChange{profileID: profileID, subscription: client, add: true}:
		return nil
	default:
		return app.ErrMatchConnectBusy
	}
}

type Connection struct {
	sessions     *session.Manager
	identity     session.SessionIdentity
	owner        *Owner
	session      session.Connection
	subscription *subscription
	closeOnce    sync.Once
}

func (c *Connection) Snapshots() <-chan app.MatchView     { return c.subscription.out }
func (c *Connection) Terminals() <-chan app.MatchTerminal { return c.subscription.closes }
func (c *Connection) Done() <-chan struct{}               { return c.subscription.done }
func (c *Connection) RequestTerminal(value app.MatchTerminal) {
	c.subscription.requestClose(value.Cause)
}
func (c *Connection) TerminalRequest() (app.MatchTerminal, bool) {
	value := c.subscription.terminalRequested.Load()
	if value == nil {
		return app.MatchTerminal{}, false
	}
	return *value, true
}
func (c *Connection) ObserveWriter(duration time.Duration, dropped bool) {
	if c.subscription.metrics != nil {
		c.subscription.metrics.ObserveWriter(uint64(duration.Microseconds()), dropped)
	}
}
func (c *Connection) BindTransportLifecycle(handlerDone, writerDone, closerDone <-chan struct{}) {
	c.subscription.handlerDone, c.subscription.writerDone, c.subscription.closerDone = handlerDone, writerDone, closerDone
}
func (c *Connection) Stop() { c.subscription.stop() }
func (c *Connection) Submit(_ context.Context, request app.MatchInput) error {
	if err := c.sessions.Activity(context.Background(), c.session, session.AuthenticatedRequest); err != nil {
		return app.SessionFailure(err)
	}
	if request.Kind == "heartbeat" {
		return nil
	}
	value := input{profileID: c.identity.ProfileID, sessionID: c.identity.SessionID, controller: c.session.Admission(), controllerBound: true, kind: request.Kind, direction: request.Direction, item: request.Item, pressed: request.Pressed, cursor: request.Cursor}
	select {
	case c.owner.inputs <- value:
		return nil
	default:
		return app.ErrMatchBusy
	}
}
func (c *Connection) Close() {
	c.closeOnce.Do(func() {
		c.subscription.stop()
		_ = c.sessions.Detach(context.Background(), c.session)
		registration := subscriptionChange{profileID: c.identity.ProfileID, subscription: c.subscription}
		select {
		case <-c.owner.finished:
		case c.owner.subscriptionChanges <- registration:
		}
	})
}

func ownerFinished(owner *Owner) bool {
	select {
	case <-owner.finished:
		return true
	default:
		return false
	}
}
