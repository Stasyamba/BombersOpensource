// Package catalog defines the F04 content-release boundary.
package catalog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"strings"
	"unicode/utf8"
)

// ValidationCode identifies the data rule rejected by a release loader.
type ValidationCode string

const (
	InvalidDimensions ValidationCode = "invalid_dimensions"
	DuplicateCode     ValidationCode = "duplicate_code"
	InvalidReference  ValidationCode = "invalid_reference"
	InvalidSpawn      ValidationCode = "invalid_spawn"
	InvalidBonusQuota ValidationCode = "invalid_bonus_quota"
)

// FirstReleasePath is the fixed path of the self-contained first content
// release inside the application-supplied distribution filesystem.
const FirstReleasePath = "content/releases/content-05.json"

// ValidationError reports an invalid content-release field without exposing
// loader implementation details.
type ValidationError struct {
	Code  ValidationCode
	Field string
}

func (error ValidationError) Error() string {
	return string(error.Code) + ": " + error.Field
}

// Release is one immutable version of catalog and arena data.
type Release struct {
	id                  string
	operationContractID string
	manifest            Manifest
	maps                map[string]Arena
	mapOrder            []string
}

// Manifest is the public catalogue visible before a match starts.
type Manifest struct {
	Location   Location       `json:"location"`
	Locations  []Location     `json:"locations,omitempty"`
	Characters []Character    `json:"characters"`
	Items      []Item         `json:"items"`
	Colors     []Color        `json:"colors"`
	Offers     []Offer        `json:"offers"`
	Starter    StarterProfile `json:"starter_profile"`
	Levels     []Level        `json:"levels"`
	Rewards    MatchRewards   `json:"match_rewards"`
	Economy    EconomyRules   `json:"economy"`
}

type EconomyRules struct {
	SurvivalGoldIntervalSeconds int  `json:"survival_gold_interval_seconds"`
	QuickRewardMatches          int  `json:"quick_reward_matches"`
	QuickRewardCrystals         int  `json:"quick_reward_crystals"`
	SurvivalGoldCarryEnabled    bool `json:"survival_gold_carry_enabled,omitempty"`
}

// Location identifies a selectable group of arenas.
type Location struct {
	Code          string `json:"code"`
	Name          string `json:"name"`
	RequiredLevel int    `json:"required_level,omitempty"`
}

// Character is a selectable hero. Health, bomb capacity, and range use whole
// game units; speed uses thousandths of a cell per second.
type Character struct {
	Code                     string `json:"code"`
	Name                     string `json:"name"`
	MaxHealth                int    `json:"max_health"`
	BaseBombCapacity         int    `json:"base_bomb_capacity"`
	BaseBombRangeCells       int    `json:"base_bomb_range_cells"`
	SpeedMilliCellsPerSecond int    `json:"speed_milli_cells_per_second"`
	PriceGold                int    `json:"price_gold"`
	RequiredLevel            int    `json:"required_level"`
	StarterOwned             bool   `json:"starter_owned"`
}

// Item defines a persistent per-match-use item. The named *Seconds fields are
// restricted to whole-second effects; EffectDurationMicroseconds preserves any
// fractional duration without rounding.
type Item struct {
	Code                       string `json:"code"`
	Name                       string `json:"name"`
	PriceGold                  int    `json:"price_gold"`
	SecondUsePriceGold         int    `json:"second_use_price_gold,omitempty"`
	PriceMultiplier            int    `json:"price_multiplier,omitempty"`
	PriceIncreaseGold          int    `json:"price_increase_gold,omitempty"`
	MaxUsesPerMatch            int    `json:"max_uses_per_match"`
	RequiredLevel              int    `json:"required_level"`
	EffectDurationSeconds      int    `json:"effect_duration_seconds,omitempty"`
	EffectDurationMicroseconds int64  `json:"effect_duration_microseconds,omitempty"`
	GrowthSeconds              int    `json:"growth_seconds,omitempty"`
	ExistenceSeconds           int    `json:"existence_seconds,omitempty"`
	DissipationSeconds         int    `json:"dissipation_seconds,omitempty"`
}

// Color is a cosmetic variant available for every owned character.
type Color struct {
	Code         string `json:"code"`
	Name         string `json:"name"`
	PriceCrystal int    `json:"price_crystal"`
}

