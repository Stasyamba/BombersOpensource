//go:build integration

package match

import (
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/round"
)

type IntegrationInput struct {
	ProfileID, SessionID, Kind, Direction, Item string
	Pressed                                     bool
	Cursor                                      uint64
	Controller                                  session.AdmissionView
	ControllerBound                             bool
}
type IntegrationClientLifecycle struct{ HandlerDone, WriterDone, CloserDone <-chan struct{} }

func (a *Owner) IntegrationSubmit(v IntegrationInput) bool {
	select {
	case a.inputs <- input{profileID: v.ProfileID, sessionID: v.SessionID, kind: v.Kind, direction: v.Direction, item: v.Item, pressed: v.Pressed, cursor: v.Cursor, controller: v.Controller, controllerBound: v.ControllerBound}:
		return true
	default:
		return false
	}
}
func (a *Owner) IntegrationStepAt(now time.Time)                       { a.stepAt(now, now) }
func (a *Owner) IntegrationWorldNowUS() int64                          { return a.state.NowUS }
func (a *Owner) IntegrationCursor(id string) uint64                    { return a.cursors[id] }
func (a *Owner) IntegrationAction(id string) app.MatchActionResultView { return a.actions[id] }
func (a *Owner) IntegrationBombCount() int                             { return len(a.state.Bombs.Bombs) }
func (a *Owner) IntegrationCharacter(id string) string                 { return a.characters[id] }
func (a *Owner) IntegrationCause(id string) round.EliminationCause {
	for _, p := range a.state.Round.Participants {
		if p.ID == id {
			return p.EliminationCause
		}
	}
	return ""
}
func (a *Owner) IntegrationName(id string) string { return a.names[id] }
func (a *Owner) IntegrationSubscribe(profileID string) <-chan app.MatchView {
	client := &subscription{out: make(chan app.MatchView, 32), done: make(chan struct{})}
	a.subscriptionChanges <- subscriptionChange{profileID: profileID, subscription: client, add: true}
	return client.out
}
func (a *Owner) IntegrationClientLifecycles() []IntegrationClientLifecycle {
	out := []IntegrationClientLifecycle{}
	for _, group := range a.subscriptions {
		for client := range group {
			out = append(out, IntegrationClientLifecycle{client.handlerDone, client.writerDone, client.closerDone})
		}
	}
	return out
}
func (a *Owner) IntegrationStepNow() { a.step() }
