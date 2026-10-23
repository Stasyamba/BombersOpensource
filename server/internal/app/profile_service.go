package app

import (
	"context"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	domainprofile "github.com/Stasyamba/BombersOpensource/server/internal/profile"
)

type lobbyGate interface {
	LockLobby(context.Context) bool
	UnlockLobby()
}

type ProfileService struct {
	intro     ControlsIntroStore
	sessions  *session.Manager
	purchase  *PurchaseService
	character *CharacterService
	release   catalog.Release
	clock     session.Clock
	gate      lobbyGate
}

// ProfileDependencies keeps profile scenarios independent of room state;
// the coordinator supplies only the shared preparation admission gate.
type ProfileDependencies struct {
	ControlsIntro ControlsIntroStore
	Sessions      *session.Manager
	Purchase      *PurchaseService
	Character     *CharacterService
	Release       catalog.Release
	Clock         session.Clock
	Gate          lobbyGate
}

func NewProfileService(deps ProfileDependencies) *ProfileService {
	return &ProfileService{intro: deps.ControlsIntro, sessions: deps.Sessions, purchase: deps.Purchase, character: deps.Character, release: deps.Release, clock: deps.Clock, gate: deps.Gate}
}

type ControlsIntroStore interface {
	AcknowledgeControlsIntro(context.Context, string, time.Time) (time.Time, error)
}

func (o *ProfileService) AcknowledgeControlsIntro(ctx context.Context, token []byte) (time.Time, error) {
	identity, err := o.sessions.ResumeIdentity(ctx, token)
	if err != nil {
		return time.Time{}, SessionFailure(err)
	}
	if o.intro == nil {
		return time.Time{}, ErrUnavailable
	}
	return o.intro.AcknowledgeControlsIntro(ctx, identity.ProfileID, o.clock.Now())
}

func (o *ProfileService) LoginProfile(ctx context.Context, nickname string) (LoginResult, error) {
	result, err := o.sessions.Login(ctx, session.LoginRequest{Nickname: nickname})
	if err != nil {
		return LoginResult{}, err
	}
	return LoginResult{Token: result.Token, Profile: o.profileResult(result.Profile)}, nil
}
func (o *ProfileService) CatalogProfile() Catalog {
	manifest := o.release.Manifest()
	return Catalog{ContentVersion: o.release.ID(), Locations: o.release.Locations(), Characters: manifest.Characters, Items: manifest.Items, Colors: manifest.Colors, Offers: manifest.Offers, Maps: o.release.Maps(), Levels: manifest.Levels, Economy: manifest.Economy, MatchRewards: manifest.Rewards}
}
func (o *ProfileService) PurchaseProfile(ctx context.Context, token []byte, command PurchaseCommand) (ProfileResult, error) {
	login, err := o.sessions.ResumeActivity(ctx, token)
	if err != nil {
		return ProfileResult{}, SessionFailure(err)
	}
	command.ProfileID = login.Profile.ID
	if !o.gate.LockLobby(ctx) {
		return ProfileResult{}, ErrBusy
	}
	defer o.gate.UnlockLobby()
	profile, err := o.purchase.Purchase(ctx, command)
	if err != nil {
		return ProfileResult{}, err
	}
	return o.profileResult(profile), nil
}
func (o *ProfileService) SelectCharacterProfile(ctx context.Context, token []byte, command CharacterCommand) (ProfileResult, error) {
	login, err := o.sessions.ResumeActivity(ctx, token)
	if err != nil {
		return ProfileResult{}, SessionFailure(err)
	}
	if !o.character.ValidCode(command.Code) {
		return ProfileResult{}, ErrInvalidPurchase
	}
	command.ProfileID = login.Profile.ID
	if !o.gate.LockLobby(ctx) {
		return ProfileResult{}, ErrBusy
	}
	defer o.gate.UnlockLobby()
	profile, err := o.character.Select(ctx, command)
	if err != nil {
		return ProfileResult{}, err
	}
	return o.profileResult(profile), nil
}
func (o *ProfileService) profileResult(snapshot domainprofile.Snapshot) ProfileResult {
	return ProfileResult{Snapshot: snapshot, Levels: o.release.Manifest().Levels, At: o.clock.Now()}
}

var _ Profile = (*ProfileService)(nil)
