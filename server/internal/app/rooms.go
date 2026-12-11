package app

import (
	"context"
	"errors"
	"fmt"

	room "github.com/Stasyamba/BombersOpensource/server/internal/app/room/registry"
)

var (
	ErrRoomNotFound       = errors.New("app: room not found")
	ErrRoomFull           = errors.New("app: room full")
	ErrMatchStarted       = errors.New("app: room match started")
	ErrWrongRoomPassword  = errors.New("app: wrong room password")
	ErrLocationLocked     = errors.New("app: room location locked")
	ErrInsufficientEnergy = errors.New("app: insufficient energy")
	ErrRoomSessionActive  = errors.New("app: room session active")
	ErrRoomInvalid        = errors.New("app: invalid room request")
	ErrRoomUnavailable    = errors.New("app: room unavailable")
	ErrRoomNotMember      = errors.New("app: room membership missing")
	ErrForfeitRequired    = errors.New("app: forfeit confirmation required")
	ErrMatchBusy          = errors.New("app: match busy")
	ErrRoomKind           = errors.New("app: room kind unavailable")
	ErrQuickStale         = errors.New("app: quick search id is stale")
)

// Rooms is the transport-neutral boundary for normal lobby-room operations.
// Transport validates request document shape and passes only decoded values.
type Rooms interface {
	ListRooms(context.Context, []byte) ([]Room, error)
	CreateRoom(context.Context, []byte, CreateRoomCommand) (Room, error)
	QuickRoom(context.Context, []byte, string) error
	JoinRoom(context.Context, []byte, JoinRoomCommand) error
	LeaveRoom(context.Context, []byte, bool) error
}

// QuickSearch is implemented by the game-owned quick-play coordinator. The
// legacy Rooms.QuickRoom method remains for older protocol consumers.
type QuickSearch interface {
	StartQuick(context.Context, []byte, QuickCommand) error
	CancelQuick(context.Context, []byte, string) error
}

type RoomInvitationPreview struct {
	Title, ShortCode, LocationCode string
}

type RoomInvitations interface {
	PreviewInvitation(string) (RoomInvitationPreview, error)
}

type QuickCommand struct {
	LocationCode string
	SearchID     string
}

type ReleaseQuickCommand struct{ RoomID, MatchID, ReleaseID string }

type Room struct {
	ID           string
	ShortCode    string
	Title        string
	LocationCode string
	Private      bool
	Capacity     int
	MemberCount  int
	Started      bool
	ArenaCode    string
	Kind         string
}

type CreateRoomCommand struct {
	Title        string
	LocationCode string
	Private      bool
	Password     string
	Capacity     int
}

type JoinRoomCommand struct {
	RoomID      string
	Password    string
	InviteToken string
}

// RoomFailure maps room-registry implementation errors to stable application
// outcomes. The cause is retained for internal diagnostics and errors.Is.
func RoomFailure(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, room.ErrRoomNotFound):
		return fmt.Errorf("%w: %w", ErrRoomNotFound, err)
	case errors.Is(err, room.ErrRoomFull):
		return fmt.Errorf("%w: %w", ErrRoomFull, err)
	case errors.Is(err, room.ErrMatchStarted):
		return fmt.Errorf("%w: %w", ErrMatchStarted, err)
	case errors.Is(err, room.ErrWrongPassword):
		return fmt.Errorf("%w: %w", ErrWrongRoomPassword, err)
	case errors.Is(err, room.ErrLocationLocked):
		return fmt.Errorf("%w: %w", ErrLocationLocked, err)
	case errors.Is(err, room.ErrInsufficientEnergy):
		return fmt.Errorf("%w: %w", ErrInsufficientEnergy, err)
	case errors.Is(err, room.ErrSessionActive):
		return fmt.Errorf("%w: %w", ErrRoomSessionActive, err)
	case errors.Is(err, room.ErrRoomKind):
		return fmt.Errorf("%w: %w", ErrRoomKind, err)
	case errors.As(err, new(*room.ValidationError)):
		return fmt.Errorf("%w: %w", ErrRoomInvalid, err)
	default:
		return fmt.Errorf("%w: %w", ErrRoomUnavailable, err)
	}
}
