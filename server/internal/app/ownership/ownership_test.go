package ownership

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"go.uber.org/goleak"
)

func TestOwnershipFixturePinsD27Durations(t *testing.T) {
	raw := loadFixture(t)
	if stringValue(t, raw, "format") != "s09-owner-fencing-v1" || stringValue(t, raw, "temporary_database_prefix") != "bombers_s09_" || intValue(t, raw, "advisory_lock_key") != AdvisoryLockKey || intValue(t, raw, "first_generation") != 1 || intValue(t, raw, "existing_generation") != 7 || stringValue(t, raw, "initial_runtime_state") != "recovering" {
		t.Fatal("unexpected S09 fixture")
	}
	if duration(t, stringValue(t, raw, "probe_interval")) != ProbeInterval || duration(t, stringValue(t, raw, "probe_timeout")) != ProbeTimeout || duration(t, stringValue(t, raw, "maximum_proof_age")) != MaximumProofAge {
		t.Fatal("fixture does not pin D-27 1/1/5 values")
	}
}

func TestReadyState_K03SchedulerFreshnessIsPureAndExact(t *testing.T) {
	proof := time.Date(2026, time.September, 11, 12, 0, 0, 0, time.UTC)
	state := ReadyState{InstanceID: "00000000-0000-0000-0000-000000000001", Generation: 7, LastProof: proof, Ready: true}
	if !state.ValidAt(proof.Add(MaximumProofAge)) || state.ValidAt(proof.Add(MaximumProofAge+time.Microsecond)) || (ReadyState{Ready: true, Lost: true, LastProof: proof}).ValidAt(proof) {
		t.Fatal("caller-time scheduler boundary is not exact and terminal")
	}
	if state != (ReadyState{InstanceID: "00000000-0000-0000-0000-000000000001", Generation: 7, LastProof: proof, Ready: true}) {
		t.Fatal("value-only scheduler check mutated its input")
	}
}

func TestManager_K03PublishesTimelyProofsThenLateSuccessStopsSameGeneration(t *testing.T) {
	clock := newManualClock(time.Date(2026, time.September, 11, 12, 0, 0, 0, time.UTC))
	probe, observer := newControlledProbe(), newUnitObserver()
	m := newUnitManager(t, clock, probe, observer)
	cleanupUnitManager(t, m, probe, observer)
	initial := m.Snapshot()
	assertReady(t, initial, initial.InstanceID, initial.Generation, initial.LastProof)

	refreshed := runGatedSuccess(t, m, clock, probe, observer, initial)
	if !refreshed.ValidAt(refreshed.LastProof.Add(MaximumProofAge)) || refreshed.ValidAt(refreshed.LastProof.Add(MaximumProofAge+time.Microsecond)) {
		t.Fatal("timely refresh did not provide exact caller-time freshness")
	}
	second := runPlainSuccess(t, m, clock, probe, observer)
	if !second.LastProof.After(refreshed.LastProof) || !second.Ready || second.Lost || clock.scheduledCount() != 3 {
		t.Fatalf("second timely proof did not refresh and schedule exact cadence: %+v timers=%d", second, clock.scheduledCount())
	}

	clock.Advance(MaximumProofAge + time.Microsecond)
	_ = probe.waitCall(t)
	staleAt := second.LastProof.Add(MaximumProofAge + time.Microsecond)
	if m.Snapshot().ValidAt(staleAt) {
		t.Fatal("scheduler advanced after an expired proof on the same manager")
	}
	probe.releaseResult(nil)
	probe.waitReturn(t)
	processed := observer.waitProcessed(t)
	if processed.err != nil || processed.state.Ready || !processed.state.Lost {
		t.Fatalf("late success did not become terminal loss: %+v", processed)
	}
	observer.waitExited(t)
	timers := clock.scheduledCount()
	clock.Advance(ProbeInterval)
	if clock.scheduledCount() != timers || probe.callCount() != 3 {
		t.Fatalf("lost monitor resumed after exit: timers=%d/%d calls=%d", clock.scheduledCount(), timers, probe.callCount())
	}
	if state := m.Snapshot(); state.Ready || !state.Lost || state.ValidAt(staleAt) {
		t.Fatalf("old generation revived after late success: %+v", state)
	}
}

