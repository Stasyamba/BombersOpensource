// Package rules defines validated, immutable combat parameters. It is a leaf:
// no catalog, World, equipment, clocks or I/O belong at this boundary.
package rules

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
)

const SchemaVersion = 1

type Family string

const (
	ChargeFamily  Family = "charge"
	TrapFamily    Family = "trap"
	VisualFamily  Family = "visual"
	HealingFamily Family = "healing"
)

// Definition contains combat facts only. Prices, character stats, stock limits,
// rewards and policy preferences keep their existing catalog/policy owners.
// Durations are integer match-relative microseconds; ranges use whole cells.
// Schema1 charges share readiness/pulses, owner power at detonation, cross rays
// blocked by the first crate/hard/deadly wall, and no chain activation.
// Traps use centre entry; visual effects change neither physics nor immunity.
// Simultaneous damage takes the maximum; healing is capped by hero max health.
type Definition struct {
	SchemaVersion int             `json:"schema_version"`
	Explosions    ExplosionTiming `json:"explosions"`
	Ordinary      Charge          `json:"ordinary"`
	Items         []Item          `json:"items"`
	Bonuses       Bonuses         `json:"bonuses"`
	ImmunityUS    int64           `json:"immunity_us"`
	Spiral        Spiral          `json:"spiral"`
}

type ExplosionTiming struct {
	ReadinessUS int64 `json:"readiness_us"`
	PulseUS     int64 `json:"pulse_us"`
}

// Charge range adds the owner's current collected power at detonation.
// Ordinary base range is an engine rule, separate from catalog character stats.
type Charge struct {
	Damage         int   `json:"damage"`
	BaseRangeCells int   `json:"base_range_cells"`
	FireUS         int64 `json:"fire_us"`
}

type Trap struct {
	Damage int   `json:"damage"`
	ArmUS  int64 `json:"arm_us"`
}

// Visual.Kind selects an existing effect mechanism, not an SKU-specific AI
// branch. Smoke phases sum to DurationUS; camouflage has no smoke phases.
type Visual struct {
	Kind       string       `json:"kind"`
	DurationUS int64        `json:"duration_us"`
	Smoke      *SmokePhases `json:"smoke,omitempty"`
}

type SmokePhases struct {
	GrowthUS      int64 `json:"growth_us"`
	HoldUS        int64 `json:"hold_us"`
	DissipationUS int64 `json:"dissipation_us"`
}

type Healing struct {
	Health int `json:"health"`
}

// An Item permits the ordinary use_item action and consumes one owned use.
// Exactly one parameter group must agree with its family. It never consumes
// or restores an ordinary charge, unlike Definition.Ordinary.
type Item struct {
	Key     string   `json:"key"`
	Family  Family   `json:"family"`
	Charge  *Charge  `json:"charge,omitempty"`
	Trap    *Trap    `json:"trap,omitempty"`
	Visual  *Visual  `json:"visual,omitempty"`
	Healing *Healing `json:"healing,omitempty"`
}

// Capacity adds to both capacity and currently available ordinary charges.
// Speed is a fixed additive increment, not a percentage.
type Bonuses struct {
	Capacity                 int `json:"capacity"`
	PowerCells               int `json:"power_cells"`
	SpeedMilliCellsPerSecond int `json:"speed_milli_cells_per_second"`
	Healing                  int `json:"healing"`
}

// Spiral.Order is fixed by schema1. Geometry belongs to the public arena,
// while this definition freezes the accepted clock and traversal convention.
type Spiral struct {
	StartUS    int64  `json:"start_us"`
	IntervalUS int64  `json:"interval_us"`
	Order      string `json:"order"`
}

// Snapshot has no setters. Both admission and every copy-out detach nested
// data; a value copy may safely share the inaccessible immutable backing data.
// Its zero value is invalid and never supplies current defaults.
type Snapshot struct {
	definition Definition
	canonical  []byte
	id         string
}

// New validates and copies a definition. Item order has no semantic meaning;
// canonical encoding sorts keys without changing the caller's slice.
func New(definition Definition) (Snapshot, error) {
	owned := cloneDefinition(definition)
	if err := validate(owned); err != nil {
		return Snapshot{}, err
	}
	slices.SortFunc(owned.Items, func(a, b Item) int {
		if a.Key < b.Key {
			return -1
		}
		if a.Key > b.Key {
			return 1
		}
		return 0
	})
	canonical, err := json.Marshal(owned)
	if err != nil {
		return Snapshot{}, fmt.Errorf("rules: encode definition: %w", err)
	}
	sum := sha256.Sum256(canonical)
	return Snapshot{definition: owned, canonical: canonical, id: "rules-sha256:" + hex.EncodeToString(sum[:])}, nil
}

func (s Snapshot) ID() string { return s.id }

func (s Snapshot) Definition() Definition { return cloneDefinition(s.definition) }

func (s Snapshot) CanonicalJSON() []byte { return slices.Clone(s.canonical) }

func cloneDefinition(definition Definition) Definition {
	out := definition
	out.Items = make([]Item, len(definition.Items))
	for i, item := range definition.Items {
		out.Items[i] = cloneItem(item)
	}
	return out
}

func cloneItem(item Item) Item {
	out := item
	if item.Charge != nil {
		value := *item.Charge
		out.Charge = &value
	}
	if item.Trap != nil {
		value := *item.Trap
		out.Trap = &value
	}
	if item.Visual != nil {
		value := *item.Visual
		if value.Smoke != nil {
			phases := *value.Smoke
			value.Smoke = &phases
		}
		out.Visual = &value
	}
	if item.Healing != nil {
		value := *item.Healing
		out.Healing = &value
	}
	return out
}
