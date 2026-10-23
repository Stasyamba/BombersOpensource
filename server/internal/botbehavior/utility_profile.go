package botbehavior

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/Stasyamba/BombersOpensource/server/internal/botcontrol"
	"io"
	"math"
	"strings"
)

var ErrUtilityProfile = errors.New("bot utility: invalid profile configuration")

const StandardV2Preview = "standard-v2-preview"
const BasicUtilityVersion = botcontrol.BasicPreviewUtilityVersion
const StandardUtilityVersionPrefix = botcontrol.StandardPreviewUtilityVersionPrefix
const CanonicalBasicUtilityID = botcontrol.CanonicalBasicPreviewUtilityID
const StandardH11UtilityVersion = botcontrol.StandardH11PreviewUtilityVersion
const CanonicalStandardH11UtilityID = botcontrol.CanonicalStandardH11PreviewUtilityID
const StandardH12UtilityVersion = botcontrol.StandardH12PreviewUtilityVersion
const StandardH13UtilityVersion = botcontrol.StandardH13PreviewUtilityVersion
const StandardH14UtilityVersion = botcontrol.StandardH14PreviewUtilityVersion
const StandardH15UtilityVersion = botcontrol.StandardH15PreviewUtilityVersion
const StandardH16UtilityVersion = botcontrol.StandardH16PreviewUtilityVersion
const StandardH17UtilityVersion = botcontrol.StandardH17PreviewUtilityVersion
const StandardArbitrationUtilityVersion = botcontrol.StandardArbitrationPreviewUtilityVersion
const StandardContextUtilityVersion = botcontrol.StandardContextPreviewUtilityVersion

// UtilityDefinition contains preferences only. Combat rules, shared safety,
// cadence, reaction, progress and candidate budgets are not profile weights.
type UtilityDefinition struct {
	SchemaVersion int            `json:"schema_version"`
	PolicyID      string         `json:"policy_id"`
	Version       string         `json:"version"`
	Weights       UtilityWeights `json:"weights"`
}

type UtilityWeights struct {
	Gold, Speed, Power, Capacity, Heal float64
	AttackEnemy, AttackCrate           float64
	// Go-only legacy fixture values. Schema2 JSON rejects these names, including
	// explicit zero; direct constructors reject nonzero values.
	PositionEnemy                                    float64 `json:"PositionEnemy,omitempty"`
	EnemyDistance                                    float64 `json:"EnemyDistance,omitempty"`
	AdjacentCrate                                    float64 `json:"AdjacentCrate,omitempty"`
	PathPenalty, BonusStickiness, PositionStickiness float64
	RivalRaceMarginSeconds, RivalRaceDistanceCells   float64
	HealDeficitPerHP                                 float64 `json:"heal_deficit_per_hp,omitempty"`
	PositionExitPenalty                              float64 `json:"position_exit_penalty,omitempty"`
	ExtraCrateUtility                                float64 `json:"extra_crate_utility,omitempty"`
	NearEnemyBonusOverrideDepth                      int     `json:"near_enemy_bonus_override_depth,omitempty"`
	FullHealthCombatBonusExtra                       float64 `json:"full_health_combat_bonus_extra,omitempty"`
	AttackExitQualityWeight                          float64 `json:"attack_exit_quality_weight,omitempty"`
	SpiralPositionWeight                             float64 `json:"spiral_position_weight,omitempty"`
	RefugeMobility                                   bool    `json:"refuge_mobility,omitempty"`
	AttackRayConfinement                             int     `json:"attack_ray_confinement,omitempty"`
}

func (weights *UtilityWeights) UnmarshalJSON(raw []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	for _, name := range []string{"PositionEnemy", "EnemyDistance", "AdjacentCrate"} {
		for field := range fields {
			if strings.EqualFold(field, name) {
				return ErrUtilityProfile
			}
		}
	}
	type plain UtilityWeights
	var value plain
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&value); err != nil {
		return err
	}
	if decoder.Decode(&struct{}{}) != io.EOF {
		return ErrUtilityProfile
	}
	*weights = UtilityWeights(value)
	return nil
}