func TestManager_K03HeldProbeExpiresAtActualOneSecondDeadline(t *testing.T) {
	clock := newManualClock(time.Date(2026, time.September, 11, 12, 0, 0, 0, time.UTC))
	probe, observer := newControlledProbe(), newUnitObserver()
	m := newUnitManager(t, clock, probe, observer)
	cleanupUnitManager(t, m, probe, observer)
	clock.waitTimer(t, ProbeInterval)
	clock.Advance(ProbeInterval)
	call := probe.waitCall(t)
	if call.timeout != ProbeTimeout || time.Until(call.deadline) <= 0 || time.Until(call.deadline) > ProbeTimeout {
		t.Fatalf("probe has wrong actual deadline: %+v", call)
	}
	if returned := probe.waitReturn(t); !errors.Is(returned.err, context.DeadlineExceeded) {
		t.Fatalf("held probe=%v, want deadline exceeded", returned.err)
	}
	if processed := observer.waitProcessed(t); !errors.Is(processed.err, context.DeadlineExceeded) || processed.state.Ready || !processed.state.Lost {
		t.Fatalf("timeout did not terminally revoke readiness: %+v", processed)
	}
	observer.waitExited(t)
}

func TestManager_K03StopJoinsMonitorBeforeReturning(t *testing.T) {
	clock := newManualClock(time.Date(2026, time.September, 11, 12, 0, 0, 0, time.UTC))
	probe, observer := newControlledProbe(), newUnitObserver()
	m := newUnitManager(t, clock, probe, observer)
	cleanupUnitManager(t, m, probe, observer)
	clock.waitTimer(t, ProbeInterval)
	clock.Advance(ProbeInterval)
	_ = probe.waitCall(t)
	observer.armExit()
	observer.armMonitorExited()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	stopped := make(chan error, 1)
	go func() { stopped <- m.Stop(ctx) }()
	if returned := probe.waitReturn(t); !errors.Is(returned.err, context.Canceled) {
		t.Fatalf("blocked probe after Stop=%v", returned.err)
	}
	observer.waitBeforeExit(t)
	assertStopPending(t, stopped)
	observer.releaseExit()
	observer.waitExited(t)
	assertStopPending(t, stopped)
	observer.releaseMonitorExited()
	if err := waitStop(t, stopped); err != nil && !errors.Is(err, ErrLost) {
		t.Fatalf("Stop after joined exit=%v", err)
	}
	goleak.VerifyNone(t)
}

func TestManager_K03HealthyStopRetiresGenerationAndRejectsReuse(t *testing.T) {
	clock := newManualClock(time.Date(2026, time.September, 11, 12, 0, 0, 0, time.UTC))
	probe, observer := newControlledProbe(), newUnitObserver()
	m := newUnitManager(t, clock, probe, observer)
	cleanupUnitManager(t, m, probe, observer)
	before := m.Snapshot()
	assertReady(t, before, before.InstanceID, before.Generation, before.LastProof)
	clock.waitTimer(t, ProbeInterval)

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if err := m.Stop(ctx); err != nil && !errors.Is(err, ErrLost) {
		t.Fatalf("healthy Stop=%v", err)
	}
	observer.waitExited(t)
	freshAt := before.LastProof.Add(time.Microsecond)
	if stopped := m.Snapshot(); stopped.Ready || stopped.ValidAt(freshAt) {
		t.Errorf("healthy Stop left retired generation valid: before=%+v stopped=%+v", before, stopped)
	}

	_ = m.Stop(ctx)
	if repeated := m.Snapshot(); repeated.Ready || repeated.ValidAt(freshAt) {
		t.Errorf("repeated Stop revived retired generation: %+v", repeated)
	}
	reused, err := m.Acquire(ctx)
	if err == nil || reused.Ready || reused.ValidAt(freshAt) {
		t.Errorf("retired Manager reuse state=%+v error=%v, want non-ready error", reused, err)
	}
	if current := m.Snapshot(); current.Ready || current.ValidAt(freshAt) {
		t.Errorf("retired Manager published ownership after reuse: %+v", current)
	}
	goleak.VerifyNone(t)
}

