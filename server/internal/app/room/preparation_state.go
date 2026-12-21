package room

import (
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/match"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	domainprofile "github.com/Stasyamba/BombersOpensource/server/internal/profile"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/preparation"
)

type readyParticipant struct {
	botType  string
	profile  domainprofile.Snapshot
	slot     int16
	revision int
}
type pendingReadyParticipant struct {
	profile domainprofile.Snapshot
	input   preparation.ReadyInput
}
type pendingRoomStart struct {
	input       preparation.StartInput
	bindings    []session.ActorBinding
	epoch       time.Time
	quick       bool
	uncertain   bool
	rollingBack bool
}

type roomAttempt struct {
	roomID       string
	matchID      string
	arenaCode    string
	mapSeed      uint64
	ready        map[string]readyParticipant
	pendingReady map[string]pendingReadyParticipant
	readyVersion map[string]int
	actor        *match.Owner
	pendingActor *match.Owner
	pendingStart *pendingRoomStart
	phase        string
	revision     uint64
	autoReadyAt  map[string]time.Time
	gatherAt     time.Time
	countdownAt  time.Time
	preview      *app.MatchView
	// previewStarted survives a 3→2 rebuild until this attempt resets.
	previewStarted bool
	awaitExplicit  map[string]bool // cancellation/result never silently re-reserves energy
}