// Offer buys the stated resource amount with crystals.
type Offer struct {
	Code            string `json:"code"`
	CrystalPrice    int    `json:"crystal_price,omitempty"`
	PremiumPrice    int    `json:"premium_price,omitempty"`
	GrantedCurrency string `json:"granted_currency"`
	GrantedAmount   int    `json:"granted_amount"`
}

// StarterProfile describes values assigned once when a profile is created.
type StarterProfile struct {
	Experience          int      `json:"experience"`
	Level               int      `json:"level"`
	Gold                int      `json:"gold"`
	Crystals            int      `json:"crystals"`
	Adamant             int      `json:"adamant,omitempty"`
	Antimatter          int      `json:"antimatter,omitempty"`
	Premium             int      `json:"premium,omitempty"`
	Energy              int      `json:"energy"`
	OwnedCharacterCodes []string `json:"owned_character_codes"`
	SelectedCharacter   string   `json:"selected_character"`
	AdditionalUses      int      `json:"additional_uses"`
}

// Level uses cumulative experience and grants a minimum energy value once.
type Level struct {
	Number        int `json:"number"`
	RequiredXP    int `json:"required_xp"`
	RewardGold    int `json:"reward_gold"`
	MinimumEnergy int `json:"minimum_energy"`
}

// MatchRewards assigns experience after a completed match. All values are
// whole XP units; a tied group takes the lowest matching place value.
type MatchRewards struct {
	Winner                  int `json:"winner"`
	Second                  int `json:"second"`
	Third                   int `json:"third"`
	Fourth                  int `json:"fourth"`
	TechnicalDefeat         int `json:"technical_defeat"`
	SimultaneousFinalDefeat int `json:"simultaneous_final_defeat"`
}

// Arena geometry uses cells. Rows are top-to-bottom and each Cell is a zero-based
// (column,row) coordinate.
type Arena struct {
	Code              string      `json:"code"`
	LocationCode      string      `json:"location_code"`
	Width             int         `json:"width"`
	Height            int         `json:"height"`
	Rows              []string    `json:"rows"`
	Spawns            []Cell      `json:"spawns"`
	HiddenBonusQuotas BonusQuotas `json:"hidden_bonus_quotas"`
}

// Cell is a zero-based arena coordinate measured in cells.
type Cell struct {
	Column int `json:"column"`
	Row    int `json:"row"`
}

// BonusQuotas counts hidden bonuses per arena; each occupies one crate.
type BonusQuotas struct {
	Capacity int `json:"capacity"`
	Power    int `json:"power"`
	Speed    int `json:"speed"`
	Heal     int `json:"heal"`
	Gold     int `json:"gold"`
}

// LoadRelease decodes and validates one complete release before returning an
// immutable snapshot. No partially validated release is ever observable.
func LoadRelease(data []byte) (Release, error) {
	var document releaseDocument
	// json.Unmarshal deliberately runs first so malformed input retains the
	// standard *json.SyntaxError contract.
	if err := json.Unmarshal(data, &document); err != nil {
		return Release{}, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&document); err != nil {
		return Release{}, err
	}
	if err := validateRelease(document); err != nil {
		return Release{}, err
	}

	maps := make(map[string]Arena, len(document.Maps))
	mapOrder := make([]string, 0, len(document.Maps))
	for _, arena := range document.Maps {
		maps[arena.Code] = cloneArena(arena)
		mapOrder = append(mapOrder, arena.Code)
	}
	if len(document.Locations) != 0 {
		document.Location = document.Locations[0]
	}
	return Release{
		id:                  document.ID,
		operationContractID: document.OperationContractID,
		manifest:            cloneManifest(document.Manifest),
		maps:                maps,
		mapOrder:            mapOrder,
	}, nil
}

// LoadFirstRelease reads FirstReleasePath from fsys and delegates the bytes to
// LoadRelease. Callers supply a distribution or packaged filesystem, so this
// function has no dependency on the current directory or source checkout.
func LoadFirstRelease(fsys fs.FS) (Release, error) {
	contents, err := fs.ReadFile(fsys, FirstReleasePath)
	if err != nil {
		return Release{}, err
	}
	return LoadRelease(contents)
}

// ID returns the immutable release identifier.
func (release Release) ID() string { return release.id }

