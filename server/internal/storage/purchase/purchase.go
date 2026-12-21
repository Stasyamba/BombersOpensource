// Package purchase applies catalog-backed profile purchases through D03.
package purchase

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	domainenergy "github.com/Stasyamba/BombersOpensource/server/internal/energy"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	"github.com/jackc/pgx/v5"
)

var (
	ErrInsufficientFunds = errors.New("purchase has insufficient funds")
	ErrLevelRequired     = errors.New("purchase requires a higher level")
	ErrLimitReached      = errors.New("purchase limit reached")
	ErrAlreadyOwned      = errors.New("purchase is already owned")
	ErrNotOwned          = errors.New("character is not owned")
	ErrPriceChanged      = errors.New("purchase price changed")
	ErrInvalidInput      = errors.New("purchase input is invalid")
)

// Store is a D03 consumer. It never opens another transaction or implements
// its own idempotency ledger.
type Store struct{ operations *operation.Store }

func New(operations *operation.Store) *Store { return &Store{operations: operations} }

type ItemInput struct {
	Operation                                                                      operation.EffectInput
	ProfileID                                                                      string
	Code                                                                           string
	PriceGold, SecondUsePriceGold, PriceMultiplier, MaxUsesPerMatch, RequiredLevel int
	ExpectedPriceGold                                                              int64
}

type CharacterInput struct {
	Operation                operation.EffectInput
	ProfileID                string
	Code                     string
	PriceGold, RequiredLevel int
	ExpectedPriceGold        int64
}

type OfferInput struct {
	Operation                   operation.EffectInput
	ProfileID                   string
	Code                        string
	CrystalPrice, GrantedAmount int
	GrantedCurrency             string
	ExpectedCrystalPrice        int64
}

type ColorInput struct {
	Operation            operation.EffectInput
	ProfileID            string
	CharacterCode        string
	ColorCode            string
	ExpectedPriceCrystal int64
}

type SelectCharacterInput struct {
	Operation operation.EffectInput
	ProfileID string
	Code      string
}

// Receipt is the durable D03 receipt together with the accepted server-side
// decision. A replay returns the original decision unchanged.
type Receipt struct {
	Kind      string
	Code      string
	NoOp      bool
	Operation operation.EffectReceipt
}

func (s *Store) BuyItem(ctx context.Context, input ItemInput) (Receipt, error) {
	if s == nil || s.operations == nil || !validItem(input) {
		return Receipt{}, ErrInvalidInput
	}
	return s.execute(ctx, input.Operation, itemEffect{input})
}

func (s *Store) BuyCharacter(ctx context.Context, input CharacterInput) (Receipt, error) {
	if s == nil || s.operations == nil || !validCharacter(input) {
		return Receipt{}, ErrInvalidInput
	}
	return s.execute(ctx, input.Operation, characterEffect{input})
}

func (s *Store) BuyOffer(ctx context.Context, input OfferInput) (Receipt, error) {
	if s == nil || s.operations == nil || !validOffer(input) {
		return Receipt{}, ErrInvalidInput
	}
	return s.execute(ctx, input.Operation, offerEffect{input})
}

func (s *Store) BuyColor(ctx context.Context, input ColorInput) (Receipt, error) {
	if s == nil || s.operations == nil || !validColor(input) {
		return Receipt{}, ErrInvalidInput
	}
	return s.execute(ctx, input.Operation, colorEffect{input})
}

func (s *Store) SelectCharacter(ctx context.Context, input SelectCharacterInput) (Receipt, error) {
	if s == nil || s.operations == nil || !validSelection(input) {
		return Receipt{}, ErrInvalidInput
	}
	return s.execute(ctx, input.Operation, selectionEffect{input})
}

func (s *Store) execute(ctx context.Context, input operation.EffectInput, effect operation.Effect) (Receipt, error) {
	receipt, err := s.operations.ExecuteEffect(ctx, input, effect)
	if err != nil {
		return Receipt{}, err
	}
	var outcome outcome
	if err := json.Unmarshal(receipt.Outcome, &outcome); err != nil {
		return Receipt{}, fmt.Errorf("decode purchase receipt: %w", err)
	}
	if outcome.Kind == "" || outcome.Code == "" {
		return Receipt{}, operation.ErrInvalidEffect
	}
	return Receipt{Kind: outcome.Kind, Code: outcome.Code, NoOp: outcome.NoOp, Operation: receipt}, nil
}