// UtilityProfile is immutable: validated scalar data is copied in and out,
// and no exported setter or mutable backing slice exists. Zero is invalid.
type UtilityProfile struct {
	definition UtilityDefinition
	id         string
}

func BasicUtilityDefinition() UtilityDefinition {
	return UtilityDefinition{SchemaVersion: 2, PolicyID: BasicV2Preview, Version: BasicUtilityVersion,
		Weights: UtilityWeights{Gold: 90, Speed: 100, Power: 100, Capacity: 100, Heal: 120,
			AttackEnemy: 140, AttackCrate: 60,
			PathPenalty: 2, BonusStickiness: 4, PositionStickiness: 3, RivalRaceMarginSeconds: .3, RivalRaceDistanceCells: 3}}
}

func StandardUtilityDefinition() UtilityDefinition {
	definition := BasicUtilityDefinition()
	// Archived experiment definition, deliberately inadmissible in this Basic-only
	// candidate. There is no automatic schema conversion or identical Standard.
	definition.SchemaVersion = 1
	definition.PolicyID, definition.Version = StandardV2Preview, "std-centering-r1-default-h2"
	definition.Weights.PositionEnemy, definition.Weights.EnemyDistance, definition.Weights.AdjacentCrate = 28, 1, 32
	definition.Weights.HealDeficitPerHP = 20
	return definition
}

// StandardH11UtilityDefinition is the one enabled H11 preference. Archived
// Standard identities remain invalid; zero/other coefficients are not published.
func StandardH11UtilityDefinition() UtilityDefinition {
	definition, _ := H11UtilityDefinition(20)
	return definition
}

// H11UtilityDefinition returns one preregistered canonical configuration. Other
// validated scalar snapshots remain private test preferences, not admissions.
func H11UtilityDefinition(coefficient float64) (UtilityDefinition, error) {
	for _, config := range botcontrol.H11Configurations() {
		if config.ExtraCrateUtility == coefficient {
			definition := BasicUtilityDefinition()
			definition.PolicyID, definition.Version = StandardV2Preview, config.Version
			definition.Weights.ExtraCrateUtility = coefficient
			return definition, nil
		}
	}
	return UtilityDefinition{}, ErrUtilityProfile
}

// StandardH12UtilityDefinition is the sole near-enemy candidate. H11 is off.
func StandardH12UtilityDefinition() UtilityDefinition {
	d := BasicUtilityDefinition()
	d.PolicyID, d.Version = StandardV2Preview, StandardH12UtilityVersion
	d.Weights.NearEnemyBonusOverrideDepth = 3
	return d
}

// StandardH13UtilityDefinition changes only the value of visible combat bonuses
// at full public health; the near-enemy/crate preferences are off.
func StandardH13UtilityDefinition() UtilityDefinition {
	d := BasicUtilityDefinition()
	d.PolicyID, d.Version = StandardV2Preview, StandardH13UtilityVersion
	d.Weights.FullHealthCombatBonusExtra = 100
	return d
}

func StandardH14UtilityDefinition() UtilityDefinition {
	d := StandardH12UtilityDefinition()
	d.Version = StandardH14UtilityVersion
	d.Weights.AttackExitQualityWeight = 40
	return d
}

func StandardH15UtilityDefinition() UtilityDefinition {
	d := BasicUtilityDefinition()
	d.PolicyID, d.Version = StandardV2Preview, StandardH15UtilityVersion
	d.Weights.SpiralPositionWeight = 20
	return d
}

func StandardH16UtilityDefinition() UtilityDefinition {
	d := BasicUtilityDefinition()
	d.PolicyID, d.Version = StandardV2Preview, StandardH16UtilityVersion
	d.Weights.RefugeMobility = true
	return d
}