// OperationContractID keeps the durable purchase/selection request hash stable
// across releases that preserve those quoted contracts. Older releases used
// their own ID in hashes.
func (release Release) OperationContractID() string {
	if release.operationContractID != "" {
		return release.operationContractID
	}
	return release.id
}

// Manifest returns an independent copy of the public catalogue data.
func (release Release) Manifest() Manifest { return cloneManifest(release.manifest) }

// Map returns an independent copy of the named arena.
func (release Release) Map(code string) (Arena, bool) {
	arena, ok := release.maps[code]
	if !ok {
		return Arena{}, false
	}
	return cloneArena(arena), true
}

// Locations returns the declared selection order, including the singular
// location of older releases.
func (release Release) Locations() []Location {
	if len(release.manifest.Locations) != 0 {
		locations := append([]Location(nil), release.manifest.Locations...)
		for index := range locations {
			if locations[index].RequiredLevel == 0 {
				locations[index].RequiredLevel = 1
			}
		}
		return locations
	}
	if release.manifest.Location.Code == "" {
		return nil
	}
	location := release.manifest.Location
	if location.RequiredLevel == 0 {
		location.RequiredLevel = 1
	}
	return []Location{location}
}

func (release Release) Location(code string) (Location, bool) {
	for _, location := range release.Locations() {
		if location.Code == code {
			return location, true
		}
	}
	return Location{}, false
}

// Maps preserves release order so a room's default arena is deterministic.
func (release Release) Maps() []Arena {
	result := make([]Arena, 0, len(release.mapOrder))
	for _, code := range release.mapOrder {
		result = append(result, cloneArena(release.maps[code]))
	}
	return result
}

func (release Release) MapsForLocation(locationCode string) []Arena {
	result := make([]Arena, 0)
	for _, code := range release.mapOrder {
		arena := release.maps[code]
		if arena.LocationCode == locationCode {
			result = append(result, cloneArena(arena))
		}
	}
	return result
}

func (release Release) DefaultArena(locationCode string) (Arena, bool) {
	for _, code := range release.mapOrder {
		arena := release.maps[code]
		if arena.LocationCode == locationCode {
			return cloneArena(arena), true
		}
	}
	return Arena{}, false
}

type releaseDocument struct {
	ID                  string `json:"id"`
	OperationContractID string `json:"operation_contract_id,omitempty"`
	Manifest
	Maps       []Arena    `json:"maps"`
	Provenance provenance `json:"provenance"`
}

// provenance is recorded in the published bundle so conversion of historical
// geometry remains auditable without coupling the loader to a source checkout.
type provenance struct {
	SourceRepository string          `json:"source_repository,omitempty"`
	SourceCommit     string          `json:"source_commit,omitempty"`
	Maps             []mapProvenance `json:"maps"`
}

type mapProvenance struct {
	Code             string `json:"code"`
	Source           string `json:"source"`
	SHA256           string `json:"sha256"`
	Origin           string `json:"origin,omitempty"`
	SourceRepository string `json:"source_repository,omitempty"`
	SourceCommit     string `json:"source_commit,omitempty"`
	HashScope        string `json:"hash_scope,omitempty"`
}

