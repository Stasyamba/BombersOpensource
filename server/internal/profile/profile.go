// Package profile defines the durable profile state shared by profile storage
// and its callers.
package profile

import (
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	domainenergy "github.com/Stasyamba/BombersOpensource/server/internal/energy"
	"github.com/Stasyamba/BombersOpensource/server/internal/identity/nickname"
)

// CreateInput is a validated, trusted request to create or find one profile.
// Nickname must come from nickname.Normalize and Starter from an immutable
// accepted catalog release. The acquisition operation is supplied separately
// by the D03 transaction owner.
type CreateInput struct {
	ProfileID       string
	Nickname        nickname.Normalized
	Starter         catalog.StarterProfile
	Now             time.Time
	IsBot           bool
	BotSlot         int
	BotStarterColor string
}

// Snapshot is the complete durable profile state needed by later session and
// preparation code. All counters use int64 so values are never rounded at the
// storage boundary.
type Snapshot struct {
	SelectedItemCode         string
	ShopIntroState           ShopStage
	ShopOfferState           ShopStage
	ShopIntroEligible        bool
	ControlsIntroAck         *time.Time
	ID                       string
	Nickname                 nickname.Normalized
	SelectedCharacterCode    string
	Experience               int64
	Level                    int16
	Version                  int64
	Wallets                  Wallets
	Energy                   Energy
	OwnedCharacters          []string
	CharacterColors          []CharacterColor
	OwnedItems               []OwnedItem
	QuickMatchesCompleted    int64
	QuickMatchCrystalAwarded bool
	CreatedAt                time.Time
	UpdatedAt                time.Time
	IsBot                    bool
	BotSlot                  *int32
}

// Wallets contains the durable balances supported by the first PvP catalog.
type Wallets struct {
	Gold    int64
	Crystal int64
	Premium int64 // archived content-01 snapshots only; not exposed by the active API
}

type CharacterColor struct {
	CharacterCode string
	ColorCode     string
}

func (snapshot Snapshot) ColorFor(characterCode string) string {
	for _, color := range snapshot.CharacterColors {
		if color.CharacterCode == characterCode && color.ColorCode != "" {
			return color.ColorCode
		}
	}
	return "default"
}

// Energy is the persistent energy state. RegenAnchorAt is nil at full energy.
type Energy struct {
	Units         int64
	ReservedUses  int32
	RegenAnchorAt *time.Time
}

// Materialize projects recovered energy without writing to the profile.
func (e Energy) Materialize(at time.Time) (domainenergy.State, error) {
	return domainenergy.Materialize(domainenergy.State{
		Units: e.Units, ReservedUnits: int(e.ReservedUses), RegenAnchorAt: e.RegenAnchorAt,
	}, at)
}

// HasEntryEnergy checks the available balance for admission. Preparation
// remains responsible for creating a reservation against the locked profile.
func (e Energy) HasEntryEnergy(at time.Time) bool {
	state, err := e.Materialize(at)
	return err == nil && state.AvailableUnits() >= domainenergy.EntryCost
}

// OwnedItem is the permanent number of uses granted to every new match. It
// is deliberately distinct from a mutable match-local use counter.
type OwnedItem struct {
	Code      string
	OwnedUses int64
}
