// Package session owns durable login, one control channel, and inactivity.
package session

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app/ownership"
	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	"github.com/Stasyamba/BombersOpensource/server/internal/identity"
	"github.com/Stasyamba/BombersOpensource/server/internal/identity/nickname"
	domain "github.com/Stasyamba/BombersOpensource/server/internal/profile"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	profilestore "github.com/Stasyamba/BombersOpensource/server/internal/storage/profile"
	sessionstore "github.com/Stasyamba/BombersOpensource/server/internal/storage/session"
)

const (
	TokenBytes        = 32
	InactivityTimeout = 30 * time.Second

	loginOperationPrefix = "session:login:"
	loginHashDomain      = "s01-login/v1\n"
	loginOperationKind   = "profile.create"
	timeoutOperationKind = "session.timeout"
)

var (
	ErrSessionActive    = sessionstore.ErrActive
	ErrConnectionActive = errors.New("session control connection is active")
	ErrExpired          = errors.New("session is expired")
	ErrOldEpoch         = errors.New("session connection epoch is stale")
	ErrNotReady         = errors.New("session admission is not ready")
	ErrInvalidConfig    = errors.New("session manager configuration is invalid")
	ErrInvalidActivity  = errors.New("session activity kind is invalid")
	ErrStopped          = errors.New("session manager is stopped")
	ErrBotAccount       = errors.New("bot profile requires trusted admission")
	ErrExternalAccount  = sessionstore.ErrExternalAccount
)

type Clock interface{ Now() time.Time }
type IDSource interface{ NewID() (string, error) }
type OwnershipSource interface{ Snapshot() ownership.ReadyState }

// ProfileReader is the session-facing typed read boundary. It performs all
// PostgreSQL work and returns only durable profile facts needed for admission.
type ProfileReader interface {
	Read(context.Context, string) (domain.Snapshot, error)
	ResolveNickname(context.Context, string) (profilestore.NicknameResolution, error)
}

// DurableStore is the typed D03 boundary for session rows and first-profile
// creation. Its inputs retain the existing operation key/hash/kind contract.
type DurableStore interface {
	FirstLogin(context.Context, sessionstore.FirstLoginInput) (sessionstore.LoginReceipt, error)
	KnownLogin(context.Context, sessionstore.KnownLoginInput) (operation.EffectReceipt, error)
	ResolveLogin(context.Context, sessionstore.LoginOutcomeKey) error
	Timeout(context.Context, sessionstore.TimeoutInput) (operation.EffectReceipt, error)
}

// Config supplies accepted dependencies. AdmissionReady is an external S10
// result: S01 may reject when false but never changes runtime_control from
// recovering to serving.
type Config struct {
	Durable        DurableStore
	ProfileReader  ProfileReader
	Ownership      OwnershipSource
	AdmissionReady bool
	Clock          Clock
	IDs            IDSource
	Tokens         io.Reader
	Starter        catalog.StarterProfile
}

// Manager has no timer or background goroutine. Callers drive Expire, so Close
// has no asynchronous work to leak or join.
type Manager struct {
	durable       DurableStore
	profileReader ProfileReader
	ownership     OwnershipSource
	ready         bool
	clock         Clock
	ids           IDSource
	tokens        io.Reader
	starter       catalog.StarterProfile

	mu            sync.Mutex
	lifecycleMu   sync.Mutex
	stopped       bool
	byNickname    map[string]string
	byProfile     map[string]string
	sessions      map[string]*sessionState
	byToken       map[[sha256.Size]byte]string
	pendingLogins map[string]loginAttempt // lifecycleMu
	expiryCleanup map[string]string       // profile ID to expired session ID
}

type sessionState struct {
	id          string
	profile     domain.Snapshot
	external    *identity.External
	token       []byte
	tokenHash   [sha256.Size]byte
	nicknameKey string
	deadline    time.Time
	handle      *DeadlineHandle

	nextEpoch       int64
	controllerEpoch int64
	controller      *controllerFence
	pendingExpiry   bool
}

// DeadlineHandle is the immutable, lock-free activity authority bound to one
// session ID. Reconnecting the same profile creates another handle and cannot
// renew a match actor that retained the old one.
type DeadlineHandle struct{ state atomic.Pointer[deadlineState] }

// controllerFence is intentionally lock-free because a match actor reads it
// after a WebSocket reader has enqueued input. Detach and expiry revoke it
// before any later controller may be attached.
type controllerFence struct{ active atomic.Bool }

// AdmissionView is an immutable handle to the lock-free controller fence.
// A match owner can read it after queued transport input without receiving a
// callback or the session manager's mutable state.
type AdmissionView struct{ fence *controllerFence }

func (view AdmissionView) Active() bool {
	return view.fence != nil && view.fence.active.Load()
}

type deadlineState struct {
	deadline time.Time
	version  uint64
	expired  bool
}

func NewDeadlineHandle(deadline time.Time) *DeadlineHandle {
	handle := &DeadlineHandle{}
	handle.state.Store(&deadlineState{deadline: deadline})
	return handle
}

