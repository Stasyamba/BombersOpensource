package room

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app/match"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/ownership"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/round"
	domainprofile "github.com/Stasyamba/BombersOpensource/server/internal/profile"
)

func forfeitTestOwner(t *testing.T) *match.Owner {
	t.Helper()
	release, err := catalog.LoadFirstRelease(os.DirFS("../../../.."))
	if err != nil {
		t.Fatal(err)
	}
	state, err := match.NewWorldOnMap(release, "forfeit-boundary", "fields-1", 1, []domainprofile.Snapshot{{ID: "a", SelectedCharacterCode: "r2-d3"}, {ID: "b", SelectedCharacterCode: "zombie"}})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	return match.NewOwner(state, map[string]string{"a": "A", "b": "B"}, ownership.StaticView(ownership.ReadyState{Ready: true, Generation: 1, LastProof: now}))
}

func TestCanonicalActor_ForfeitWorldEventDoesNotWaitForAdapterMutex(t *testing.T) {
	owner := forfeitTestOwner(t)
	now := time.Now()
	owner.BindSessions([]session.ActorBinding{{ProfileID: "a", SessionID: "a-session", Deadline: session.NewDeadlineHandle(now.Add(time.Minute))}, {ProfileID: "b", SessionID: "b-session", Deadline: session.NewDeadlineHandle(now.Add(time.Minute))}}, now)
	go owner.Run()
	defer owner.Stop()

	coordinator := &Coordinator{}
	coordinator.mu.Lock()
	defer coordinator.mu.Unlock()
	result := make(chan struct {
		ack match.ForfeitAck
		err error
	}, 1)
	go func() {
		ack, err := owner.RequestForfeit(context.Background(), "a", "a-session")
		result <- struct {
			ack match.ForfeitAck
			err error
		}{ack, err}
	}()
	select {
	case value := <-result:
		if value.err != nil || value.ack != match.ForfeitAccepted {
			t.Fatalf("forfeit under room lock = ack %v, err %v", value.ack, value.err)
		}
	case <-time.After(time.Second):
		t.Fatal("forfeit waited for coordinator mutex")
	}

	deadline := time.After(time.Second)
	for {
		select {
		case event := <-owner.DurableEvents():
			if !event.Terminal {
				continue
			}
			found := false
			for _, participant := range event.State.Round.Participants {
				if participant.ID == "a" {
					found = true
					if participant.EliminationCause != round.VoluntaryLeave {
						t.Fatalf("forfeit cause = %q", participant.EliminationCause)
					}
				}
			}
			if !found {
				t.Fatal("durable world outcome omitted forfeiting participant")
			}
			return
		case <-deadline:
			t.Fatal("forfeit did not reach durable world outcome")
		}
	}
}

func TestForfeitCleanupMatchesOnlyActorOrEmptyOldLobby(t *testing.T) {
	owner, different := forfeitTestOwner(t), forfeitTestOwner(t)
	cases := []struct {
		name    string
		attempt *roomAttempt
		want    bool
	}{
		{name: "same_actor", attempt: &roomAttempt{actor: owner, matchID: owner.MatchID()}, want: true},
		{name: "old_empty_lobby", attempt: &roomAttempt{phase: "lobby"}, want: true},
		{name: "new_match", attempt: &roomAttempt{phase: "lobby", matchID: "new"}},
		{name: "new_pending_actor", attempt: &roomAttempt{phase: "lobby", pendingActor: different}},
		{name: "different_actor", attempt: &roomAttempt{phase: "playing", actor: different, matchID: owner.MatchID()}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := forfeitCleanupMatches(test.attempt, owner); got != test.want {
				t.Fatalf("cleanup match = %t, want %t", got, test.want)
			}
		})
	}
}