func StandardH17UtilityDefinition() UtilityDefinition {
	d := BasicUtilityDefinition()
	d.PolicyID, d.Version = StandardV2Preview, StandardH17UtilityVersion
	d.Weights.AttackRayConfinement = 40
	return d
}
func canonicalStandardProfile(version string) (UtilityProfile, error) {
	if version == StandardArbitrationUtilityVersion {
		return NewUtilityProfile(StandardArbitrationUtilityDefinition())
	}
	if version == StandardContextUtilityVersion {
		return NewUtilityProfile(StandardContextUtilityDefinition())
	}
	if version == StandardH17UtilityVersion {
		return NewUtilityProfile(StandardH17UtilityDefinition())
	}
	if version == StandardH16UtilityVersion {
		return NewUtilityProfile(StandardH16UtilityDefinition())
	}
	if version == StandardH15UtilityVersion {
		return NewUtilityProfile(StandardH15UtilityDefinition())
	}
	if version == StandardH14UtilityVersion {
		return NewUtilityProfile(StandardH14UtilityDefinition())
	}
	if version == StandardH13UtilityVersion {
		return NewUtilityProfile(StandardH13UtilityDefinition())
	}
	if version == StandardH12UtilityVersion {
		return NewUtilityProfile(StandardH12UtilityDefinition())
	}
	return canonicalH11Profile(version)
}

func canonicalH11Profile(version string) (UtilityProfile, error) {
	coefficient, known := botcontrol.H11Coefficient(version)
	if !known {
		return UtilityProfile{}, ErrUtilityProfile
	}
	definition, err := H11UtilityDefinition(coefficient)
	if err != nil {
		return UtilityProfile{}, err
	}
	return NewUtilityProfile(definition)
}