func (handle *DeadlineHandle) Renew(now time.Time) (time.Time, bool) {
	for {
		current := handle.state.Load()
		if current == nil || current.expired || now.After(current.deadline) {
			return time.Time{}, false
		}
		next := &deadlineState{deadline: now.Add(InactivityTimeout), version: current.version + 1}
		if next.deadline.Before(current.deadline) {
			return current.deadline, true
		}
		if handle.state.CompareAndSwap(current, next) {
			return next.deadline, true
		}
	}
}

// ClaimExpired wins the one-way active-to-expired transition only after the
// strict deadline boundary. It returns the original deadline for an exact
// world-time conversion by the actor that owns this handle.
func (handle *DeadlineHandle) ClaimExpired(now time.Time) (time.Time, bool) {
	for {
		current := handle.state.Load()
		if current == nil || current.expired || !now.After(current.deadline) {
			return time.Time{}, false
		}
		next := &deadlineState{deadline: current.deadline, version: current.version + 1, expired: true}
		if handle.state.CompareAndSwap(current, next) {
			return current.deadline, true
		}
	}
}

func (handle *DeadlineHandle) Expired() (time.Time, bool) {
	current := handle.state.Load()
	if current == nil || !current.expired {
		return time.Time{}, false
	}
	return current.deadline, true
}

// revoke invalidates a retained actor handle when a trusted bot session is
// explicitly ended before its inactivity deadline.
func (handle *DeadlineHandle) revoke() {
	for {
		current := handle.state.Load()
		if current == nil || current.expired {
			return
		}
		next := &deadlineState{deadline: current.deadline, version: current.version + 1, expired: true}
		if handle.state.CompareAndSwap(current, next) {
			return
		}
	}
}

func (handle *DeadlineHandle) ActiveDeadline() (time.Time, bool) {
	current := handle.state.Load()
	if current == nil || current.expired {
		return time.Time{}, false
	}
	return current.deadline, true
}

// ActorBinding is captured before a match starts. Its Deadline never follows
// a later session for the same profile.
type ActorBinding struct {
	SessionID string
	ProfileID string
	Deadline  *DeadlineHandle
}

type LoginRequest struct{ Nickname string }

type LoginResult struct {
	Profile   domain.Snapshot
	SessionID string
	Token     []byte
}

// SessionIdentity is the immutable session/profile addressing data required by
// realtime transport admission. It intentionally excludes the mutable profile
// snapshot, which belongs to HTTP/profile rendering rather than a WS attach.
type SessionIdentity struct {
	SessionID             string
	ProfileID             string
	ExternalAuthenticated bool
}

type Connection struct {
	SessionID string
	Epoch     int64
	fence     *controllerFence
}

// Active reports whether this exact transport epoch still owns controller
// input. A zero-value Connection remains useful in older callers and tests.
func (connection Connection) Active() bool {
	return connection.fence == nil || connection.fence.active.Load()
}

// Admission exposes the typed lock-free controller view for a match input.
// Unlike Active it treats a zero-value connection as unadmitted.
func (connection Connection) Admission() AdmissionView {
	return AdmissionView{fence: connection.fence}
}

type ActivityKind uint8

const (
	ApplicationHeartbeat ActivityKind = iota + 1
	AuthenticatedRequest
	TransportPong
)

type Expiration struct {
	SessionID string
	ProfileID string
	Deadline  time.Time
}

func New(config Config) (*Manager, error) {
	if config.Durable == nil || config.ProfileReader == nil ||
		config.Ownership == nil || config.Clock == nil || config.IDs == nil || config.Tokens == nil {
		return nil, ErrInvalidConfig
	}
	return &Manager{
		durable: config.Durable, profileReader: config.ProfileReader,
		ownership: config.Ownership, ready: config.AdmissionReady, clock: config.Clock,
		ids: config.IDs, tokens: config.Tokens, starter: config.Starter, byNickname: make(map[string]string),
		sessions: make(map[string]*sessionState), byProfile: make(map[string]string), byToken: make(map[[sha256.Size]byte]string),
	}, nil
}

// Login normalizes raw input before every admission branch. First login creates
// profile, starter grant, outbox receipt, and session through one D03 effect.
func (m *Manager) Login(ctx context.Context, request LoginRequest) (LoginResult, error) {
	return m.login(ctx, request, false)
}

// LoginBot uses the same durable session path as ordinary login. Only the
// coordinator's validated assignment may call it; no public nickname route
// exposes this method.
func (m *Manager) LoginBot(ctx context.Context, profileID string) (LoginResult, error) {
	profile, err := m.readProfile(ctx, profileID)
	if err != nil {
		return LoginResult{}, err
	}
	if !profile.IsBot {
		return LoginResult{}, ErrBotAccount
	}
	m.mu.Lock()
	if id := m.byNickname[profile.Nickname.Key]; id != "" {
		if state := m.sessions[id]; state != nil {
			expired := m.observeDeadlineLocked(state, m.clock.Now())
			if !expired {
				result := LoginResult{Profile: profile, SessionID: id, Token: append([]byte(nil), state.token...)}
				m.mu.Unlock()
				return result, nil
			}
		}
	}
	m.mu.Unlock()
	result, err := m.login(ctx, LoginRequest{Nickname: profile.Nickname.Display}, true)
	if err != nil {
		return LoginResult{}, err
	}
	if result.Profile.ID != profileID {
		return LoginResult{}, ErrBotAccount
	}
	return result, nil
}

