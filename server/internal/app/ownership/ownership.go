// Package ownership defines the application-owner boundary.
package ownership

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	storageowner "github.com/Stasyamba/BombersOpensource/server/internal/storage/ownership"
)

const (
	AdvisoryLockKey = storageowner.AdvisoryLockKey
	ProbeInterval   = time.Second
	ProbeTimeout    = time.Second
	MaximumProofAge = 5 * time.Second
)

var (
	ErrNotOwner      = storageowner.ErrNotOwner
	ErrLost          = errors.New("ownership: generation is irreversibly lost")
	ErrStopped       = errors.New("ownership: manager is stopped")
	ErrInvalidConfig = errors.New("ownership: invalid configuration")
)

// Config identifies one process attempting to own the application. InstanceID
// is a UUID encoded as text because it is persisted in runtime_control.
type Config struct {
	InstanceID string
}

// ReadyState is a value-only snapshot for server managers. Reading it must not
// perform I/O or wait for a probe, a channel, or a lock. Its fields intentionally
// contain no mutable reference data.
type ReadyState struct {
	InstanceID string
	Generation int64
	LastProof  time.Time
	Ready      bool
	Lost       bool
}

// ValidAt decides whether a scheduler may advance a world at its already-known
// time. The proof remains valid at exactly MaximumProofAge and becomes invalid
// strictly after that boundary. A lost generation is never valid again.
func (s ReadyState) ValidAt(at time.Time) bool {
	return s.Ready && !s.Lost && !s.LastProof.IsZero() && !at.After(s.LastProof.Add(MaximumProofAge))
}

// ReadOnlyView is the non-blocking atomic ownership view consumed by match
// owners. It carries no callback into a coordinator or transport.
type ReadOnlyView struct {
	manager *Manager
	static  *ReadyState
}

func (m *Manager) ReadOnlyView() ReadOnlyView  { return ReadOnlyView{manager: m} }
func StaticView(state ReadyState) ReadOnlyView { return ReadOnlyView{static: &state} }
func (view ReadOnlyView) Snapshot() ReadyState {
	if view.manager != nil {
		return view.manager.Snapshot()
	}
	if view.static != nil {
		return *view.static
	}
	return ReadyState{}
}

type managerHooks struct {
	afterProbeProcessed func(context.Context, ReadyState, error) error
	afterMonitorExit    func(context.Context) error
}

// Manager owns one dedicated D02 ownership connection when acquired. The
// ordinary D02 process pool remains independent from that connection.
type Manager struct {
	leases *storageowner.Store
	config Config
	clock  testClock
	probe  testProbe

	observer monitorTestObserver
	hooks    managerHooks

	state atomic.Value // ReadyState; Snapshot only loads this whole value.

	mu          sync.Mutex
	lease       *storageowner.Lease
	acquired    bool
	stopped     bool
	stop        context.CancelFunc
	monitorDone chan struct{}
}

// New constructs an application manager over its explicit durable lease store.
func New(leases *storageowner.Store, config Config) (*Manager, error) {
	return newManager(leases, config, realClock{}, nil, nil, managerHooks{})
}

func newManager(leases *storageowner.Store, config Config, clock testClock, probe testProbe, observer monitorTestObserver, hooks managerHooks) (*Manager, error) {
	if leases == nil || !validUUID(config.InstanceID) || clock == nil {
		return nil, ErrInvalidConfig
	}
	m := &Manager{leases: leases, config: config, clock: clock, probe: probe, observer: observer, hooks: hooks}
	m.state.Store(ReadyState{})
	return m, nil
}

// Acquire takes the session advisory lock, advances runtime_control generation
// under its transaction fence, and starts external ownership monitoring.
func (m *Manager) Acquire(ctx context.Context) (ReadyState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.stopped {
		return m.Snapshot(), ErrStopped
	}
	if m.acquired {
		state := m.Snapshot()
		if state.Lost {
			return state, ErrLost
		}
		return state, nil
	}

	lease, generation, err := m.leases.Acquire(ctx, m.config.InstanceID)
	if err != nil {
		if errors.Is(err, storageowner.ErrNotOwner) {
			return ReadyState{}, ErrNotOwner
		}
		return ReadyState{}, err
	}

	m.lease = lease
	m.probe = m.probeOrLease(lease)
	m.acquired = true
	monitorCtx, cancel := context.WithCancel(context.Background())
	m.stop = cancel
	m.monitorDone = make(chan struct{})
	state := ReadyState{InstanceID: m.config.InstanceID, Generation: generation, LastProof: m.clock.Now(), Ready: true}
	m.state.Store(state)
	go m.monitor(monitorCtx)
	return state, nil
}

// Snapshot returns the current immutable value state without external work.
func (m *Manager) Snapshot() ReadyState {
	return m.state.Load().(ReadyState)
}