type outcome struct {
	Kind string `json:"kind"`
	Code string `json:"code"`
	NoOp bool   `json:"noop,omitempty"`
}

func effectResult(ctx context.Context, tx pgx.Tx, e operation.EffectContext, profileID, kind, code string, write func(int64) error) (operation.EffectResult, error) {
	var version int64
	if err := tx.QueryRow(ctx, "SELECT version FROM profiles WHERE id=$1", profileID).Scan(&version); err != nil {
		return operation.EffectResult{}, fmt.Errorf("read locked profile version: %w", err)
	}
	if err := write(version); err != nil {
		return operation.EffectResult{}, err
	}
	out, err := json.Marshal(outcome{Kind: kind, Code: code})
	if err != nil {
		return operation.EffectResult{}, fmt.Errorf("encode purchase outcome: %w", err)
	}
	payload, err := json.Marshal(outcome{Kind: kind, Code: code})
	if err != nil {
		return operation.EffectResult{}, fmt.Errorf("encode purchase outbox: %w", err)
	}
	return operation.EffectResult{Outcome: out, VersionWrites: []operation.VersionWrite{{ProfileID: profileID, ExpectedVersion: version, Version: version + 1}}, Outbox: []operation.OutboxDescriptor{{ProfileID: profileID, ProfileVersion: version + 1, Type: "profile.purchase.applied", Payload: payload}}}, nil
}

type itemEffect struct{ input ItemInput }