// ProvisionBots creates a fixed, persistent reserve during game bootstrap.
// Repeated startups reuse the same profiles; no match or failed assignment
// creates an account or grants replacement starter resources.
func (m *Manager) ProvisionBots(ctx context.Context, count int) ([]domain.Snapshot, error) {
	if count < 1 || count > 306 {
		return nil, ErrInvalidConfig
	}
	owner := m.ownership.Snapshot()
	if !owner.ValidAt(m.clock.Now()) {
		return nil, ErrNotReady
	}
	slots, ok := m.profileReader.(interface {
		ResolveBotSlot(context.Context, int) (domain.Snapshot, bool, error)
		ClaimLegacyBotSlot(context.Context, string, int) error
	})
	if !ok {
		return nil, ErrInvalidConfig
	}
	profiles := make([]domain.Snapshot, 0, count)
	for n := 1; n <= count; n++ {
		bySlot, found, err := slots.ResolveBotSlot(ctx, n)
		if err != nil {
			return nil, err
		}
		if found {
			profiles = append(profiles, bySlot)
			continue
		}
		allocated := false
		for candidate := 0; candidate < 1000; candidate++ {
			spelling := fmt.Sprintf("Игрок %04d", n)
			if candidate > 0 {
				spelling = fmt.Sprintf("Игрок %04d-%03d", n, candidate)
			}
			name, err := nickname.Normalize(spelling)
			if err != nil {
				return nil, err
			}
			resolved, err := m.profileReader.ResolveNickname(ctx, name.Key)
			if err != nil {
				return nil, err
			}
			if resolved.Found {
				if resolved.Profile.IsBot && resolved.Profile.BotSlot == nil {
					if err := slots.ClaimLegacyBotSlot(ctx, resolved.Profile.ID, n); err != nil {
						return nil, err
					}
					linked, err := m.readProfile(ctx, resolved.Profile.ID)
					if err != nil {
						return nil, err
					}
					profiles = append(profiles, linked)
					allocated = true
					break
				}
				continue
			}
			profileID, err := m.ids.NewID()
			if err != nil {
				return nil, err
			}
			sessionID, err := m.ids.NewID()
			if err != nil {
				return nil, err
			}
			token, err := m.newToken()
			if err != nil {
				return nil, err
			}
			hash := sha256.Sum256([]byte(loginHashDomain + name.Key + "\n" + sessionID))
			receipt, err := m.durable.FirstLogin(ctx, sessionstore.FirstLoginInput{
				OperationKey: loginOperationPrefix + sessionID, RequestHash: hash[:], Kind: loginOperationKind,
				ExpectedGeneration: owner.Generation, ProfileID: profileID, SessionID: sessionID,
				Nickname: name, TokenHash: sha256.Sum256(token), Generation: owner.Generation,
				Starter: m.starter, IsBot: true, BotSlot: n,
			})
			if err != nil {
				return nil, fmt.Errorf("provision bot slot %d: %w", n, err)
			}
			profiles = append(profiles, receipt.Profile)
			allocated = true
			break
		}
		if !allocated {
			return nil, fmt.Errorf("no available nickname for bot slot %d", n)
		}
	}
	return profiles, nil
}

func (m *Manager) login(ctx context.Context, request LoginRequest, bot bool) (LoginResult, error) {
	normalized, err := nickname.Normalize(request.Nickname)
	if err != nil {
		return LoginResult{}, err
	}
	m.lifecycleMu.Lock()
	defer m.lifecycleMu.Unlock()
	if err := ctx.Err(); err != nil {
		return LoginResult{}, err
	}
	m.mu.Lock()
	owner, _, err := m.admissionLocked()
	if err != nil {
		m.mu.Unlock()
		return LoginResult{}, err
	}
	if known := m.sessions[m.byNickname[normalized.Key]]; known != nil {
		m.observeDeadlineLocked(known, m.clock.Now())
		err := ErrSessionActive
		if known.external != nil {
			err = ErrExternalAccount
		} else if known.profile.IsBot && !bot {
			err = ErrBotAccount
		}
		m.mu.Unlock()
		return LoginResult{}, err
	}
	m.mu.Unlock()

	resolved, err := m.profileReader.ResolveNickname(ctx, normalized.Key)
	if err != nil {
		return LoginResult{}, fmt.Errorf("resolve durable login profile: %w", err)
	}
	var material loginMaterial
	if resolved.Found {
		if resolved.ExternalOnly {
			return LoginResult{}, ErrExternalAccount
		}
		if resolved.Profile.IsBot != bot {
			return LoginResult{}, ErrBotAccount
		}
		if resolved.Active {
			return LoginResult{}, ErrSessionActive
		}
		material, err = m.createKnownLogin(ctx, owner, normalized, resolved.Profile, nil)
	} else {
		if bot {
			return LoginResult{}, ErrBotAccount
		}
		material, err = m.createFirstLogin(ctx, owner, normalized, nil)
	}
	if err != nil {
		return LoginResult{}, err
	}
	return m.finishLogin(owner, material)
}