func validateRelease(document releaseDocument) error {
	if document.ID == "" {
		return validationError(InvalidReference, "id")
	}
	if len(document.Locations) != 0 && document.Location.Code != "" {
		return validationError(InvalidReference, "locations")
	}
	locations := document.Locations
	if len(locations) == 0 {
		locations = []Location{document.Location}
	}
	if len(locations) == 0 {
		return validationError(InvalidReference, "locations")
	}
	if len(document.Characters) == 0 {
		return validationError(InvalidReference, "characters")
	}
	if len(document.Items) == 0 {
		return validationError(InvalidReference, "items")
	}
	if len(document.Offers) == 0 {
		return validationError(InvalidReference, "offers")
	}

	codes := make(map[string]struct{})
	locationCodes := make(map[string]int, len(locations))
	for index, location := range locations {
		field := fmt.Sprintf("locations[%d]", index)
		if len(document.Locations) == 0 {
			field = "location"
		}
		if location.Code == "" || location.Name == "" || location.RequiredLevel < 0 || location.RequiredLevel > 10 || (location.RequiredLevel == 0 && document.ID != "content-01" && document.ID != "content-02") {
			return validationError(InvalidReference, field)
		}
		if err := addCode(codes, location.Code, field+".code"); err != nil {
			return err
		}
		locationCodes[location.Code] = 0
	}
	characters := make(map[string]struct{}, len(document.Characters))
	for index, character := range document.Characters {
		field := fmt.Sprintf("characters[%d]", index)
		if err := validateCharacter(character, field); err != nil {
			return err
		}
		if err := addCode(codes, character.Code, field+".code"); err != nil {
			return err
		}
		characters[character.Code] = struct{}{}
	}
	for index, item := range document.Items {
		field := fmt.Sprintf("items[%d]", index)
		if err := validateItem(item, field); err != nil {
			return err
		}
		if document.ID == "content-05" && item.SecondUsePriceGold <= 0 {
			return validationError(InvalidReference, field+".second_use_price_gold")
		}
		if err := addCode(codes, item.Code, field+".code"); err != nil {
			return err
		}
	}
	if len(document.Colors) == 0 && document.ID != "content-01" {
		return validationError(InvalidReference, "colors")
	}
	for index, color := range document.Colors {
		field := fmt.Sprintf("colors[%d]", index)
		if color.Code == "" || color.Name == "" || color.PriceCrystal != 1 {
			return validationError(InvalidReference, field)
		}
		if err := addCode(codes, color.Code, field+".code"); err != nil {
			return err
		}
	}
	for index, offer := range document.Offers {
		field := fmt.Sprintf("offers[%d]", index)
		if err := validateOffer(offer, field); err != nil {
			return err
		}
		if err := addCode(codes, offer.Code, field+".code"); err != nil {
			return err
		}
	}
	if err := validateStarter(document.Starter, characters); err != nil {
		return err
	}
	if err := validateLevels(document.Levels); err != nil {
		return err
	}
	if err := validateRewards(document.Rewards); err != nil {
		return err
	}
	if document.ID != "content-01" && (document.Economy.SurvivalGoldIntervalSeconds <= 0 || document.Economy.QuickRewardMatches <= 0 || document.Economy.QuickRewardCrystals <= 0) {
		return validationError(InvalidReference, "economy")
	}

	mapCodes := make(map[string]struct{}, len(document.Maps))
	for index, arena := range document.Maps {
		if err := validateArena(arena, index, locationCodes); err != nil {
			return err
		}
		locationCodes[arena.LocationCode]++
		if _, exists := mapCodes[arena.Code]; exists {
			return validationError(DuplicateCode, fmt.Sprintf("maps[%d].code", index))
		}
		mapCodes[arena.Code] = struct{}{}
		if err := addCode(codes, arena.Code, fmt.Sprintf("maps[%d].code", index)); err != nil {
			return err
		}
	}
	if len(document.Maps) == 0 {
		return validationError(InvalidReference, "maps")
	}
	for code, count := range locationCodes {
		if count == 0 {
			return validationError(InvalidReference, "locations."+code+".maps")
		}
	}
	return validateProvenance(document.Provenance, mapCodes)
}

func validateCharacter(character Character, field string) error {
	if character.Code == "" || character.Name == "" || character.MaxHealth <= 0 ||
		character.BaseBombCapacity <= 0 || character.BaseBombRangeCells <= 0 ||
		character.SpeedMilliCellsPerSecond <= 0 || character.PriceGold < 0 || character.RequiredLevel <= 0 {
		return validationError(InvalidReference, field)
	}
	return nil
}

func validateItem(item Item, field string) error {
	if item.Code == "" || item.Name == "" || item.PriceGold < 0 || item.SecondUsePriceGold < 0 || (item.PriceMultiplier < 2 && item.PriceIncreaseGold <= 0) ||
		item.MaxUsesPerMatch <= 0 || item.RequiredLevel <= 0 || item.EffectDurationSeconds < 0 ||
		item.EffectDurationMicroseconds < 0 || item.GrowthSeconds < 0 || item.ExistenceSeconds < 0 || item.DissipationSeconds < 0 {
		return validationError(InvalidReference, field)
	}
	return nil
}

// ItemUsesPerTier expands purchased tiers when a match loadout is built.
func ItemUsesPerTier(code string) int {
	if code == "mine" {
		return 3
	}
	return 1
}

