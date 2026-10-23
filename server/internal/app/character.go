package app

import (
	"context"
	"fmt"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	domainprofile "github.com/Stasyamba/BombersOpensource/server/internal/profile"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	purchasestore "github.com/Stasyamba/BombersOpensource/server/internal/storage/purchase"
)

// CharacterCommand carries the transport-neutral selection intent.
type CharacterCommand struct {
	ProfileID   string
	OperationID string
	Code        string
}

type CharacterConfig struct {
	Release     catalog.Release
	Purchases   *purchasestore.Store
	ReadProfile ProfileReader
	Generation  Generation
}

// CharacterService owns the durable character-selection scenario. It shares
// the established operation key, request hash, generation fence, and profile
// read with the existing endpoint while owning no HTTP/session details.
type CharacterService struct {
	release     catalog.Release
	purchases   *purchasestore.Store
	readProfile ProfileReader
	generation  Generation
}

func NewCharacter(config CharacterConfig) (*CharacterService, error) {
	if config.Purchases == nil || config.ReadProfile == nil || config.Generation == nil || config.Release.ID() == "" {
		return nil, ErrInvalidPurchase
	}
	return &CharacterService{release: config.Release, purchases: config.Purchases, readProfile: config.ReadProfile, generation: config.Generation}, nil
}

// ValidCode checks the immutable release catalog before a caller reserves
// mutable admission. Invalid input must not turn into a busy response.
func (s *CharacterService) ValidCode(code string) bool {
	if s == nil {
		return false
	}
	_, found := characterByCode(s.release, code)
	return found
}

func (s *CharacterService) Select(ctx context.Context, command CharacterCommand) (domainprofile.Snapshot, error) {
	if s == nil || command.ProfileID == "" || command.OperationID == "" {
		return domainprofile.Snapshot{}, ErrInvalidPurchase
	}
	character, found := characterByCode(s.release, command.Code)
	if !found {
		return domainprofile.Snapshot{}, ErrInvalidPurchase
	}
	input := operation.EffectInput{
		OperationKey:       "playable:character:" + command.ProfileID + ":" + command.OperationID,
		RequestHash:        requestHash("character/v1", s.release.OperationContractID(), command.ProfileID, command.OperationID, character.Code),
		Kind:               "profile.character.select",
		ExpectedGeneration: s.generation(),
		RequestProfileID:   &command.ProfileID,
		ExistingProfiles:   []operation.ProfileExpectation{{ProfileID: command.ProfileID}},
	}
	if _, err := s.purchases.SelectCharacter(ctx, purchasestore.SelectCharacterInput{Operation: input, ProfileID: command.ProfileID, Code: character.Code}); err != nil {
		return domainprofile.Snapshot{}, err
	}
	profile, err := s.readProfile(ctx, command.ProfileID)
	if err != nil {
		return domainprofile.Snapshot{}, fmt.Errorf("%w: %w", ErrProfileRead, err)
	}
	return profile, nil
}