type loginMaterial struct {
	sessionID string
	token     []byte
	profile   domain.Snapshot
	external  *identity.External
	attempt   loginAttempt
}

func (m *Manager) createFirstLogin(ctx context.Context, owner ownership.ReadyState, normalized nickname.Normalized, external *identity.External) (loginMaterial, error) {
	if err := ctx.Err(); err != nil {
		return loginMaterial{}, err
	}
	profileID, err := m.ids.NewID()
	if err != nil {
		return loginMaterial{}, fmt.Errorf("new login profile id: %w", err)
	}
	if external != nil && normalized.Key == "" {
		suffix := sha256.Sum256([]byte(profileID))
		normalized, err = nickname.Normalize("Player-" + hex.EncodeToString(suffix[:8]))
		if err != nil {
			return loginMaterial{}, err
		}
	}
	sessionID, err := m.ids.NewID()
	if err != nil {
		return loginMaterial{}, fmt.Errorf("new login session id: %w", err)
	}
	token, err := m.newToken()
	if err != nil {
		return loginMaterial{}, err
	}
	requestHash := loginRequestHash(normalized, sessionID, profileID, external)
	if err := ctx.Err(); err != nil {
		return loginMaterial{}, err
	}
	if err := m.validateLoginFence(owner); err != nil {
		return loginMaterial{}, err
	}
	input := sessionstore.FirstLoginInput{
		OperationKey: loginOperationPrefix + sessionID, RequestHash: requestHash[:], Kind: loginOperationKind,
		ExpectedGeneration: owner.Generation, ProfileID: profileID, SessionID: sessionID,
		Nickname: normalized, TokenHash: sha256.Sum256(token), Generation: owner.Generation, Starter: m.starter, External: external,
	}
	receipt, err := m.durable.FirstLogin(ctx, input)
	attempt := loginAttempt{
		key: loginOutcomeKey(input.OperationKey, profileID, sessionID), generation: owner.Generation,
		replay: func(ctx context.Context) error {
			_, err := m.durable.FirstLogin(ctx, input)
			return err
		},
	}
	if err := m.confirmLogin(ctx, attempt, err); err != nil {
		return loginMaterial{}, err
	}
	if receipt.Profile.ID == "" {
		readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), loginRecoveryTimeout)
		defer cancel()
		receipt.Profile, err = m.readProfile(readCtx, profileID)
		if err != nil {
			m.deferLogin(attempt)
			return loginMaterial{}, err
		}
	}
	if receipt.Profile.ID != profileID {
		m.deferLogin(attempt)
		return loginMaterial{}, errors.New("session login committed without matching profile snapshot")
	}
	return loginMaterial{sessionID: sessionID, token: token, profile: receipt.Profile, external: external, attempt: attempt}, nil
}

// createKnownLogin uses D03's valid server-only effect: it writes the new
// session without inventing a profile-version or outbox change.
func (m *Manager) createKnownLogin(ctx context.Context, owner ownership.ReadyState, normalized nickname.Normalized, profile domain.Snapshot, external *identity.External) (loginMaterial, error) {
	m.mu.Lock()
	cleaning := m.expiryCleanup[profile.ID] != ""
	m.mu.Unlock()
	if cleaning {
		return loginMaterial{}, ErrSessionActive
	}
	if err := ctx.Err(); err != nil {
		return loginMaterial{}, err
	}
	sessionID, err := m.ids.NewID()
	if err != nil {
		return loginMaterial{}, fmt.Errorf("new resumed login session id: %w", err)
	}
	token, err := m.newToken()
	if err != nil {
		return loginMaterial{}, err
	}
	hash := loginRequestHash(normalized, sessionID, profile.ID, external)
	if err := ctx.Err(); err != nil {
		return loginMaterial{}, err
	}
	if err := m.validateLoginFence(owner); err != nil {
		return loginMaterial{}, err
	}
	input := sessionstore.KnownLoginInput{
		OperationKey: loginOperationPrefix + sessionID, RequestHash: hash[:], Kind: loginOperationKind,
		ExpectedGeneration: owner.Generation, SessionID: sessionID, ProfileID: profile.ID,
		TokenHash: sha256.Sum256(token), Generation: owner.Generation, External: external,
	}
	_, err = m.durable.KnownLogin(ctx, input)
	attempt := loginAttempt{
		key: loginOutcomeKey(input.OperationKey, profile.ID, sessionID), generation: owner.Generation,
		replay: func(ctx context.Context) error {
			_, err := m.durable.KnownLogin(ctx, input)
			return err
		},
	}
	if err := m.confirmLogin(ctx, attempt, err); err != nil {
		return loginMaterial{}, err
	}
	return loginMaterial{sessionID: sessionID, token: token, profile: profile, external: external, attempt: attempt}, nil
}