// ItemPriceGold quotes the next permanent tier without truncating or
// changing historical releases that omit the introductory second-tier price.
func ItemPriceGold(item Item, ownedUses int64) (int64, bool) {
	if ownedUses < 0 || ownedUses >= int64(item.MaxUsesPerMatch) || item.PriceGold < 0 || item.PriceMultiplier < 2 || item.SecondUsePriceGold < 0 {
		return 0, false
	}
	if ownedUses == 0 {
		return int64(item.PriceGold), true
	}
	price := int64(item.SecondUsePriceGold)
	if price == 0 {
		if int64(item.PriceGold) > math.MaxInt64/int64(item.PriceMultiplier) {
			return 0, false
		}
		price = int64(item.PriceGold) * int64(item.PriceMultiplier)
	}
	for use := int64(1); use < ownedUses; use++ {
		if price > math.MaxInt64/int64(item.PriceMultiplier) {
			return 0, false
		}
		price *= int64(item.PriceMultiplier)
	}
	return price, true
}

func validateOffer(offer Offer, field string) error {
	if offer.Code == "" || (offer.CrystalPrice <= 0 && offer.PremiumPrice <= 0) || offer.GrantedCurrency == "" || offer.GrantedAmount <= 0 {
		return validationError(InvalidReference, field)
	}
	return nil
}

func validateStarter(starter StarterProfile, characters map[string]struct{}) error {
	if starter.Experience < 0 || starter.Level <= 0 || starter.Gold < 0 || starter.Crystals < 0 ||
		starter.Adamant < 0 || starter.Antimatter < 0 || starter.Premium < 0 || starter.Energy < 0 || starter.AdditionalUses < 0 {
		return validationError(InvalidReference, "starter_profile")
	}
	if _, ok := characters[starter.SelectedCharacter]; !ok {
		return validationError(InvalidReference, "starter_profile.selected_character")
	}
	owned := make(map[string]struct{}, len(starter.OwnedCharacterCodes))
	for index, code := range starter.OwnedCharacterCodes {
		if _, ok := characters[code]; !ok {
			return validationError(InvalidReference, fmt.Sprintf("starter_profile.owned_character_codes[%d]", index))
		}
		if _, exists := owned[code]; exists {
			return validationError(DuplicateCode, fmt.Sprintf("starter_profile.owned_character_codes[%d]", index))
		}
		owned[code] = struct{}{}
	}
	if _, ok := owned[starter.SelectedCharacter]; !ok {
		return validationError(InvalidReference, "starter_profile.selected_character")
	}
	return nil
}

func validateLevels(levels []Level) error {
	if len(levels) == 0 {
		return validationError(InvalidReference, "levels")
	}
	lastXP := -1
	for index, level := range levels {
		if level.Number != index+1 || level.RequiredXP < 0 || level.RequiredXP <= lastXP || level.RewardGold < 0 || level.MinimumEnergy < 0 {
			return validationError(InvalidReference, fmt.Sprintf("levels[%d]", index))
		}
		lastXP = level.RequiredXP
	}
	return nil
}

func validateRewards(rewards MatchRewards) error {
	if rewards.Winner < 0 || rewards.Second < 0 || rewards.Third < 0 || rewards.Fourth < 0 ||
		rewards.TechnicalDefeat < 0 || rewards.SimultaneousFinalDefeat < 0 {
		return validationError(InvalidReference, "match_rewards")
	}
	return nil
}

func validateArena(arena Arena, index int, locationCodes map[string]int) error {
	path := fmt.Sprintf("maps[%d]", index)
	if arena.Code == "" {
		return validationError(InvalidReference, path+".code")
	}
	if _, ok := locationCodes[arena.LocationCode]; !ok {
		return validationError(InvalidReference, path+".location_code")
	}
	if arena.Width != 17 {
		return validationError(InvalidDimensions, path+".width")
	}
	if arena.Height != 11 {
		return validationError(InvalidDimensions, path+".height")
	}
	if len(arena.Rows) != arena.Height {
		return validationError(InvalidDimensions, path+".rows")
	}
	crates := 0
	for rowIndex, row := range arena.Rows {
		if utf8.RuneCountInString(row) != arena.Width || !validRow(row) {
			return validationError(InvalidDimensions, fmt.Sprintf("%s.rows[%d]", path, rowIndex))
		}
		crates += strings.Count(row, "+")
	}
	if len(arena.Spawns) != 4 {
		return validationError(InvalidSpawn, path+".spawns")
	}
	seen := make(map[Cell]struct{}, len(arena.Spawns))
	for spawnIndex, spawn := range arena.Spawns {
		field := fmt.Sprintf("%s.spawns[%d]", path, spawnIndex)
		if spawn.Column < 0 || spawn.Column >= arena.Width || spawn.Row < 0 || spawn.Row >= arena.Height {
			return validationError(InvalidSpawn, field)
		}
		if _, exists := seen[spawn]; exists {
			return validationError(InvalidSpawn, field)
		}
		seen[spawn] = struct{}{}
		if arena.Rows[spawn.Row][spawn.Column] != '.' {
			return validationError(InvalidSpawn, field)
		}
	}
	return validateBonusQuotas(arena.HiddenBonusQuotas, crates, path+".hidden_bonus_quotas")
}

