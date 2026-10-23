package app

import (
	"context"
	"errors"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	domainprofile "github.com/Stasyamba/BombersOpensource/server/internal/profile"
)

var (
	ErrBusy        = errors.New("app: admission busy")
	ErrUnavailable = errors.New("app: runtime unavailable")
)

var (
	ErrRoomRequired     = errors.New("app: room membership required")
	ErrArenaUnavailable = errors.New("app: arena unavailable")
	ErrArenaLocked      = errors.New("app: arena already locked")
)

// SessionError reports that an application scenario could not authenticate its
// already-decoded credential. It preserves the underlying session failure
// without exposing a transport concern through the public boundary.
type SessionError struct{ cause error }

func (e *SessionError) Error() string { return e.cause.Error() }

func (e *SessionError) Unwrap() error { return e.cause }

// SessionFailure marks an error from application-level session admission so
// transport can retain the established session response contract.
func SessionFailure(err error) error {
	if err == nil {
		return nil
	}
	return &SessionError{cause: err}
}

// Profile is the transport-neutral public boundary for login and profile
// catalog operations. Credentials are already decoded transport values; no
// HTTP request, cookie, DTO, or status value crosses this boundary.
type Profile interface {
	LoginProfile(context.Context, string) (LoginResult, error)
	CatalogProfile() Catalog
	PurchaseProfile(context.Context, []byte, PurchaseCommand) (ProfileResult, error)
	SelectCharacterProfile(context.Context, []byte, CharacterCommand) (ProfileResult, error)
}

// Lobby is the transport-neutral boundary for a member preparing a match.
// Credentials have been structurally decoded by transport before these calls.
type Lobby interface {
	ReadyProfile(context.Context, []byte) error
	SelectArena(context.Context, []byte, string) (string, error)
}

// Health reports whether this application generation can serve game traffic.
type Health interface {
	Health() error
}

type LoginResult struct {
	Token   []byte
	Profile ProfileResult
}

type ProfileResult struct {
	Snapshot domainprofile.Snapshot
	Levels   []catalog.Level
	At       time.Time
}

type Catalog struct {
	ContentVersion string
	Locations      []catalog.Location
	Characters     []catalog.Character
	Items          []catalog.Item
	Colors         []catalog.Color
	Offers         []catalog.Offer
	Maps           []catalog.Arena
	Levels         []catalog.Level
	Economy        catalog.EconomyRules
	MatchRewards   catalog.MatchRewards
}