func (m *Manager) finishLogin(fence ownership.ReadyState, material loginMaterial) (LoginResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	current, now, err := m.admissionLocked()
	if err == nil && (current.InstanceID != fence.InstanceID || current.Generation != fence.Generation) {
		err = ErrNotReady
	}
	if err != nil {
		m.deferLogin(material.attempt)
		return LoginResult{}, err
	}
	return m.rememberLoginLocked(material, now), nil
}

func (m *Manager) validateLoginFence(fence ownership.ReadyState) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	current, _, err := m.admissionLocked()
	if err != nil {
		return err
	}
	if current.InstanceID != fence.InstanceID || current.Generation != fence.Generation {
		return ErrNotReady
	}
	return nil
}

func (m *Manager) readProfile(ctx context.Context, profileID string) (domain.Snapshot, error) {
	profile, err := m.profileReader.Read(ctx, profileID)
	if err != nil {
		return domain.Snapshot{}, fmt.Errorf("read durable profile: %w", err)
	}
	return profile, nil
}

func (m *Manager) rememberLoginLocked(material loginMaterial, now time.Time) LoginResult {
	sessionID, profile := material.sessionID, material.profile
	copyToken := append([]byte(nil), material.token...)
	hash := sha256.Sum256(copyToken)
	deadline := now.Add(InactivityTimeout)
	m.sessions[sessionID] = &sessionState{id: sessionID, profile: profile, external: material.external, token: copyToken, tokenHash: hash, nicknameKey: profile.Nickname.Key, deadline: deadline, handle: NewDeadlineHandle(deadline)}
	m.byNickname[profile.Nickname.Key] = sessionID
	m.byProfile[profile.ID] = sessionID
	m.byToken[hash] = sessionID
	return LoginResult{Profile: profile, SessionID: sessionID, Token: append([]byte(nil), copyToken...)}
}

