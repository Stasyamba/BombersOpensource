// Package app contains transport-neutral application scenarios.
package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strconv"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	domainprofile "github.com/Stasyamba/BombersOpensource/server/internal/profile"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	purchasestore "github.com/Stasyamba/BombersOpensource/server/internal/storage/purchase"
)

var (
	ErrInvalidPurchase = errors.New("app: invalid purchase")
	ErrInvalidOffer    = errors.New("app: invalid offer purchase")
	ErrPurchaseKind    = errors.New("app: invalid purchase kind")
	ErrProfileRead     = errors.New("app: profile read failed")
)

type PurchaseCommand struct {
	ProfileID            string
	OperationID          string
	Kind                 string
	Code                 string
	ColorCode            string
	ExpectedPriceGold    *int64
	ExpectedPriceCrystal *int64
}

type ProfileReader func(context.Context, string) (domainprofile.Snapshot, error)
type Generation func() int64

type PurchaseConfig struct {
	Release     catalog.Release
	Purchases   *purchasestore.Store
	ReadProfile ProfileReader
	Generation  Generation
}

// PurchaseService is the narrow R2 facade for durable catalog purchases.
// The caller owns admission with the shared lobby gate; this service owns no
// HTTP, cookie, socket, room, session, pool, or transaction details.
type PurchaseService struct {
	release     catalog.Release
	purchases   *purchasestore.Store
	readProfile ProfileReader
	generation  Generation
}

func NewPurchase(config PurchaseConfig) (*PurchaseService, error) {
	if config.Purchases == nil || config.ReadProfile == nil || config.Generation == nil || config.Release.ID() == "" {
		return nil, ErrInvalidPurchase
	}
	return &PurchaseService{release: config.Release, purchases: config.Purchases, readProfile: config.ReadProfile, generation: config.Generation}, nil
}

func (s *PurchaseService) Purchase(ctx context.Context, command PurchaseCommand) (domainprofile.Snapshot, error) {
	if s == nil || command.ProfileID == "" || command.OperationID == "" {
		return domainprofile.Snapshot{}, ErrInvalidPurchase
	}
	input := operation.EffectInput{
		OperationKey:       "playable:purchase:" + command.ProfileID + ":" + command.OperationID,
		ExpectedGeneration: s.generation(),
		RequestProfileID:   &command.ProfileID,
		ExistingProfiles:   []operation.ProfileExpectation{{ProfileID: command.ProfileID}},
	}
	var err error
	switch command.Kind {
	case "item":
		price, ok := purchasePrice(command.ExpectedPriceGold)
		item, found := itemByCode(s.release, command.Code)
		if !ok || !found {
			return domainprofile.Snapshot{}, ErrInvalidPurchase
		}
		input.Kind = "catalog.purchase.item"
		input.RequestHash = requestHash("purchase/v1", s.release.OperationContractID(), command.ProfileID, command.OperationID, command.Kind, item.Code, priceHash(price))
		_, err = s.purchases.BuyItem(ctx, purchasestore.ItemInput{Operation: input, ProfileID: command.ProfileID, Code: item.Code, PriceGold: item.PriceGold, SecondUsePriceGold: item.SecondUsePriceGold, PriceMultiplier: item.PriceMultiplier, MaxUsesPerMatch: item.MaxUsesPerMatch, RequiredLevel: item.RequiredLevel, ExpectedPriceGold: price})
	case "character":
		price, ok := purchasePrice(command.ExpectedPriceGold)
		character, found := characterByCode(s.release, command.Code)
		if !ok || !found || character.StarterOwned {
			return domainprofile.Snapshot{}, ErrInvalidPurchase
		}
		input.Kind = "catalog.purchase.character"
		input.RequestHash = requestHash("purchase/v1", s.release.OperationContractID(), command.ProfileID, command.OperationID, command.Kind, character.Code, priceHash(price))
		_, err = s.purchases.BuyCharacter(ctx, purchasestore.CharacterInput{Operation: input, ProfileID: command.ProfileID, Code: character.Code, PriceGold: character.PriceGold, RequiredLevel: character.RequiredLevel, ExpectedPriceGold: price})
	case "offer":
		price, ok := purchasePrice(command.ExpectedPriceCrystal)
		offer, found := offerByCode(s.release, command.Code)
		if !ok || !found {
			return domainprofile.Snapshot{}, ErrInvalidOffer
		}
		input.Kind = "catalog.purchase.offer"
		input.RequestHash = requestHash("purchase/v1", s.release.OperationContractID(), command.ProfileID, command.OperationID, command.Kind, offer.Code, priceHash(price))
		_, err = s.purchases.BuyOffer(ctx, purchasestore.OfferInput{Operation: input, ProfileID: command.ProfileID, Code: offer.Code, CrystalPrice: offer.CrystalPrice, GrantedCurrency: offer.GrantedCurrency, GrantedAmount: offer.GrantedAmount, ExpectedCrystalPrice: price})
	case "color":
		price, ok := purchasePrice(command.ExpectedPriceCrystal)
		_, characterFound := characterByCode(s.release, command.Code)
		_, colorFound := colorByCode(s.release, command.ColorCode)
		if !ok || !characterFound || !colorFound {
			return domainprofile.Snapshot{}, ErrInvalidPurchase
		}
		input.Kind = "catalog.purchase.color"
		input.RequestHash = requestHash("purchase/v1", s.release.OperationContractID(), command.ProfileID, command.OperationID, command.Kind, command.Code, command.ColorCode, priceHash(price))
		_, err = s.purchases.BuyColor(ctx, purchasestore.ColorInput{Operation: input, ProfileID: command.ProfileID, CharacterCode: command.Code, ColorCode: command.ColorCode, ExpectedPriceCrystal: price})
	default:
		return domainprofile.Snapshot{}, ErrPurchaseKind
	}
	if err != nil {
		return domainprofile.Snapshot{}, err
	}
	profile, err := s.readProfile(ctx, command.ProfileID)
	if err != nil {
		return domainprofile.Snapshot{}, fmt.Errorf("%w: %w", ErrProfileRead, err)
	}
	return profile, nil
}

func itemByCode(release catalog.Release, code string) (catalog.Item, bool) {
	for _, item := range release.Manifest().Items {
		if item.Code == code {
			return item, true
		}
	}
	return catalog.Item{}, false
}

func characterByCode(release catalog.Release, code string) (catalog.Character, bool) {
	for _, character := range release.Manifest().Characters {
		if character.Code == code {
			return character, true
		}
	}
	return catalog.Character{}, false
}

func offerByCode(release catalog.Release, code string) (catalog.Offer, bool) {
	for _, offer := range release.Manifest().Offers {
		if offer.Code == code {
			return offer, true
		}
	}
	return catalog.Offer{}, false
}

func colorByCode(release catalog.Release, code string) (catalog.Color, bool) {
	for _, color := range release.Manifest().Colors {
		if color.Code == code {
			return color, true
		}
	}
	return catalog.Color{}, false
}

func purchasePrice(value *int64) (int64, bool) {
	if value == nil {
		return 0, false
	}
	return *value, true
}

func priceHash(value int64) string { return strconv.FormatInt(value, 10) }

func requestHash(values ...string) []byte {
	hash := sha256.New()
	for _, value := range values {
		_, _ = hash.Write([]byte(value))
		_, _ = hash.Write([]byte{0})
	}
	return hash.Sum(nil)
}
