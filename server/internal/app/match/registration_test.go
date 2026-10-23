package match

import (
	"errors"
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
)

func TestOwnerStopNotifiesAcceptedPendingRegistrations(t *testing.T) {
	// Both the accepted registration and done are ready when the production
	// loop starts. Repetition exercises either select order without a callback
	// or a second implementation of the loop.
	for attempt := range 200 {
		owner := contentActor(t)
		client := &subscription{out: make(chan app.MatchView, 1), done: make(chan struct{}), closes: make(chan app.MatchTerminal, 1)}
		if err := owner.register("a", client); err != nil {
			t.Fatal(err)
		}
		owner.stopOnce.Do(func() { close(owner.done) })
		go owner.Run()
		owner.StopAndRequestTerminal(app.MatchTerminalOwnershipLost)
		terminal := client.terminalRequested.Load()
		if terminal == nil || terminal.Cause != app.MatchTerminalOwnershipLost {
			t.Fatalf("attempt %d: accepted pending registration terminal=%v", attempt, terminal)
		}
	}
}

func TestOwnerStopClosesRegistrationBeforeJoiningLoop(t *testing.T) {
	owner := contentActor(t)
	stopped := make(chan struct{})
	go func() {
		owner.StopAndRequestTerminal(app.MatchTerminalGenerationStopped)
		close(stopped)
	}()
	defer func() {
		go owner.Run()
		select {
		case <-stopped:
		case <-time.After(time.Second):
			t.Error("shutdown did not join the owner loop")
		}
	}()
	select {
	case <-owner.done:
	case <-time.After(time.Second):
		t.Fatal("shutdown did not publish its stop signal")
	}
	select {
	case <-owner.finished:
		t.Fatal("test must exercise admission before the owner loop has joined")
	default:
	}
	client := &subscription{out: make(chan app.MatchView, 1), done: make(chan struct{}), closes: make(chan app.MatchTerminal, 1)}
	if err := owner.register("a", client); !errors.Is(err, app.ErrMatchUnavailable) {
		t.Fatalf("registration after stop signal=%v, want match unavailable", err)
	}
}