// Resume reads profile data through the typed durable profile reader.
// The durable read deliberately happens outside Manager.mu: WebSocket activity
// and input admission must not wait for a profile refresh unrelated to combat.
// Both sides of that read validate the current ownership/session fence.
func (m *Manager) Resume(ctx context.Context, token []byte) (LoginResult, error) {
	hash := sha256.Sum256(token)
	m.mu.Lock()
	fence, sessionID, state, err := m.resumeStateLocked(hash)
	profileID := ""
	if state != nil {
		profileID = state.profile.ID
	}
	m.mu.Unlock()
	if err != nil {
		return LoginResult{}, err
	}
	profile, err := m.readProfile(ctx, profileID)
	if err != nil {
		return LoginResult{}, fmt.Errorf("read resumed profile: %w", err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	currentFence, currentID, current, err := m.resumeStateLocked(hash)
	if err != nil {
		return LoginResult{}, err
	}
	if currentFence.InstanceID != fence.InstanceID || currentFence.Generation != fence.Generation {
		return LoginResult{}, ErrNotReady
	}
	if currentID != sessionID || current != state {
		return LoginResult{}, ErrExpired
	}
	m.mergeResumedProfileLocked(current, profile)
	state = current
	return LoginResult{Profile: state.profile, SessionID: state.id, Token: append([]byte(nil), state.token...)}, nil
}

// ResumeActivity authenticates and records an accepted HTTP request before it
// starts the durable profile read. The first locked section is the event's
// admission point: an event at the exact inactivity deadline is accepted and
// cannot be invalidated merely because its following profile read takes time.
//
// The final fence observes the deadline extended below rather than the old
// deadline from request receipt. It prevents a profile read that raced Close,
// ownership/session replacement, or the new activity window from returning an
// obsolete authenticated result.
func (m *Manager) ResumeActivity(ctx context.Context, token []byte) (LoginResult, error) {
	hash := sha256.Sum256(token)
	m.mu.Lock()
	fence, sessionID, state, err := m.resumeStateLocked(hash)
	profileID := ""
	if err == nil {
		deadline, renewed := m.deadlineHandleLocked(state).Renew(m.clock.Now())
		if !renewed {
			err = ErrExpired
		} else {
			state.deadline = deadline
		}
		profileID = state.profile.ID
	}
	m.mu.Unlock()
	if err != nil {
		return LoginResult{}, err
	}
	profile, err := m.readProfile(ctx, profileID)
	if err != nil {
		return LoginResult{}, fmt.Errorf("read active profile: %w", err)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	// This observes the deadline refreshed above, not the deadline that was
	// current when the request was accepted. It therefore still rejects a
	// request whose profile read exceeded its newly granted activity window.
	currentFence, currentID, current, err := m.resumeStateLocked(hash)
	if err != nil {
		return LoginResult{}, err
	}
	if currentFence.InstanceID != fence.InstanceID || currentFence.Generation != fence.Generation {
		return LoginResult{}, ErrNotReady
	}
	if currentID != sessionID || current != state {
		return LoginResult{}, ErrExpired
	}
	m.mergeResumedProfileLocked(state, profile)
	return LoginResult{Profile: state.profile, SessionID: state.id, Token: append([]byte(nil), state.token...)}, nil
}

// ResumeActivityIdentity is the lightweight HTTP admission for operations
// that only need an authenticated profile ID. It renews activity under the
// same deadline/session fence as ResumeActivity without starting a profile
// transaction.
func (m *Manager) ResumeActivityIdentity(_ context.Context, token []byte) (SessionIdentity, error) {
	hash := sha256.Sum256(token)
	m.mu.Lock()
	defer m.mu.Unlock()
	_, _, state, err := m.resumeStateLocked(hash)
	if err != nil {
		return SessionIdentity{}, err
	}
	deadline, renewed := m.deadlineHandleLocked(state).Renew(m.clock.Now())
	if !renewed {
		return SessionIdentity{}, ErrExpired
	}
	state.deadline = deadline
	return SessionIdentity{SessionID: state.id, ProfileID: state.profile.ID, ExternalAuthenticated: state.external != nil}, nil
}

// ResumeIdentity authenticates a token for realtime transport admission
// without reading PostgreSQL or refreshing the inactivity deadline. The same
// stopped, ownership and deadline fence as Resume remains authoritative.
func (m *Manager) ResumeIdentity(_ context.Context, token []byte) (SessionIdentity, error) {
	hash := sha256.Sum256(token)
	m.mu.Lock()
	defer m.mu.Unlock()
	_, _, state, err := m.resumeStateLocked(hash)
	if err != nil {
		return SessionIdentity{}, err
	}
	return SessionIdentity{SessionID: state.id, ProfileID: state.profile.ID, ExternalAuthenticated: state.external != nil}, nil
}

func (m *Manager) resumeStateLocked(hash [sha256.Size]byte) (ownership.ReadyState, string, *sessionState, error) {
	if m.stopped {
		return ownership.ReadyState{}, "", nil, ErrStopped
	}
	fence, _, err := m.admissionLocked()
	if err != nil {
		return ownership.ReadyState{}, "", nil, err
	}
	sessionID, ok := m.byToken[hash]
	if !ok {
		return ownership.ReadyState{}, "", nil, ErrExpired
	}
	state := m.sessions[sessionID]
	if state == nil || m.observeDeadlineLocked(state, m.clock.Now()) {
		return ownership.ReadyState{}, "", nil, ErrExpired
	}
	return fence, sessionID, state, nil
}

func (m *Manager) mergeResumedProfileLocked(state *sessionState, profile domain.Snapshot) {
	// UI acknowledgement is monotonic and deliberately has no economic version.
	if profile.ID == state.profile.ID {
		profile.ShopIntroState = max(profile.ShopIntroState, state.profile.ShopIntroState)
		profile.ShopOfferState = max(profile.ShopOfferState, state.profile.ShopOfferState)
		profile.ShopIntroEligible = profile.ShopIntroEligible || state.profile.ShopIntroEligible
		state.profile.ShopIntroState = profile.ShopIntroState
		state.profile.ShopOfferState = profile.ShopOfferState
		state.profile.ShopIntroEligible = profile.ShopIntroEligible
	}
	if profile.ID == state.profile.ID && state.profile.ControlsIntroAck != nil && profile.ControlsIntroAck == nil {
		profile.ControlsIntroAck = state.profile.ControlsIntroAck
	}
	if profile.ID == state.profile.ID && profile.ControlsIntroAck != nil && state.profile.ControlsIntroAck == nil {
		state.profile.ControlsIntroAck = profile.ControlsIntroAck
	}
	if profile.ID != state.profile.ID || profile.Version < state.profile.Version {
		return
	}
	state.profile = profile
}

func (m *Manager) Attach(_ context.Context, sessionID string) (Connection, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopped {
		return Connection{}, ErrStopped
	}
	state := m.sessions[sessionID]
	if state == nil || m.observeDeadlineLocked(state, m.clock.Now()) {
		return Connection{}, ErrExpired
	}
	if state.controllerEpoch != 0 {
		return Connection{}, ErrConnectionActive
	}
	state.nextEpoch++
	state.controllerEpoch = state.nextEpoch
	state.controller = &controllerFence{}
	state.controller.active.Store(true)
	return Connection{SessionID: sessionID, Epoch: state.controllerEpoch, fence: state.controller}, nil
}

// ControllerEpoch is server-only lineage for HTTP-driven participation release.
func (m *Manager) ControllerEpoch(sessionID string) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if state := m.sessions[sessionID]; state != nil {
		return state.controllerEpoch
	}
	return 0
}

func (m *Manager) Detach(_ context.Context, connection Connection) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopped {
		return ErrStopped
	}
	state := m.sessions[connection.SessionID]
	if state == nil || m.observeDeadlineLocked(state, m.clock.Now()) {
		return ErrExpired
	}
	if connection.Epoch != state.controllerEpoch {
		return ErrOldEpoch
	}
	if state.controller != nil {
		state.controller.active.Store(false)
		state.controller = nil
	}
	state.controllerEpoch = 0
	return nil
}

func (m *Manager) Activity(_ context.Context, connection Connection, kind ActivityKind) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopped {
		return ErrStopped
	}
	state := m.sessions[connection.SessionID]
	if state == nil || m.observeDeadlineLocked(state, m.clock.Now()) {
		return ErrExpired
	}
	if connection.Epoch != state.controllerEpoch {
		return ErrOldEpoch
	}
	switch kind {
	case ApplicationHeartbeat, AuthenticatedRequest:
		deadline, renewed := m.deadlineHandleLocked(state).Renew(m.clock.Now())
		if !renewed {
			return ErrExpired
		}
		state.deadline = deadline
		return nil
	case TransportPong:
		return nil
	default:
		return ErrInvalidActivity
	}
}