func runGatedSuccess(t *testing.T, m *Manager, clock *manualClock, probe *controlledProbe, observer *unitObserver, before ReadyState) ReadyState {
	t.Helper()
	clock.waitTimer(t, ProbeInterval)
	clock.Advance(ProbeInterval)
	_ = probe.waitCall(t)
	observer.armPublish()
	probe.releaseResult(nil)
	probe.waitReturn(t)
	published := observer.waitBeforePublish(t)
	wantProof := clock.Now()
	assertReady(t, published, before.InstanceID, before.Generation, wantProof)
	clockGate := clock.armNow()
	defer clock.releaseNow(clockGate)
	consumer := startConsumer(m, before, published)
	t.Cleanup(consumer.abort)
	if got := consumer.waitFirstWithoutClock(t, clockGate); got != before {
		clock.releaseNow(clockGate)
		t.Fatalf("Snapshot tore before publication: got=%+v want=%+v", got, before)
	}
	clock.releaseNow(clockGate)
	consumer.startOverlap(t)
	observer.releasePublish()
	if after := observer.waitAfterPublish(t); after != published {
		t.Fatalf("published hook=%+v, want %+v", after, published)
	}
	if result := consumer.wait(t); result.torn {
		t.Fatalf("concurrent Snapshot consumer observed torn state %+v", result.state)
	} else if !result.sawPublished {
		t.Fatalf("consumer active across publication did not observe complete state %+v after %d reads", published, result.reads)
	}
	observer.releaseAfterPublish()
	if processed := observer.waitProcessed(t); processed.err != nil || processed.state != published {
		t.Fatalf("timely publication was not processed atomically: %+v want=%+v", processed, published)
	}
	clock.waitTimer(t, ProbeInterval)
	return published
}

func runPlainSuccess(t *testing.T, m *Manager, clock *manualClock, probe *controlledProbe, observer *unitObserver) ReadyState {
	t.Helper()
	clock.Advance(ProbeInterval)
	_ = probe.waitCall(t)
	probe.releaseResult(nil)
	probe.waitReturn(t)
	processed := observer.waitProcessed(t)
	if processed.err != nil || !processed.state.Ready || processed.state.Lost || m.Snapshot() != processed.state {
		t.Fatalf("second timely publication=%+v", processed)
	}
	clock.waitTimer(t, ProbeInterval)
	return processed.state
}

func assertReady(t *testing.T, state ReadyState, instance string, generation int64, proof time.Time) {
	t.Helper()
	if state.InstanceID != instance || state.Generation != generation || !state.LastProof.Equal(proof) || !state.Ready || state.Lost {
		t.Fatalf("not one coherent ready snapshot: %+v", state)
	}
}

func newUnitManager(t *testing.T, clock *manualClock, probe *controlledProbe, observer *unitObserver) *Manager {
	t.Helper()
	m, err := newForTest(Config{InstanceID: "00000000-0000-0000-0000-000000000001"}, clock, probe, observer)
	if err != nil {
		t.Fatalf("construct controlled owner monitor: %v", err)
	}
	return m
}

func cleanupUnitManager(t *testing.T, m *Manager, probe *controlledProbe, observer *unitObserver) {
	t.Helper()
	t.Cleanup(func() {
		observer.releasePublish()
		observer.releaseAfterPublish()
		observer.releaseExit()
		observer.releaseMonitorExited()
		if m != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if err := m.Stop(ctx); err != nil && !errors.Is(err, ErrLost) {
				t.Errorf("stop manager: %v", err)
			}
		}
		probe.releaseIfHeld(context.Canceled)
		observer.waitExited(t)
		goleak.VerifyNone(t)
	})
}