func validRow(row string) bool {
	for _, cell := range row {
		if cell != '.' && cell != '#' && cell != '+' {
			return false
		}
	}
	return true
}

func validateBonusQuotas(quotas BonusQuotas, crates int, path string) error {
	entries := []struct {
		name  string
		value int
	}{
		{"capacity", quotas.Capacity}, {"power", quotas.Power}, {"speed", quotas.Speed},
		{"heal", quotas.Heal}, {"gold", quotas.Gold},
	}
	total := 0
	for _, entry := range entries {
		if entry.value < 0 || total+entry.value > crates {
			return validationError(InvalidBonusQuota, path+"."+entry.name)
		}
		total += entry.value
	}
	return nil
}

func validateProvenance(provenance provenance, maps map[string]struct{}) error {
	legacy := provenance.SourceRepository != "" && provenance.SourceCommit != ""
	if (provenance.SourceRepository == "") != (provenance.SourceCommit == "") || len(provenance.Maps) != len(maps) {
		return validationError(InvalidReference, "provenance")
	}
	seen := make(map[string]struct{}, len(provenance.Maps))
	for index, mapInfo := range provenance.Maps {
		if _, ok := maps[mapInfo.Code]; !ok || mapInfo.Source == "" || len(mapInfo.SHA256) != 64 {
			return validationError(InvalidReference, fmt.Sprintf("provenance.maps[%d]", index))
		}
		if mapInfo.Origin == "" {
			if !legacy {
				return validationError(InvalidReference, fmt.Sprintf("provenance.maps[%d].origin", index))
			}
		} else {
			if mapInfo.SourceRepository == "" || mapInfo.HashScope == "" ||
				(mapInfo.Origin != "reference" && mapInfo.Origin != "authored") ||
				(mapInfo.Origin == "reference" && mapInfo.SourceCommit == "") ||
				(mapInfo.Origin == "authored" && mapInfo.SourceCommit != "") {
				return validationError(InvalidReference, fmt.Sprintf("provenance.maps[%d].origin", index))
			}
		}
		if _, exists := seen[mapInfo.Code]; exists {
			return validationError(DuplicateCode, fmt.Sprintf("provenance.maps[%d].code", index))
		}
		seen[mapInfo.Code] = struct{}{}
	}
	return nil
}

func addCode(codes map[string]struct{}, code, field string) error {
	if code == "" {
		return validationError(InvalidReference, field)
	}
	if _, exists := codes[code]; exists {
		return validationError(DuplicateCode, field)
	}
	codes[code] = struct{}{}
	return nil
}

func validationError(code ValidationCode, field string) error {
	return &ValidationError{Code: code, Field: field}
}

func cloneManifest(manifest Manifest) Manifest {
	copy := manifest
	copy.Characters = append([]Character(nil), manifest.Characters...)
	copy.Items = append([]Item(nil), manifest.Items...)
	copy.Locations = append([]Location(nil), manifest.Locations...)
	copy.Colors = append([]Color(nil), manifest.Colors...)
	copy.Offers = append([]Offer(nil), manifest.Offers...)
	copy.Levels = append([]Level(nil), manifest.Levels...)
	copy.Starter.OwnedCharacterCodes = append([]string(nil), manifest.Starter.OwnedCharacterCodes...)
	return copy
}

func cloneArena(arena Arena) Arena {
	copy := arena
	copy.Rows = append([]string(nil), arena.Rows...)
	copy.Spawns = append([]Cell(nil), arena.Spawns...)
	return copy
}