// AuthenticatedActivity refreshes an already authenticated HTTP session without
// becoming its WebSocket controller. The caller has just validated the token
// through Resume; preserving controllerEpoch prevents an HTTP state poll from
// racing a first WebSocket Attach.
func (m *Manager) AuthenticatedActivity(_ context.Context, sessionID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopped {
		return ErrStopped
	}
	state := m.sessions[sessionID]
	if state == nil || m.observeDeadlineLocked(state, m.clock.Now()) {
		return ErrExpired
	}
	deadline, renewed := m.deadlineHandleLocked(state).Renew(m.clock.Now())
	if !renewed {
		return ErrExpired
	}
	state.deadline = deadline
	return nil
}

// ActiveProfile is the narrow admission check for server-side lifecycle work
// that has a profile ID but deliberately never retains a session token.
func (m *Manager) ActiveProfile(profileID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopped {
		return false
	}
	state := m.sessions[m.byProfile[profileID]]
	return state != nil && !m.observeDeadlineLocked(state, m.clock.Now())
}

// EndBot closes one exact trusted bot session after an assignment is revoked.
// A later assignment receives a different cookie, so a delayed old Leave
// cannot remove its new room membership.
func (m *Manager) EndBot(ctx context.Context, profileID, sessionID string) error {
	m.lifecycleMu.Lock()
	defer m.lifecycleMu.Unlock()
	m.mu.Lock()
	state := m.sessions[sessionID]
	if state == nil {
		// Expire or an earlier EndBot may have closed this exact session.
		m.mu.Unlock()
		return nil
	}
	if state.profile.ID != profileID || !state.profile.IsBot {
		m.mu.Unlock()
		return ErrBotAccount
	}
	owner, _, err := m.admissionLocked()
	m.mu.Unlock()
	if err != nil {
		return err
	}
	hash := sha256.Sum256([]byte("s01-timeout/v1\n" + sessionID))
	_, err = m.durable.Timeout(ctx, sessionstore.TimeoutInput{OperationKey: "session:timeout:" + sessionID, RequestHash: hash[:], Kind: timeoutOperationKind, ExpectedGeneration: owner.Generation, SessionID: sessionID, ProfileID: profileID})
	if err != nil {
		return admissionError(err)
	}
	m.mu.Lock()
	m.removeSessionLocked(state)
	m.mu.Unlock()
	return nil
}

// BindActor returns the active session's immutable timeout authority while the
// match is being admitted. The actor uses only this handle after start.
func (m *Manager) BindActor(profileID string) (ActorBinding, error) {
	bindings, _, err := m.BindMatch([]string{profileID})
	if err != nil {
		return ActorBinding{}, err
	}
	return bindings[0], nil
}

// BindMatch snapshots the exact sessions that may enter one match. It uses one
// manager-lock epoch after all caller profile reads, so no SQL lies between the
// activity/deadline decision and durable match admission.
func (m *Manager) BindMatch(profileIDs []string) ([]ActorBinding, time.Time, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopped {
		return nil, time.Time{}, ErrStopped
	}
	if _, epoch, err := m.admissionLocked(); err != nil {
		return nil, time.Time{}, err
	} else {
		bindings := make([]ActorBinding, 0, len(profileIDs))
		for _, profileID := range profileIDs {
			bound := m.sessions[m.byProfile[profileID]]
			if bound == nil || m.observeDeadlineLocked(bound, epoch) {
				return nil, time.Time{}, ErrExpired
			}
			handle := m.deadlineHandleLocked(bound)
			deadline, active := handle.ActiveDeadline()
			if !active || deadline.Before(epoch) {
				return nil, time.Time{}, ErrExpired
			}
			bindings = append(bindings, ActorBinding{SessionID: bound.id, ProfileID: profileID, Deadline: handle})
		}
		return bindings, epoch, nil
	}
}

// Expire persists an already-claimed timeout through D03. The actor applies
// technical death from its lock-free deadline handle; returned events only
// drive idempotent room and lobby cleanup.
func (m *Manager) Expire(ctx context.Context) ([]Expiration, error) {
	return m.expire(ctx, false)
}