// Stop stops monitoring and releases the dedicated owner connection. It waits
// for the monitor's final synchronous notification before closing the session.
func (m *Manager) Stop(ctx context.Context) error {
	m.mu.Lock()
	if !m.stopped {
		m.stopped = true
		state := m.Snapshot()
		state.Ready = false
		m.state.Store(state)
		if m.stop != nil {
			m.stop()
		}
	}
	_, done, lease := m.stop, m.monitorDone, m.lease
	m.mu.Unlock()

	if done != nil {
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if lease != nil {
		if err := m.closeLease(ctx); err != nil && !m.Snapshot().Lost {
			return fmt.Errorf("close dedicated owner connection: %w", err)
		}
	}
	if m.Snapshot().Lost {
		return ErrLost
	}
	return nil
}

func (m *Manager) monitor(ctx context.Context) {
	defer close(m.monitorDone)
	defer func() {
		if m.observer != nil {
			m.observer.BeforeMonitorExit()
		}
		if m.hooks.afterMonitorExit != nil {
			_ = m.hooks.afterMonitorExit(context.Background())
		}
		if m.observer != nil {
			m.observer.MonitorExited()
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return
		case <-m.clock.After(ProbeInterval):
		}

		probeCtx, cancel := context.WithTimeout(ctx, ProbeTimeout)
		err := m.probe.Probe(probeCtx, ProbeTimeout)
		deadlineErr := probeCtx.Err()
		cancel()
		if ctx.Err() != nil {
			return
		}
		if err == nil && deadlineErr != nil {
			err = deadlineErr
		}
		if m.processProbe(err) {
			return
		}
	}
}

// processProbe returns true after terminally losing the generation.
func (m *Manager) processProbe(probeErr error) bool {
	current := m.Snapshot()
	now := m.clock.Now()
	next := current
	if probeErr != nil || now.After(current.LastProof.Add(MaximumProofAge)) {
		next.Ready = false
		next.Lost = true
	} else {
		next.LastProof = now
		next.Ready = true
		next.Lost = false
	}
	m.publish(next)
	if m.observer != nil {
		m.observer.ProbeProcessed(next, probeErr)
	}
	if m.hooks.afterProbeProcessed != nil {
		_ = m.hooks.afterProbeProcessed(context.Background(), next, probeErr)
	}
	if next.Lost {
		// A probe loss ends the generation, so retain neither the advisory lock
		// nor a live owner session while the process unwinds its worlds.
		_ = m.closeLease(context.Background())
	}
	return next.Lost
}

func (m *Manager) publish(state ReadyState) {
	if m.observer != nil {
		m.observer.BeforePublish(state)
	}
	m.mu.Lock()
	stopped := m.stopped
	if !stopped {
		m.state.Store(state)
	}
	m.mu.Unlock()
	if m.observer != nil {
		m.observer.AfterPublish(state)
	}
}

func (m *Manager) probeOrLease(lease *storageowner.Lease) testProbe {
	if m.probe != nil {
		return m.probe
	}
	return lease
}

func (m *Manager) closeLease(ctx context.Context) error {
	if m.lease == nil {
		return nil
	}
	return m.lease.Close(ctx)
}

type realClock struct{}

func (realClock) Now() time.Time                             { return time.Now().UTC() }
func (realClock) After(delay time.Duration) <-chan time.Time { return time.After(delay) }

// testClock and testProbe are package-private test boundaries. They never
// cross into a world owner or production manager API; S09-C uses them only to
// drive the same ownership monitor deterministically in unit tests.
type testClock interface {
	Now() time.Time
	After(time.Duration) <-chan time.Time
}

type testProbe interface {
	Probe(context.Context, time.Duration) error
}

// monitorTestObserver is package-private test plumbing and cannot cross into a
// game. BeforePublish and AfterPublish run synchronously in the monitor and
// bracket the exact ReadyState publication point. If publication synchronization
// could exclude Snapshot, it is acquired before BeforePublish and released only
// after AfterPublish returns. BeforeMonitorExit and MonitorExited likewise run in
// the monitor; MonitorExited is its final synchronous action before the goroutine
// returns. These ordering rules let tests hold the boundaries without adding a
// production callback or wait to Snapshot.
type monitorTestObserver interface {
	BeforePublish(ReadyState)
	AfterPublish(ReadyState)
	ProbeProcessed(ReadyState, error)
	BeforeMonitorExit()
	MonitorExited()
}

func newForTest(config Config, clock testClock, probe testProbe, observer monitorTestObserver) (*Manager, error) {
	if !validUUID(config.InstanceID) || clock == nil || probe == nil {
		return nil, ErrInvalidConfig
	}
	m := &Manager{config: config, clock: clock, probe: probe, observer: observer, acquired: true, monitorDone: make(chan struct{})}
	m.state.Store(ReadyState{InstanceID: config.InstanceID, Generation: 1, LastProof: clock.Now(), Ready: true})
	monitorCtx, cancel := context.WithCancel(context.Background())
	m.stop = cancel
	go m.monitor(monitorCtx)
	return m, nil
}

func validUUID(text string) bool {
	if len(text) != 36 {
		return false
	}
	for index, char := range text {
		if index == 8 || index == 13 || index == 18 || index == 23 {
			if char != '-' {
				return false
			}
			continue
		}
		if (char < '0' || char > '9') && (char < 'a' || char > 'f') && (char < 'A' || char > 'F') {
			return false
		}
	}
	return true
}
