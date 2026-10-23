package transport

import (
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	domainenergy "github.com/Stasyamba/BombersOpensource/server/internal/energy"
	domainprofile "github.com/Stasyamba/BombersOpensource/server/internal/profile"
)

const cookieName = "bombers_playable"

type profile struct {
	ProfileID                string                  `json:"profile_id"`
	SelectedItemCode         *string                 `json:"selected_item_code"`
	ShopIntroState           domainprofile.ShopStage `json:"shop_intro_state"`
	ShopOfferState           domainprofile.ShopStage `json:"shop_offer_state"`
	ShopIntroEligible        bool                    `json:"shop_intro_eligible"`
	ControlsIntroAck         *time.Time              `json:"controls_intro_ack"`
	Version                  string                  `json:"version"`
	Nickname                 string                  `json:"nickname"`
	Energy                   int64                   `json:"energy"`
	EnergyRecovery           *energyRecovery         `json:"energy_recovery,omitempty"`
	Ready                    bool                    `json:"ready"`
	Games                    int                     `json:"games"`
	Wins                     int                     `json:"wins"`
	Gold                     int64                   `json:"gold"`
	Experience               int64                   `json:"experience"`
	Level                    int16                   `json:"level"`
	Crystals                 int64                   `json:"crystals"`
	CharacterColors          []characterColorView    `json:"character_colors"`
	QuickMatchesCompleted    int64                   `json:"quick_matches_completed"`
	QuickMatchCrystalAwarded bool                    `json:"quick_match_crystal_awarded"`
	CharacterCode            string                  `json:"character_code"`
	OwnedCharacters          []string                `json:"owned_characters"`
	OwnedItems               []ownedItemView         `json:"owned_items"`
	Progress                 profileProgress         `json:"progress"`
}

type energyRecovery struct {
	FreeCap            int64  `json:"free_cap"`
	ReservedUnits      int32  `json:"reserved_units"`
	AvailableUnits     int64  `json:"available_units"`
	RefillIntervalMS   int64  `json:"refill_interval_ms"`
	NextUnitInMS       *int64 `json:"next_unit_in_ms"`
	EnoughForEntryInMS int64  `json:"enough_for_entry_in_ms"`
}

// profileProgress describes the current, published progression table. It does
// not treat the last listed level as a permanent experience cap.
type profileProgress struct {
	ExperienceToNextLevel int64 `json:"experience_to_next_level"`
	NextLevel             *int  `json:"next_level"`
	MaxListedLevel        int   `json:"max_listed_level"`
}
type ownedItemView struct {
	Code string `json:"code"`
	Uses int64  `json:"uses"`
}
type characterColorView struct {
	CharacterCode string `json:"character_code"`
	ColorCode     string `json:"color_code"`
}

func jsonOut(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func fail(w http.ResponseWriter, status int, message string) {
	jsonOut(w, status, map[string]string{"error": message})
}
func failCode(w http.ResponseWriter, status int, message, code string) {
	jsonOut(w, status, map[string]string{"error": message, "code": code})
}

func profileFromSnapshot(p domainprofile.Snapshot, levels []catalog.Level) profile {
	return profileFromSnapshotAt(p, levels, time.Now())
}

func profileFromSnapshotAt(p domainprofile.Snapshot, levels []catalog.Level, now time.Time) profile {
	items := make([]ownedItemView, len(p.OwnedItems))
	for index, item := range p.OwnedItems {
		items[index] = ownedItemView{Code: item.Code, Uses: item.OwnedUses}
	}
	colors := make([]characterColorView, len(p.CharacterColors))
	for index, color := range p.CharacterColors {
		colors[index] = characterColorView{CharacterCode: color.CharacterCode, ColorCode: color.ColorCode}
	}
	var selectedItem *string
	if p.SelectedItemCode != "" {
		code := p.SelectedItemCode
		selectedItem = &code
	}
	view := profile{SelectedItemCode: selectedItem, ShopIntroState: p.ShopIntroState, ShopOfferState: p.ShopOfferState, ShopIntroEligible: p.ShopIntroEligible, ControlsIntroAck: p.ControlsIntroAck, Version: strconv.FormatInt(p.Version, 10), ProfileID: p.ID, Nickname: p.Nickname.Display, Energy: p.Energy.Units, Gold: p.Wallets.Gold, Experience: p.Experience, Level: p.Level, Crystals: p.Wallets.Crystal, CharacterCode: p.SelectedCharacterCode, CharacterColors: colors, QuickMatchesCompleted: p.QuickMatchesCompleted, QuickMatchCrystalAwarded: p.QuickMatchCrystalAwarded, OwnedCharacters: append([]string(nil), p.OwnedCharacters...), OwnedItems: items, Progress: progressFor(p.Experience, p.Level, levels)}
	if state, err := domainenergy.Materialize(domainenergy.State{Units: p.Energy.Units, ReservedUnits: int(p.Energy.ReservedUses), RegenAnchorAt: p.Energy.RegenAnchorAt}, now); err == nil {
		view.Energy = state.Units
		view.EnergyRecovery = energyRecoveryFromState(state, now)
	}
	return view
}

func energyRecoveryFromState(state domainenergy.State, now time.Time) *energyRecovery {
	available := state.Units - int64(state.ReservedUnits)
	if available < 0 || state.ReservedUnits < 0 {
		return nil
	}
	view := &energyRecovery{FreeCap: domainenergy.FreeCap, ReservedUnits: int32(state.ReservedUnits), AvailableUnits: available, RefillIntervalMS: domainenergy.RegenInterval.Milliseconds()}
	if state.Units >= domainenergy.FreeCap {
		return view
	}
	if state.RegenAnchorAt == nil || state.RegenAnchorAt.After(now) {
		return nil
	}
	next := domainenergy.RegenInterval - now.Sub(*state.RegenAnchorAt)
	if next < 0 {
		return nil
	}
	nextMS := next.Milliseconds()
	view.NextUnitInMS = &nextMS
	if available >= int64(domainenergy.EntryCost) {
		return view
	}
	needed := int64(domainenergy.EntryCost) - available
	view.EnoughForEntryInMS = nextMS + (needed-1)*domainenergy.RegenInterval.Milliseconds()
	return view
}

func progressFor(experience int64, level int16, levels []catalog.Level) profileProgress {
	ordered := append([]catalog.Level(nil), levels...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].Number < ordered[j].Number })
	progress := profileProgress{}
	for _, candidate := range ordered {
		if candidate.Number > progress.MaxListedLevel {
			progress.MaxListedLevel = candidate.Number
		}
		if progress.NextLevel == nil && candidate.Number > int(level) {
			next := candidate.Number
			progress.NextLevel = &next
			remaining := int64(candidate.RequiredXP) - experience
			if remaining > 0 {
				progress.ExperienceToNextLevel = remaining
			}
		}
	}
	return progress
}
