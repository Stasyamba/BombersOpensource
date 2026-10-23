package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestValidateTargetRejectsPlayableAndNonLocalTargets(t *testing.T) {
	for _, raw := range []string{
		"http://127.0.0.1:4303",
		"http://localhost",
		"http://example.test:4318",
		"http://127.0.0.1:4318?unsafe=yes",
	} {
		if err := validateTarget(raw); err == nil {
			t.Fatalf("validateTarget(%q) unexpectedly succeeded", raw)
		}
	}
	if err := validateTarget("http://127.0.0.1:4318"); err != nil {
		t.Fatalf("valid isolated target rejected: %v", err)
	}
}

func TestParseConfigRequiresCompleteRooms(t *testing.T) {
	for _, limit := range []string{"-1", "65"} {
		if _, err := parseConfig([]string{"-base-url", "http://localhost:4318", "-http-concurrency", limit}); err == nil {
			t.Fatalf("HTTP concurrency %s accepted", limit)
		}
	}
	if _, err := parseConfig([]string{"-base-url", "http://localhost:4318", "-players", "3", "-match-size", "2"}); err == nil {
		t.Fatal("partial room cohort accepted")
	}
	c, err := parseConfig([]string{"-base-url", "http://localhost:4318", "-players", "4", "-match-size", "2", "-prefix", "load-A", "-setup-parallel", "8", "-http-concurrency", "4"})
	if err != nil || c.players != 4 || c.matchSize != 2 || c.httpConcurrency != 4 {
		t.Fatalf("config=%+v err=%v", c, err)
	}
}

func TestHTTPBudgetCancelsWaitingRequestsAndReleasesSlots(t *testing.T) {
	started := make(chan struct{}, 3)
	release := make(chan struct{})
	var released sync.Once
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		started <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() { released.Do(func() { close(release) }) })
	base, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	r := &runner{base: base, phase: newPhase(), metrics: newMetrics(), ctx: t.Context(), httpAdmission: make(chan struct{}, 2)}
	c := &loadClient{runner: r, http: server.Client()}
	done := make(chan error, 2)
	for range 2 {
		go func() { done <- c.callJSON(t.Context(), http.MethodGet, "/api/state", nil, nil) }()
	}
	for range 2 {
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("budget holders did not reach the server")
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if err := c.callJSON(ctx, http.MethodGet, "/api/state", nil, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waiting request returned %v, want deadline", err)
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("%d requests reached the server while both slots were held", got)
	}
	released.Do(func() { close(release) })
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if len(r.httpAdmission) != 0 {
		t.Fatal("completed requests retained HTTP slots")
	}
	if err := c.callJSON(t.Context(), http.MethodGet, "/api/state", nil, nil); err != nil {
		t.Fatalf("request after release: %v", err)
	}
}

func TestParseConfigRejectsZeroMatchSizeWithoutPanic(t *testing.T) {
	if _, err := parseConfig([]string{"-base-url", "http://localhost:4318", "-match-size", "0"}); err == nil {
		t.Fatal("zero match size accepted")
	}
}

func TestSafePathUsesFloorNeighborAndReturnsBacktrack(t *testing.T) {
	path := safePath([]wireTile{{X: 3, Y: 2, Kind: "floor"}, {X: 4, Y: 2, Kind: "floor"}}, wirePlayer{X: 3, Y: 2})
	if len(path) != 2 || path[0].name != "right" || path[1].name != "left" {
		t.Fatalf("safe path=%+v", path)
	}
	if got := safePath([]wireTile{{X: 3, Y: 2, Kind: "wall"}}, wirePlayer{X: 3, Y: 2}); got != nil {
		t.Fatalf("wall path=%+v", got)
	}
}

func TestSnapshotGapsAreRecordedPerClientAndWorldClockHasOneRepresentative(t *testing.T) {
	m := newMetrics()
	m.snapshot("observation", "first", "match", "playing", 100, 1, 10, 2, 0)
	m.snapshotGap("observation", 50)
	m.snapshot("observation", "second", "match", "playing", 200, 2, 10, 2, 0)
	m.snapshotGap("observation", 50)
	m.snapshot("observation", "first", "match", "playing", 300, 3, 10, 2, 0)
	if got := m.phases["observation"].WS.GapsUS.count; got != 2 {
		t.Fatalf("gap count=%d, want 2 client-local gaps", got)
	}
	clock := m.worlds["match"]
	if clock.lastSequence != 3 || clock.lastAtUS != 300 {
		t.Fatalf("representative clock=%+v", clock)
	}
	m.snapshot("observation", "second", "match", "playing", 400, 4, 10, 2, 1)
	m.snapshot("observation", "first", "match", "playing", 500, 5, 10, 2, 1)
	if got := m.phases["observation"].Commands.BombsObserved; got != 1 {
		t.Fatalf("observed bombs=%d, want representative-only 1", got)
	}
}

