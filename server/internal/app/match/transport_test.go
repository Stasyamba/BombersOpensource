package match

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/Stasyamba/BombersOpensource/server/internal/transport"
)

func TestTransportHTTPDecodeRejectsUnknownFieldBeforeActivity(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/api/login", bytes.NewBufferString(`{"nickname":"pilot","unexpected":true}`))
	var value struct {
		Nickname string `json:"nickname"`
	}
	if err := transport.DecodeJSONBody(httptest.NewRecorder(), request, 2048, &value); err == nil {
		t.Fatal("unknown HTTP field was accepted")
	}
}

func TestTransportSnapshotMailboxKeepsLatest(t *testing.T) {
	client := &subscription{out: make(chan app.MatchView, 1), done: make(chan struct{})}
	if queued, replaced := client.replaceSnapshot(app.MatchView{Sequence: 1}); !queued || replaced {
		t.Fatal("first snapshot mailbox result is wrong")
	}
	if queued, replaced := client.replaceSnapshot(app.MatchView{Sequence: 2}); !queued || !replaced {
		t.Fatal("snapshot mailbox rejected a live client")
	}
	if got := (<-client.out).Sequence; got != 2 {
		t.Fatalf("snapshot sequence=%d, want latest 2", got)
	}
	close(client.done)
	if queued, _ := client.replaceSnapshot(app.MatchView{Sequence: 3}); queued {
		t.Fatal("closed client accepted a snapshot")
	}
}

func TestTransportClientTerminalNotificationIsBounded(t *testing.T) {
	client := &subscription{done: make(chan struct{}), closes: make(chan app.MatchTerminal, 1)}
	client.requestClose(app.MatchTerminalGenerationStopped)
	// A second lifecycle observer cannot block a room/actor shutdown behind the
	// transport-owned closer; the first terminal reason remains authoritative.
	client.requestClose(app.MatchTerminalRoundComplete)
	request := <-client.closes
	if request != (app.MatchTerminal{Cause: app.MatchTerminalGenerationStopped}) {
		t.Fatalf("terminal request=%+v", request)
	}
	client.stop()
	client.stop()
	select {
	case <-client.done:
	default:
		t.Fatal("client stop did not close subscription")
	}
}

func TestTransportSnapshotMailboxConservesConcurrentPublication(t *testing.T) {
	client := &subscription{out: make(chan app.MatchView, 1), done: make(chan struct{})}
	const attempts = 100_000
	producerDone := make(chan struct{})
	consumerDone := make(chan struct{})
	var successful, replaced, received atomic.Uint64
	go func() {
		defer close(producerDone)
		for sequence := 1; sequence <= attempts; sequence++ {
			queued, dropped := client.replaceSnapshot(app.MatchView{Sequence: uint64(sequence)})
			if queued {
				successful.Add(1)
			}
			if dropped {
				replaced.Add(1)
			}
		}
	}()
	go func() {
		defer close(consumerDone)
		for {
			select {
			case <-client.out:
				received.Add(1)
			case <-producerDone:
				for {
					select {
					case <-client.out:
						received.Add(1)
					default:
						return
					}
				}
			}
		}
	}()
	<-consumerDone
	remaining := uint64(len(client.out))
	if got, want := successful.Load(), received.Load()+remaining+replaced.Load(); got != want {
		t.Fatalf("successful=%d received=%d remaining=%d replaced=%d", got, received.Load(), remaining, replaced.Load())
	}
}

func TestTransportActorDropsStaleQueuedInput(t *testing.T) {
	actor := contentActor(t)
	actor.boundSessions["a"] = "current"
	actor.inputs <- input{profileID: "a", sessionID: "current", controller: session.AdmissionView{}, controllerBound: true, kind: "move", direction: "right", pressed: true, cursor: 1}
	// This is the Attach race: a queued input carries a revoked typed
	// admission view, so the actor rejects it without a transport callback.
	actor.step()
	if got := actor.cursors["a"]; got != 0 {
		t.Fatalf("stale queued input advanced cursor to %d", got)
	}
	actor.inputs <- input{profileID: "a", sessionID: "current", kind: "move", direction: "right", pressed: true, cursor: 1}
	actor.step()
	if got := actor.cursors["a"]; got != 1 {
		t.Fatalf("current input cursor=%d, want 1", got)
	}
}

func TestTransportActorAcknowledgesAndDeduplicatesBombCursor(t *testing.T) {
	actor := contentActor(t)
	actor.inputs <- input{profileID: "a", kind: "bomb", cursor: 1}
	actor.step()
	if got := actor.actions["a"].Cursor; got != 1 {
		t.Fatalf("bomb cursor acknowledgement=%d, want 1", got)
	}
	if got := len(actor.state.Bombs.Bombs); got != 1 {
		t.Fatalf("bomb count=%d, want 1", got)
	}
	actor.inputs <- input{profileID: "a", kind: "bomb", cursor: 1}
	actor.step()
	if got := len(actor.state.Bombs.Bombs); got != 1 {
		t.Fatalf("replayed bomb count=%d, want 1", got)
	}
}
