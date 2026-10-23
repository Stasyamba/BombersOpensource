package app

import (
	"context"
	"time"
)

var (
	ErrMatchNotParticipant = matchError("not a current match participant")
	ErrMatchUnavailable    = matchError("match unavailable")
	ErrMatchConnectBusy    = matchError("match connection admission busy")
)

type matchError string

func (e matchError) Error() string { return "app: " + string(e) }

// MatchGateway separates pre-upgrade authorization from connection attachment
// so transport can retain HTTP refusals before it accepts a WebSocket.
type MatchGateway interface {
	AuthorizeMatch(context.Context, []byte) (MatchAdmission, error)
}

type MatchAdmission interface {
	ConnectMatch(context.Context) (MatchConnection, error)
}

type MatchConnection interface {
	Snapshots() <-chan MatchView
	Terminals() <-chan MatchTerminal
	Done() <-chan struct{}
	Submit(context.Context, MatchInput) error
	RequestTerminal(MatchTerminal)
	TerminalRequest() (MatchTerminal, bool)
	ObserveWriter(time.Duration, bool)
	BindTransportLifecycle(handlerDone, writerDone, closerDone <-chan struct{})
	Stop()
	Close()
}

type MatchInput struct {
	Kind      string
	Direction string
	Item      string
	Pressed   bool
	Cursor    uint64
}

// MatchTerminalCause describes an application event without choosing a wire
// protocol close code. Transport owns the stable WebSocket mapping.
type MatchTerminalCause string

const (
	MatchTerminalGenerationStopped MatchTerminalCause = "generation_stopped"
	MatchTerminalOwnershipLost     MatchTerminalCause = "ownership_lost"
	MatchTerminalRoundComplete     MatchTerminalCause = "round_complete"
	MatchTerminalTextUnsupported   MatchTerminalCause = "text_unsupported"
	MatchTerminalInvalidMessage    MatchTerminalCause = "invalid_message"
	MatchTerminalInputRateExceeded MatchTerminalCause = "input_rate_exceeded"
)

type MatchTerminal struct{ Cause MatchTerminalCause }
