package app

import (
	"context"
	domain "github.com/Stasyamba/BombersOpensource/server/internal/profile"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	purchasestore "github.com/Stasyamba/BombersOpensource/server/internal/storage/purchase"
)

type ItemSelectionCommand struct{ OperationID, Code string }

// The profile service shares the existing preparation gate and transaction
// owner with character selection. A lost response reuses the original key.
func (o *ProfileService) SelectItemProfile(ctx context.Context, token []byte, command ItemSelectionCommand) (ProfileResult, error) {
	login, err := o.sessions.ResumeActivity(ctx, token)
	if err != nil {
		return ProfileResult{}, SessionFailure(err)
	}
	level := 0
	if command.Code != "" {
		item, found := itemByCode(o.release, command.Code)
		if !found {
			return ProfileResult{}, ErrInvalidPurchase
		}
		level = item.RequiredLevel
	}
	if command.OperationID == "" || !o.gate.LockLobby(ctx) {
		return ProfileResult{}, ErrBusy
	}
	defer o.gate.UnlockLobby()
	profileID := login.Profile.ID
	input := operation.EffectInput{OperationKey: "playable:item-selection:" + profileID + ":" + command.OperationID, RequestHash: requestHash("item-selection/v1", o.release.OperationContractID(), profileID, command.OperationID, command.Code), Kind: "profile.item.select", ExpectedGeneration: o.purchase.generation(), RequestProfileID: &profileID, ExistingProfiles: []operation.ProfileExpectation{{ProfileID: profileID}}}
	if _, err = o.purchase.purchases.SelectItem(ctx, purchasestore.SelectItemInput{Operation: input, ProfileID: profileID, Code: command.Code, RequiredLevel: level}); err != nil {
		return ProfileResult{}, err
	}
	profile, err := o.purchase.readProfile(ctx, profileID)
	if err != nil {
		return ProfileResult{}, err
	}
	return o.profileResult(profile), nil
}

type ShopOnboardingStore interface {
	AdvanceShop(context.Context, string, string, domain.ShopStage) (domain.ShopStage, error)
}

func (o *ProfileService) AdvanceShop(ctx context.Context, token []byte, phase string, stage domain.ShopStage) (domain.ShopStage, error) {
	identity, err := o.sessions.ResumeIdentity(ctx, token)
	if err != nil {
		return 0, SessionFailure(err)
	}
	store, ok := o.intro.(ShopOnboardingStore)
	if !ok {
		return 0, ErrUnavailable
	}
	return store.AdvanceShop(ctx, identity.ProfileID, phase, stage)
}
