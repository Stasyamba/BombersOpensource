//go:build botresearch

package botbehavior

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"

	"github.com/Stasyamba/BombersOpensource/server/internal/game/rules"
)

const UtilityResearchProtocol = "utility-search-research-v1"
const UtilityResearchSchema = 1

// One detached immutable party; the mutable-field whitelist belongs to schema1
// code, never to user-provided data. Ordinary canonical admission is untouched.
type UtilityResearchRow struct {
	Name       string            `json:"name"`
	Definition UtilityDefinition `json:"definition"`
	UtilityID  string            `json:"utility_id"`
}
type UtilityResearchTable struct {
	SchemaVersion int                  `json:"schema_version"`
	Protocol      string               `json:"protocol"`
	PartyID       string               `json:"party_id"`
	Basic         UtilityResearchRow   `json:"basic"`
	Rows          []UtilityResearchRow `json:"rows"`
	TableHash     string               `json:"table_hash"`
}

var researchRowName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]{0,31}$`)

func utilityResearchBases() (UtilityDefinition, UtilityDefinition, error) {
	basic := UtilityDefinition{SchemaVersion: 2, PolicyID: BasicV2Preview, Version: "basic-action-sites-r2", Weights: UtilityWeights{Gold: 90, Speed: 100, Power: 100, Capacity: 100, Heal: 120, AttackEnemy: 140, AttackCrate: 60, PathPenalty: 2, BonusStickiness: 4, PositionStickiness: 3, RivalRaceMarginSeconds: .3, RivalRaceDistanceCells: 3}}
	h17 := basic
	h17.PolicyID = StandardV2Preview
	h17.Version = "std-ray-confinement-r1"
	h17.Weights.AttackRayConfinement = 40
	a, e := NewUtilityProfile(basic)
	if e != nil {
		return basic, h17, e
	}
	b, e := NewUtilityProfile(h17)
	if e != nil || BasicUtilityDefinition() != basic || StandardH17UtilityDefinition() != h17 || a.ID() != CanonicalBasicUtilityID || b.ID() != "utility-sha256:b2392b81856d2cf1f41b39c04039f3a79c745d7dda4c99bcc16ede5c00c3d220" {
		return basic, h17, fmt.Errorf("research schema1 fixed constructor basis changed")
	}
	return basic, h17, nil
}
func UtilityResearchHash(table UtilityResearchTable) (string, error) {
	table.TableHash = ""
	raw, err := json.Marshal(table)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}
func ValidateUtilityResearchTable(table UtilityResearchTable) error {
	basic, base, err := utilityResearchBases()
	if err != nil {
		return err
	}
	if table.SchemaVersion != UtilityResearchSchema || table.Protocol != UtilityResearchProtocol || !researchRowName.MatchString(table.PartyID) || len(table.Rows) < 1 || len(table.Rows) > 32 || table.Basic.Name != "Basic" || table.Basic.Definition != basic || table.Basic.UtilityID != CanonicalBasicUtilityID {
		return fmt.Errorf("invalid closed research table/reference/bounds")
	}
	hash, err := UtilityResearchHash(table)
	if err != nil || hash != table.TableHash {
		return fmt.Errorf("research table hash differs")
	}
	names, ids := map[string]bool{"Basic": true}, map[string]bool{CanonicalBasicUtilityID: true}
	for _, row := range table.Rows {
		if !researchRowName.MatchString(row.Name) || names[row.Name] || ids[row.UtilityID] {
			return fmt.Errorf("duplicate/invalid research row identity")
		}
		names[row.Name], ids[row.UtilityID] = true, true
		profile, err := NewUtilityProfile(row.Definition)
		if err != nil || profile.ID() != row.UtilityID {
			return fmt.Errorf("research row content ID/scalar bounds differ")
		}
		fixed := row.Definition
		fixed.Weights.Gold = base.Weights.Gold
		fixed.Weights.Speed = base.Weights.Speed
		fixed.Weights.Power = base.Weights.Power
		fixed.Weights.Capacity = base.Weights.Capacity
		fixed.Weights.AttackEnemy = base.Weights.AttackEnemy
		fixed.Weights.AttackCrate = base.Weights.AttackCrate
		fixed.Weights.PathPenalty = base.Weights.PathPenalty
		fixed.Weights.AttackRayConfinement = base.Weights.AttackRayConfinement
		if fixed != base {
			return fmt.Errorf("research row changes a field outside schema1 whitelist")
		}
	}
	return nil
}
func ResolveUtilityResearch(table UtilityResearchTable, name, id string, definition UtilityDefinition) (UtilityProfile, error) {
	if err := ValidateUtilityResearchTable(table); err != nil {
		return UtilityProfile{}, err
	}
	if name == table.Basic.Name && id == table.Basic.UtilityID && definition == table.Basic.Definition {
		return NewUtilityProfile(definition)
	}
	for _, row := range table.Rows {
		if name == row.Name && id == row.UtilityID && definition == row.Definition {
			return NewUtilityProfile(definition)
		}
	}
	return UtilityProfile{}, fmt.Errorf("research binding outside the closed party")
}
func UtilityResearchFacts(descriptor PreviewDescriptor, table UtilityResearchTable, name, id string, definition UtilityDefinition) (PreviewFacts, error) {
	profile, err := ResolveUtilityResearch(table, name, id, definition)
	if err != nil {
		return PreviewFacts{}, err
	}
	if descriptor.ServerBuild == "" || descriptor.ServerBuild == "development" || descriptor.Policy != profile.PolicyID() || descriptor.EngineContract != PreviewEngineContract || descriptor.ContentVersion != "content-05" || descriptor.RulesID != PreviewRulesID || descriptor.SupportedLoadout != "joe/G0" {
		return PreviewFacts{}, ErrPreviewCompatibility
	}
	snapshot, err := rules.New(descriptor.Definition)
	if err != nil || snapshot.ID() != PreviewRulesID {
		return PreviewFacts{}, ErrPreviewCompatibility
	}
	return PreviewFacts{definition: snapshot.Definition(), utility: profile, valid: true, researchExposure: true}, nil
}

// This is data preparation only. R1 outcomes/selection cannot regenerate rows.
func UtilityResearchR1Table() (UtilityResearchTable, error) {
	basic, base, err := utilityResearchBases()
	if err != nil {
		return UtilityResearchTable{}, err
	}
	table := UtilityResearchTable{SchemaVersion: 1, Protocol: UtilityResearchProtocol, PartyID: "utility-search-r1-oct07", Basic: UtilityResearchRow{"Basic", basic, CanonicalBasicUtilityID}, Rows: make([]UtilityResearchRow, 0, 32)}
	for i := range 32 {
		sign := func(bit int) int {
			if i&(1<<bit) == 0 {
				return -1
			}
			return 1
		}
		a, b, c, d, e := sign(4), sign(3), sign(2), sign(1), sign(0)
		value := func(s int, low, high float64) float64 {
			if s < 0 {
				return low
			}
			return high
		}
		def := base
		w := &def.Weights
		w.Gold = value(a, 45, 90)
		w.Speed = value(b, 75, 200)
		w.Power = value(c, 50, 150)
		w.Capacity = value(d, 75, 250)
		w.AttackEnemy = value(e, 100, 260)
		w.AttackCrate = value(a*b*c, 30, 90)
		w.PathPenalty = value(a*b*d, 1, 4)
		w.AttackRayConfinement = int(value(a*c*d, 0, 40))
		profile, err := NewUtilityProfile(def)
		if err != nil {
			return table, err
		}
		table.Rows = append(table.Rows, UtilityResearchRow{fmt.Sprintf("R%02d", i+1), def, profile.ID()})
	}
	table.TableHash, err = UtilityResearchHash(table)
	if err != nil {
		return table, err
	}
	return table, ValidateUtilityResearchTable(table)
}