func NewUtilityProfile(definition UtilityDefinition) (UtilityProfile, error) {
	basic := definition.PolicyID == BasicV2Preview && definition.Version == BasicUtilityVersion
	_, h11Version := botcontrol.H11Coefficient(definition.Version)
	h12Version := definition.Version == StandardH12UtilityVersion
	h13Version := definition.Version == StandardH13UtilityVersion
	h14Version := definition.Version == StandardH14UtilityVersion
	h15Version := definition.Version == StandardH15UtilityVersion
	h16Version := definition.Version == StandardH16UtilityVersion
	h17Version := definition.Version == StandardH17UtilityVersion
	actionVersion := definition.Version == StandardArbitrationUtilityVersion || definition.Version == StandardContextUtilityVersion
	standard := definition.PolicyID == StandardV2Preview && (h11Version || h12Version || h13Version || h14Version || h15Version || h16Version || h17Version || actionVersion)
	if definition.SchemaVersion != 2 || (!basic && !standard) {
		return UtilityProfile{}, ErrUtilityProfile
	}
	if actionVersion && definition.Weights != BasicUtilityDefinition().Weights {
		return UtilityProfile{}, ErrUtilityProfile
	}
	w := definition.Weights
	if w.AttackRayConfinement < 0 || w.AttackRayConfinement > 40 || !h17Version && w.AttackRayConfinement != 0 {
		return UtilityProfile{}, ErrUtilityProfile
	}
	if w.RefugeMobility && !h16Version || h16Version && (w.ExtraCrateUtility != 0 || w.NearEnemyBonusOverrideDepth != 0 || w.FullHealthCombatBonusExtra != 0 || w.AttackExitQualityWeight != 0 || w.SpiralPositionWeight != 0) {
		return UtilityProfile{}, ErrUtilityProfile
	}
	if !h13Version && w.FullHealthCombatBonusExtra != 0 || h13Version && (w.NearEnemyBonusOverrideDepth != 0 || w.ExtraCrateUtility != 0) {
		return UtilityProfile{}, ErrUtilityProfile
	}
	if w.NearEnemyBonusOverrideDepth < 0 || w.NearEnemyBonusOverrideDepth > 3 || !h12Version && !h14Version && w.NearEnemyBonusOverrideDepth != 0 || (h12Version || h14Version) && w.ExtraCrateUtility != 0 {
		return UtilityProfile{}, ErrUtilityProfile
	}
	if w.ExtraCrateUtility < 0 || w.ExtraCrateUtility > 80 || basic && w.ExtraCrateUtility != 0 {
		return UtilityProfile{}, ErrUtilityProfile
	}
	if w.PositionEnemy != 0 || w.EnemyDistance != 0 || w.AdjacentCrate != 0 || w.HealDeficitPerHP != 0 || w.PositionExitPenalty != 0 {
		return UtilityProfile{}, ErrUtilityProfile
	}
	if w.AttackExitQualityWeight < 0 || w.AttackExitQualityWeight > 40 || math.Trunc(w.AttackExitQualityWeight) != w.AttackExitQualityWeight || !h14Version && w.AttackExitQualityWeight != 0 {
		return UtilityProfile{}, ErrUtilityProfile
	}
	if w.SpiralPositionWeight < 0 || w.SpiralPositionWeight > 20 || math.Trunc(w.SpiralPositionWeight) != w.SpiralPositionWeight || !h15Version && w.SpiralPositionWeight != 0 {
		return UtilityProfile{}, ErrUtilityProfile
	}
	if h15Version && (w.ExtraCrateUtility != 0 || w.NearEnemyBonusOverrideDepth != 0 || w.FullHealthCombatBonusExtra != 0 || w.AttackExitQualityWeight != 0) {
		return UtilityProfile{}, ErrUtilityProfile
	}
	values := []float64{w.Gold, w.Speed, w.Power, w.Capacity, w.Heal, w.AttackEnemy, w.AttackCrate,
		w.PositionEnemy, w.EnemyDistance, w.AdjacentCrate, w.PathPenalty, w.BonusStickiness, w.PositionStickiness,
		w.RivalRaceMarginSeconds, w.RivalRaceDistanceCells, w.HealDeficitPerHP, w.PositionExitPenalty, w.ExtraCrateUtility, w.FullHealthCombatBonusExtra, w.AttackExitQualityWeight, w.SpiralPositionWeight}
	for _, value := range values {
		if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 || value > 1000 {
			return UtilityProfile{}, ErrUtilityProfile
		}
	}
	if w.Gold == 0 || w.Speed == 0 || w.Power == 0 || w.Capacity == 0 || w.Heal == 0 || w.AttackEnemy == 0 || w.AttackCrate == 0 ||
		w.RivalRaceMarginSeconds > 5 || w.RivalRaceDistanceCells > adaptiveWidth+adaptiveHeight {
		return UtilityProfile{}, ErrUtilityProfile
	}
	canonical, err := json.Marshal(definition)
	if err != nil {
		return UtilityProfile{}, ErrUtilityProfile
	}
	sum := sha256.Sum256(canonical)
	return UtilityProfile{definition: definition, id: "utility-sha256:" + hex.EncodeToString(sum[:])}, nil
}

func (profile UtilityProfile) ID() string                    { return profile.id }
func (profile UtilityProfile) PolicyID() string              { return profile.definition.PolicyID }
func (profile UtilityProfile) Definition() UtilityDefinition { return profile.definition }
func (profile UtilityProfile) Valid() bool                   { return profile.id != "" }

// ValidateEnabledUtility verifies a canonical, explicitly enabled snapshot.
// Scalar validation alone is insufficient for public/native admission.
func ValidateEnabledUtility(profile UtilityProfile) error {
	if !profile.Valid() {
		return ErrUtilityProfile
	}
	if profile.PolicyID() == BasicV2Preview {
		if profile.ID() != CanonicalBasicUtilityID {
			return ErrUtilityProfile
		}
		return nil
	}
	canonical, err := canonicalStandardProfile(profile.Definition().Version)
	if err != nil || canonical.ID() != profile.ID() {
		return ErrUtilityProfile
	}
	return nil
}