func (e itemEffect) Apply(ctx context.Context, tx pgx.Tx, effect operation.EffectContext) (operation.EffectResult, error) {
	return effectResult(ctx, tx, effect, e.input.ProfileID, "item", e.input.Code, func(_ int64) error {
		if err := requireLevel(ctx, tx, e.input.ProfileID, e.input.RequiredLevel); err != nil {
			return err
		}
		uses, err := itemUses(ctx, tx, e.input.ProfileID, e.input.Code)
		if err != nil {
			return err
		}
		if uses >= int64(e.input.MaxUsesPerMatch) {
			return ErrLimitReached
		}
		price, valid := catalog.ItemPriceGold(catalog.Item{PriceGold: e.input.PriceGold, SecondUsePriceGold: e.input.SecondUsePriceGold, PriceMultiplier: e.input.PriceMultiplier, MaxUsesPerMatch: e.input.MaxUsesPerMatch}, uses)
		if !valid {
			return ErrInvalidInput
		}
		if e.input.ExpectedPriceGold != price {
			return ErrPriceChanged
		}
		if err := debit(ctx, tx, effect, e.input.ProfileID, "gold", price, "catalog_item_purchase"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO profile_items(profile_id,item_code,owned_uses) VALUES($1,$2,1)
			ON CONFLICT(profile_id,item_code) DO UPDATE SET owned_uses=profile_items.owned_uses+1`, e.input.ProfileID, e.input.Code); err != nil {
			return fmt.Errorf("increase owned item uses: %w", err)
		}
		return nil
	})
}

type characterEffect struct{ input CharacterInput }

func (e characterEffect) Apply(ctx context.Context, tx pgx.Tx, effect operation.EffectContext) (operation.EffectResult, error) {
	return effectResult(ctx, tx, effect, e.input.ProfileID, "character", e.input.Code, func(_ int64) error {
		if err := requireLevel(ctx, tx, e.input.ProfileID, e.input.RequiredLevel); err != nil {
			return err
		}
		var exists bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM profile_characters WHERE profile_id=$1 AND character_code=$2)", e.input.ProfileID, e.input.Code).Scan(&exists); err != nil {
			return fmt.Errorf("read owned character: %w", err)
		}
		if exists {
			return ErrAlreadyOwned
		}
		if e.input.ExpectedPriceGold != int64(e.input.PriceGold) {
			return ErrPriceChanged
		}
		if err := debit(ctx, tx, effect, e.input.ProfileID, "gold", int64(e.input.PriceGold), "catalog_character_purchase"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO profile_characters(profile_id,character_code,acquired_operation_id,acquired_at) VALUES($1,$2,$3,$4)", e.input.ProfileID, e.input.Code, effect.OperationID, effect.Now); err != nil {
			return fmt.Errorf("grant character: %w", err)
		}
		return nil
	})
}

type offerEffect struct{ input OfferInput }

func (e offerEffect) Apply(ctx context.Context, tx pgx.Tx, effect operation.EffectContext) (operation.EffectResult, error) {
	return effectResult(ctx, tx, effect, e.input.ProfileID, "offer", e.input.Code, func(_ int64) error {
		if e.input.ExpectedCrystalPrice != int64(e.input.CrystalPrice) {
			return ErrPriceChanged
		}
		if err := debit(ctx, tx, effect, e.input.ProfileID, "crystal", int64(e.input.CrystalPrice), "catalog_offer_purchase"); err != nil {
			return err
		}
		if e.input.GrantedCurrency == "energy" {
			return creditEnergy(ctx, tx, effect, e.input.ProfileID, int64(e.input.GrantedAmount))
		}
		return credit(ctx, tx, effect, e.input.ProfileID, e.input.GrantedCurrency, int64(e.input.GrantedAmount), "catalog_offer_grant")
	})
}

type colorEffect struct{ input ColorInput }

func (e colorEffect) Apply(ctx context.Context, tx pgx.Tx, effect operation.EffectContext) (operation.EffectResult, error) {
	var current string
	if err := tx.QueryRow(ctx, "SELECT color_code FROM profile_characters WHERE profile_id=$1 AND character_code=$2", e.input.ProfileID, e.input.CharacterCode).Scan(&current); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return operation.EffectResult{}, ErrNotOwned
		}
		return operation.EffectResult{}, fmt.Errorf("read character color: %w", err)
	}
	if current == e.input.ColorCode {
		out, err := json.Marshal(outcome{Kind: "color", Code: e.input.CharacterCode, NoOp: true})
		if err != nil {
			return operation.EffectResult{}, fmt.Errorf("encode unchanged color: %w", err)
		}
		return operation.EffectResult{Outcome: out, NoOp: true}, nil
	}
	return effectResult(ctx, tx, effect, e.input.ProfileID, "color", e.input.CharacterCode, func(_ int64) error {
		if e.input.ExpectedPriceCrystal != 1 {
			return ErrPriceChanged
		}
		if err := debit(ctx, tx, effect, e.input.ProfileID, "crystal", 1, "catalog_color_purchase"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE profile_characters SET color_code=$1 WHERE profile_id=$2 AND character_code=$3", e.input.ColorCode, e.input.ProfileID, e.input.CharacterCode); err != nil {
			return fmt.Errorf("set character color: %w", err)
		}
		return nil
	})
}

type selectionEffect struct{ input SelectCharacterInput }

func (e selectionEffect) Apply(ctx context.Context, tx pgx.Tx, effect operation.EffectContext) (operation.EffectResult, error) {
	return effectResult(ctx, tx, effect, e.input.ProfileID, "character_selection", e.input.Code, func(_ int64) error {
		var exists bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM profile_characters WHERE profile_id=$1 AND character_code=$2)", e.input.ProfileID, e.input.Code).Scan(&exists); err != nil {
			return fmt.Errorf("read selected character ownership: %w", err)
		}
		if !exists {
			return ErrNotOwned
		}
		if _, err := tx.Exec(ctx, "UPDATE profiles SET selected_character_code=$1,updated_at=$2 WHERE id=$3", e.input.Code, effect.Now, e.input.ProfileID); err != nil {
			return fmt.Errorf("select character: %w", err)
		}
		return nil
	})
}

func requireLevel(ctx context.Context, tx pgx.Tx, profileID string, required int) error {
	var level int
	if err := tx.QueryRow(ctx, "SELECT level FROM profiles WHERE id=$1", profileID).Scan(&level); err != nil {
		return fmt.Errorf("read profile level: %w", err)
	}
	if level < required {
		return ErrLevelRequired
	}
	return nil
}
func itemUses(ctx context.Context, tx pgx.Tx, profileID, code string) (int64, error) {
	var uses int64
	err := tx.QueryRow(ctx, "SELECT owned_uses FROM profile_items WHERE profile_id=$1 AND item_code=$2 FOR UPDATE", profileID, code).Scan(&uses)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("lock item uses: %w", err)
	}
	return uses, nil
}
func debit(ctx context.Context, tx pgx.Tx, effect operation.EffectContext, profileID, currency string, amount int64, reason string) error {
	var balance int64
	err := tx.QueryRow(ctx, "UPDATE wallets SET balance=balance-$1 WHERE profile_id=$2 AND currency=$3 AND balance >= $1 RETURNING balance", amount, profileID, currency).Scan(&balance)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrInsufficientFunds
	}
	if err != nil {
		return fmt.Errorf("debit %s wallet: %w", currency, err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO wallet_entries(operation_id,profile_id,currency,delta,balance_after,reason,created_at) VALUES($1,$2,$3,$4,$5,$6,$7)", effect.OperationID, profileID, currency, -amount, balance, reason, effect.Now); err != nil {
		return fmt.Errorf("journal %s debit: %w", currency, err)
	}
	return nil
}
func credit(ctx context.Context, tx pgx.Tx, effect operation.EffectContext, profileID, currency string, amount int64, reason string) error {
	var balance int64
	if err := tx.QueryRow(ctx, "UPDATE wallets SET balance=balance+$1 WHERE profile_id=$2 AND currency=$3 RETURNING balance", amount, profileID, currency).Scan(&balance); err != nil {
		return fmt.Errorf("credit %s wallet: %w", currency, err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO wallet_entries(operation_id,profile_id,currency,delta,balance_after,reason,created_at) VALUES($1,$2,$3,$4,$5,$6,$7)", effect.OperationID, profileID, currency, amount, balance, reason, effect.Now); err != nil {
		return fmt.Errorf("journal %s credit: %w", currency, err)
	}
	return nil
}
func creditEnergy(ctx context.Context, tx pgx.Tx, effect operation.EffectContext, profileID string, amount int64) error {
	var before domainenergy.State
	if err := tx.QueryRow(ctx, `SELECT units,reserved_units,regen_anchor_at
		FROM profile_energy WHERE profile_id=$1 FOR UPDATE`, profileID).
		Scan(&before.Units, &before.ReservedUnits, &before.RegenAnchorAt); err != nil {
		return fmt.Errorf("lock profile energy: %w", err)
	}
	after, err := domainenergy.Credit(before, effect.Now, amount)
	if err != nil {
		return fmt.Errorf("calculate energy credit: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE profile_energy SET units=$1,regen_anchor_at=$2 WHERE profile_id=$3`,
		after.Units, after.RegenAnchorAt, profileID); err != nil {
		return fmt.Errorf("credit energy: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO energy_entries
		(operation_id,profile_id,units_delta,reserved_delta,units_after,reserved_after,reason,created_at)
		VALUES($1,$2,$3,0,$4,$5,'catalog_offer_grant',$6)`,
		effect.OperationID, profileID, after.Units-before.Units, after.Units, after.ReservedUnits, effect.Now); err != nil {
		return fmt.Errorf("journal energy credit: %w", err)
	}
	return nil
}

func validOperation(input operation.EffectInput, profileID string) bool {
	return profileID != "" && len(input.RequestHash) == 32 && input.RequestProfileID != nil && *input.RequestProfileID == profileID && len(input.ExistingProfiles) == 1 && input.ExistingProfiles[0].ProfileID == profileID
}
func validItem(i ItemInput) bool {
	return validOperation(i.Operation, i.ProfileID) && i.Code != "" && i.PriceGold >= 0 && i.SecondUsePriceGold >= 0 && i.PriceMultiplier >= 2 && i.MaxUsesPerMatch > 0 && i.RequiredLevel > 0 && i.ExpectedPriceGold >= 0
}
func validCharacter(i CharacterInput) bool {
	return validOperation(i.Operation, i.ProfileID) && i.Code != "" && i.PriceGold > 0 && i.RequiredLevel > 0 && i.ExpectedPriceGold >= 0
}
func validOffer(i OfferInput) bool {
	return validOperation(i.Operation, i.ProfileID) && i.Code != "" && i.CrystalPrice > 0 && i.GrantedAmount > 0 && i.ExpectedCrystalPrice >= 0 && (i.GrantedCurrency == "gold" || i.GrantedCurrency == "energy")
}
func validColor(i ColorInput) bool {
	return validOperation(i.Operation, i.ProfileID) && i.CharacterCode != "" && i.ColorCode != "" && i.ExpectedPriceCrystal >= 0
}
func validSelection(i SelectCharacterInput) bool {
	return validOperation(i.Operation, i.ProfileID) && i.Code != ""
}