func TestCursorReceiptKeepsTheSendingPhase(t *testing.T) {
	phase := newPhase()
	phase.set("warmup")
	r := &runner{phase: phase, metrics: newMetrics()}
	c := &loadClient{runner: r, nickname: "bot", pending: map[uint64]cursorPending{1: {sent: time.Now(), phase: "warmup"}}}
	phase.set("observation")
	c.observeSnapshot(wireSnapshot{Type: "snapshot", Phase: "playing", MatchID: "match", Sequence: 1, Players: []wirePlayer{{Name: "bot", Alive: true, Cursor: 1}}}, 1)
	if got := r.metrics.phases["warmup"].Commands.Confirmed; got != 1 {
		t.Fatalf("warmup confirmations=%d, want 1", got)
	}
	if observation := r.metrics.phases["observation"]; observation != nil && observation.Commands.Confirmed != 0 {
		t.Fatalf("observation confirmations=%d, want 0", observation.Commands.Confirmed)
	}
}

func TestConnectReturnsPromptlyBeforeTheWorldStarts(t *testing.T) {
	c := &loadClient{statePhase: "countdown"}
	done := make(chan error, 1)
	go func() { done <- c.connect(context.Background()) }()
	select {
	case err := <-done:
		if !errors.Is(err, errWorldNotPlaying) {
			t.Fatalf("connect error=%v, want errWorldNotPlaying", err)
		}
	case <-time.After(100 * time.Millisecond):
		t.Fatal("connect blocked while checking a non-playing world")
	}
}

func TestWebSocketErrorSampleIsBoundedAndCarriesCloseCode(t *testing.T) {
	m := newMetrics()
	m.wsError("observation", websocket.CloseError{Code: websocket.StatusPolicyViolation, Reason: "test close"})
	samples := m.phases["observation"].WS.ErrorSamples
	if len(samples) != 1 || samples[0].At == "" || samples[0].Message == "" || samples[0].CloseCode == nil || *samples[0].CloseCode != int(websocket.StatusPolicyViolation) {
		t.Fatalf("samples=%+v", samples)
	}
}

func TestSendMoveFullWriterQueueRecordsAttemptAndDropWithoutPending(t *testing.T) {
	phase := newPhase()
	phase.set("observation")
	metrics := newMetrics()
	client := &loadClient{runner: &runner{phase: phase, metrics: metrics}, send: make(chan []byte, 1), pending: map[uint64]cursorPending{}}
	client.send <- []byte(`occupied`)

	cursor, enqueued := client.sendMove("right", true)
	if enqueued || cursor != 1 {
		t.Fatalf("sendMove=(%d,%t), want cursor 1 and rejected", cursor, enqueued)
	}
	commands := metrics.phases["observation"].Commands
	if commands.Attempts != 1 || commands.Sent != 0 || commands.Dropped != 1 || commands.Pending != 0 || len(client.pending) != 0 {
		t.Fatalf("commands=%+v pending=%+v", commands, client.pending)
	}
	if got := metrics.phases["observation"].WS.Errors["other"]; got != 1 {
		t.Fatalf("queue-full errors=%d, want 1", got)
	}
}

func TestSendMoveEnqueuedRecordsPendingOnlyAfterWriterQueueAdmission(t *testing.T) {
	phase := newPhase()
	phase.set("observation")
	metrics := newMetrics()
	client := &loadClient{runner: &runner{phase: phase, metrics: metrics}, send: make(chan []byte, 1), pending: map[uint64]cursorPending{}}

	cursor, enqueued := client.sendMove("right", true)
	if !enqueued || cursor != 1 {
		t.Fatalf("sendMove=(%d,%t), want cursor 1 and admitted", cursor, enqueued)
	}
	commands := metrics.phases["observation"].Commands
	if commands.Attempts != 1 || commands.Sent != 1 || commands.Dropped != 0 || commands.Pending != 1 || len(client.pending) != 1 {
		t.Fatalf("commands=%+v pending=%+v", commands, client.pending)
	}
	if len(client.send) != 1 {
		t.Fatalf("writer queue length=%d, want 1", len(client.send))
	}
	client.observeSnapshot(wireSnapshot{Type: "snapshot", Phase: "playing", MatchID: "match", Sequence: 1, Players: []wirePlayer{{Name: client.nickname, Cursor: cursor, Alive: true}}}, 1)
	commands = metrics.phases["observation"].Commands
	if commands.Confirmed != 1 || commands.Pending != 0 || len(client.pending) != 0 {
		t.Fatalf("immediate receipt commands=%+v pending=%+v", commands, client.pending)
	}
}