// ExpireForLobby defers readmission of expired profiles until the lobby has
// applied each returned event. A delayed cleanup cannot remove a new session's
// room membership, and no session or token is retained for cleanup.
func (m *Manager) ExpireForLobby(ctx context.Context) ([]Expiration, error) {
	return m.expire(ctx, true)
}

func (m *Manager) AcknowledgeLobbyExpiry(event Expiration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.expiryCleanup[event.ProfileID] == event.SessionID {
		delete(m.expiryCleanup, event.ProfileID)
	}
}

func (m *Manager) expire(ctx context.Context, waitForLobby bool) ([]Expiration, error) {
	m.lifecycleMu.Lock()
	defer m.lifecycleMu.Unlock()
	candidates, fence, err := m.expiryCandidates()
	if err != nil {
		return nil, err
	}
	var expired []Expiration
	var expiryErr error
	for _, event := range candidates {
		if err := ctx.Err(); err != nil {
			return expired, errors.Join(expiryErr, err)
		}
		hash := sha256.Sum256([]byte("s01-timeout/v1\n" + event.SessionID))
		_, err := m.durable.Timeout(ctx, sessionstore.TimeoutInput{
			OperationKey: "session:timeout:" + event.SessionID, RequestHash: hash[:], Kind: timeoutOperationKind,
			ExpectedGeneration: fence.Generation, SessionID: event.SessionID, ProfileID: event.ProfileID,
		})
		if err != nil {
			expiryErr = errors.Join(expiryErr, admissionError(err))
			continue
		}
		if err := m.commitExpiry(event, fence, waitForLobby); err != nil {
			return expired, errors.Join(expiryErr, err)
		}
		expired = append(expired, event)
	}
	return expired, errors.Join(expiryErr, m.reconcileLogins(ctx))
}

func (m *Manager) expiryCandidates() ([]Expiration, ownership.ReadyState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopped {
		return nil, ownership.ReadyState{}, ErrStopped
	}
	now := m.clock.Now()
	var expired []Expiration
	for _, state := range m.sessions {
		if m.observeDeadlineLocked(state, now) {
			expired = append(expired, Expiration{SessionID: state.id, ProfileID: state.profile.ID, Deadline: state.deadline})
		}
	}
	if len(expired) == 0 {
		return nil, ownership.ReadyState{}, nil
	}
	fence, _, err := m.admissionLocked()
	return expired, fence, err
}

func (m *Manager) commitExpiry(event Expiration, fence ownership.ReadyState, waitForLobby bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	current, _, err := m.admissionLocked()
	if err != nil {
		return err
	}
	if current.InstanceID != fence.InstanceID || current.Generation != fence.Generation {
		return ErrNotReady
	}
	m.removeSessionLocked(m.sessions[event.SessionID])
	if waitForLobby {
		if m.expiryCleanup == nil {
			m.expiryCleanup = make(map[string]string)
		}
		m.expiryCleanup[event.ProfileID] = event.SessionID
	}
	return nil
}

func (m *Manager) removeSessionLocked(state *sessionState) {
	if state.controller != nil {
		state.controller.active.Store(false)
	}
	m.deadlineHandleLocked(state).revoke()
	delete(m.sessions, state.id)
	delete(m.byToken, state.tokenHash)
	delete(m.byNickname, state.nicknameKey)
	delete(m.byProfile, state.profile.ID)
}

func (m *Manager) Close(_ context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stopped = true
	for _, state := range m.sessions {
		if state.controller != nil {
			state.controller.active.Store(false)
			state.controller = nil
		}
	}
	return nil
}

func (m *Manager) admissionLocked() (ownership.ReadyState, time.Time, error) {
	now := m.clock.Now()
	if m.stopped {
		return ownership.ReadyState{}, now, ErrStopped
	}
	if !m.ready {
		return ownership.ReadyState{}, now, ErrNotReady
	}
	state := m.ownership.Snapshot()
	if state.Generation < 1 || !state.ValidAt(now) {
		return ownership.ReadyState{}, now, ErrNotReady
	}
	return state, now, nil
}

func (m *Manager) newToken() ([]byte, error) {
	token := make([]byte, TokenBytes)
	if _, err := io.ReadFull(m.tokens, token); err != nil {
		return nil, err
	}
	return token, nil
}

func (m *Manager) observeDeadlineLocked(state *sessionState, now time.Time) bool {
	handle := m.deadlineHandleLocked(state)
	if deadline, claimed := handle.ClaimExpired(now); claimed {
		state.deadline, state.pendingExpiry = deadline, true
	}
	if deadline, expired := handle.Expired(); expired {
		state.deadline, state.pendingExpiry = deadline, true
	}
	return state.pendingExpiry
}

func (m *Manager) deadlineHandleLocked(state *sessionState) *DeadlineHandle {
	if state.handle == nil {
		state.handle = NewDeadlineHandle(state.deadline)
	}
	return state.handle
}

func admissionError(err error) error {
	if errors.Is(err, operation.ErrStaleGeneration) {
		return ErrNotReady
	}
	return err
}