func loadFixture(t *testing.T) map[string]json.RawMessage {
	t.Helper()
	_, src, _, _ := runtime.Caller(0)
	data, err := os.ReadFile(filepath.Clean(filepath.Join(filepath.Dir(src), "../../../../tests/fixtures/S09/owner-fencing-contract.json")))
	if err != nil {
		t.Fatal(err)
	}
	result := map[string]json.RawMessage{}
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	return result
}
func stringValue(t *testing.T, raw map[string]json.RawMessage, key string) string {
	t.Helper()
	var result string
	if err := json.Unmarshal(raw[key], &result); err != nil {
		t.Fatalf("%s: %v", key, err)
	}
	return result
}
func intValue(t *testing.T, raw map[string]json.RawMessage, key string) int64 {
	t.Helper()
	var result int64
	if err := json.Unmarshal(raw[key], &result); err != nil {
		t.Fatalf("%s: %v", key, err)
	}
	return result
}
func duration(t *testing.T, text string) time.Duration {
	t.Helper()
	result, err := time.ParseDuration(text)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

type manualClock struct {
	mu        sync.Mutex
	now       time.Time
	timers    []manualTimer
	scheduled chan time.Duration
	total     int
	nowGate   *manualClockGate
}
type manualTimer struct {
	at time.Time
	ch chan time.Time
}
type manualClockGate struct {
	entered     chan struct{}
	release     chan struct{}
	enteredOnce sync.Once
	releaseOnce sync.Once
}

func newManualClock(now time.Time) *manualClock {
	return &manualClock{now: now, scheduled: make(chan time.Duration, 16)}
}
func (c *manualClock) Now() time.Time {
	c.mu.Lock()
	now, gate := c.now, c.nowGate
	c.mu.Unlock()
	if gate != nil {
		gate.enteredOnce.Do(func() { close(gate.entered) })
		<-gate.release
	}
	return now
}
func (c *manualClock) armNow() *manualClockGate {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.nowGate != nil {
		panic("manual clock Now gate already armed")
	}
	gate := &manualClockGate{entered: make(chan struct{}), release: make(chan struct{})}
	c.nowGate = gate
	return gate
}
func (c *manualClock) releaseNow(gate *manualClockGate) {
	c.mu.Lock()
	if c.nowGate == gate {
		c.nowGate = nil
	}
	c.mu.Unlock()
	gate.releaseOnce.Do(func() { close(gate.release) })
}
func (c *manualClock) After(delay time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := make(chan time.Time, 1)
	c.timers = append(c.timers, manualTimer{at: c.now.Add(delay), ch: ch})
	c.total++
	c.scheduled <- delay
	return ch
}
func (c *manualClock) Advance(delay time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(delay)
	due := []chan time.Time{}
	kept := c.timers[:0]
	for _, timer := range c.timers {
		if !timer.at.After(c.now) {
			due = append(due, timer.ch)
		} else {
			kept = append(kept, timer)
		}
	}
	c.timers = kept
	now := c.now
	c.mu.Unlock()
	for _, ch := range due {
		ch <- now
	}
}
func (c *manualClock) waitTimer(t *testing.T, want time.Duration) {
	t.Helper()
	select {
	case got := <-c.scheduled:
		if got != want {
			t.Fatalf("timer=%s want=%s", got, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("missing %s cadence", want)
	}
}
func (c *manualClock) scheduledCount() int { c.mu.Lock(); defer c.mu.Unlock(); return c.total }

type probeCall struct {
	timeout  time.Duration
	deadline time.Time
}
type probeReturn struct{ err error }
type controlledProbe struct {
	mu       sync.Mutex
	calls    chan probeCall
	release  chan error
	returned chan probeReturn
	total    int
}

func newControlledProbe() *controlledProbe {
	return &controlledProbe{calls: make(chan probeCall, 8), release: make(chan error, 8), returned: make(chan probeReturn, 8)}
}
func (p *controlledProbe) Probe(ctx context.Context, timeout time.Duration) error {
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Time{}
	}
	p.mu.Lock()
	p.total++
	p.mu.Unlock()
	p.calls <- probeCall{timeout: timeout, deadline: deadline}
	select {
	case err := <-p.release:
		p.returned <- probeReturn{err}
		return err
	case <-ctx.Done():
		err := ctx.Err()
		p.returned <- probeReturn{err}
		return err
	}
}
func (p *controlledProbe) waitCall(t *testing.T) probeCall {
	t.Helper()
	select {
	case result := <-p.calls:
		return result
	case <-time.After(2 * time.Second):
		t.Fatal("probe did not start")
		return probeCall{}
	}
}
func (p *controlledProbe) releaseResult(err error) { p.release <- err }
func (p *controlledProbe) releaseIfHeld(err error) {
	select {
	case p.release <- err:
	default:
	}
}
func (p *controlledProbe) waitReturn(t *testing.T) probeReturn {
	t.Helper()
	select {
	case result := <-p.returned:
		return result
	case <-time.After(2 * time.Second):
		t.Fatal("probe did not return")
		return probeReturn{}
	}
}
func (p *controlledProbe) callCount() int { p.mu.Lock(); defer p.mu.Unlock(); return p.total }

type processedProbe struct {
	state ReadyState
	err   error
}
type unitObserver struct {
	mu                sync.Mutex
	publish           bool
	after             bool
	exit              bool
	beforePublish     chan ReadyState
	allowPublish      chan struct{}
	afterPublish      chan ReadyState
	allowAfterPublish chan struct{}
	processed         chan processedProbe
	beforeExit        chan struct{}
	allowExit         chan struct{}
	exited            chan struct{}
	holdExited        bool
	allowExited       chan struct{}
	exitOnce          sync.Once
}

func newUnitObserver() *unitObserver {
	return &unitObserver{beforePublish: make(chan ReadyState, 2), allowPublish: make(chan struct{}, 2), afterPublish: make(chan ReadyState, 2), allowAfterPublish: make(chan struct{}, 2), processed: make(chan processedProbe, 8), beforeExit: make(chan struct{}, 2), allowExit: make(chan struct{}, 2), exited: make(chan struct{}), allowExited: make(chan struct{}, 2)}
}
func (o *unitObserver) armPublish() { o.mu.Lock(); o.publish = true; o.mu.Unlock() }
func (o *unitObserver) BeforePublish(state ReadyState) {
	o.mu.Lock()
	armed := o.publish
	o.publish = false
	o.after = armed
	o.mu.Unlock()
	if !armed {
		return
	}
	o.beforePublish <- state
	<-o.allowPublish
}
func (o *unitObserver) AfterPublish(state ReadyState) {
	o.mu.Lock()
	armed := o.after
	o.after = false
	o.mu.Unlock()
	if !armed {
		return
	}
	o.afterPublish <- state
	<-o.allowAfterPublish
}
func (o *unitObserver) releasePublish()      { o.allowPublish <- struct{}{} }
func (o *unitObserver) releaseAfterPublish() { o.allowAfterPublish <- struct{}{} }
func (o *unitObserver) waitBeforePublish(t *testing.T) ReadyState {
	t.Helper()
	select {
	case result := <-o.beforePublish:
		return result
	case <-time.After(2 * time.Second):
		t.Fatal("missing before-publish hook")
		return ReadyState{}
	}
}
func (o *unitObserver) waitAfterPublish(t *testing.T) ReadyState {
	t.Helper()
	select {
	case result := <-o.afterPublish:
		return result
	case <-time.After(2 * time.Second):
		t.Fatal("missing after-publish hook")
		return ReadyState{}
	}
}
func (o *unitObserver) ProbeProcessed(state ReadyState, err error) {
	o.processed <- processedProbe{state, err}
}
func (o *unitObserver) waitProcessed(t *testing.T) processedProbe {
	t.Helper()
	select {
	case result := <-o.processed:
		return result
	case <-time.After(2 * time.Second):
		t.Fatal("missing processed probe")
		return processedProbe{}
	}
}
func (o *unitObserver) armExit() { o.mu.Lock(); o.exit = true; o.mu.Unlock() }
func (o *unitObserver) armMonitorExited() {
	o.mu.Lock()
	o.holdExited = true
	o.mu.Unlock()
}
func (o *unitObserver) BeforeMonitorExit() {
	o.mu.Lock()
	armed := o.exit
	o.exit = false
	o.mu.Unlock()
	if !armed {
		return
	}
	o.beforeExit <- struct{}{}
	<-o.allowExit
}
func (o *unitObserver) waitBeforeExit(t *testing.T) {
	t.Helper()
	select {
	case <-o.beforeExit:
	case <-time.After(2 * time.Second):
		t.Fatal("missing before-exit hook")
	}
}
func (o *unitObserver) releaseExit() { o.allowExit <- struct{}{} }
func (o *unitObserver) MonitorExited() {
	o.mu.Lock()
	hold := o.holdExited
	o.holdExited = false
	o.mu.Unlock()
	o.exitOnce.Do(func() { close(o.exited) })
	if hold {
		<-o.allowExited
	}
}
func (o *unitObserver) releaseMonitorExited() { o.allowExited <- struct{}{} }
func (o *unitObserver) waitExited(t *testing.T) {
	t.Helper()
	select {
	case <-o.exited:
	case <-time.After(2 * time.Second):
		t.Fatal("monitor did not exit")
	}
}

type snapshotConsumer struct {
	first     chan ReadyState
	begin     chan struct{}
	active    chan struct{}
	abortc    chan struct{}
	done      chan snapshotResult
	abortOnce sync.Once
}
type snapshotResult struct {
	sawPublished bool
	torn         bool
	state        ReadyState
	reads        int
}

func startConsumer(m *Manager, before, published ReadyState) *snapshotConsumer {
	c := &snapshotConsumer{first: make(chan ReadyState, 1), begin: make(chan struct{}), active: make(chan struct{}), abortc: make(chan struct{}), done: make(chan snapshotResult, 1)}
	go func() {
		result := snapshotResult{}
		first := m.Snapshot()
		c.first <- first
		if first != before {
			result.torn, result.state, result.reads = true, first, 1
			c.done <- result
			return
		}
		select {
		case <-c.begin:
		case <-c.abortc:
			c.done <- result
			return
		}
		close(c.active)
		for range 4096 {
			select {
			case <-c.abortc:
				c.done <- result
				return
			default:
			}
			state := m.Snapshot()
			result.reads++
			if state == published {
				result.sawPublished = true
				c.done <- result
				return
			}
			if state != before {
				result.torn, result.state = true, state
				c.done <- result
				return
			}
			runtime.Gosched()
		}
		c.done <- result
	}()
	return c
}
func (c *snapshotConsumer) abort() { c.abortOnce.Do(func() { close(c.abortc) }) }
func (c *snapshotConsumer) waitFirstWithoutClock(t *testing.T, gate *manualClockGate) ReadyState {
	t.Helper()
	select {
	case state := <-c.first:
		return state
	case <-gate.entered:
		t.Fatal("Snapshot reached the injected monitor clock")
		return ReadyState{}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("Snapshot waited at the held publication boundary")
		return ReadyState{}
	}
}
func (c *snapshotConsumer) startOverlap(t *testing.T) {
	t.Helper()
	close(c.begin)
	select {
	case <-c.active:
	case result := <-c.done:
		t.Fatalf("Snapshot consumer stopped before publication release: %+v", result)
	case <-time.After(200 * time.Millisecond):
		t.Fatal("Snapshot consumer did not become active before publication release")
	}
}
func (c *snapshotConsumer) wait(t *testing.T) snapshotResult {
	t.Helper()
	select {
	case result := <-c.done:
		return result
	case <-time.After(2 * time.Second):
		t.Fatal("Snapshot consumer blocked")
		return snapshotResult{}
	}
}
func assertStopPending(t *testing.T, stopped <-chan error) {
	t.Helper()
	timer := time.NewTimer(200 * time.Millisecond)
	defer timer.Stop()
	select {
	case err := <-stopped:
		t.Fatalf("Stop returned before monitor exit: %v", err)
	case <-timer.C:
	}
}
func waitStop(t *testing.T, stopped <-chan error) error {
	t.Helper()
	select {
	case err := <-stopped:
		return err
	case <-time.After(2 * time.Second):
		t.Fatal("Stop did not join monitor")
		return nil
	}
}
