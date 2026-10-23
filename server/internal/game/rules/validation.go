package rules

import (
	"errors"
	"fmt"
	"math"
)

var ErrInvalidDefinition = errors.New("rules: invalid definition")

func invalid(field string) error { return fmt.Errorf("%w: %s", ErrInvalidDefinition, field) }

func validate(d Definition) error {
	if d.SchemaVersion != SchemaVersion {
		return invalid("unsupported schema_version")
	}
	if d.Explosions.ReadinessUS <= 0 || d.Explosions.PulseUS <= 0 ||
		d.Explosions.ReadinessUS > math.MaxInt64-d.Explosions.PulseUS {
		return invalid("explosions timing")
	}
	if !validCharge(d.Ordinary) {
		return invalid("ordinary charge")
	}
	if d.ImmunityUS <= 0 {
		return invalid("immunity_us")
	}
	if d.Bonuses.Capacity <= 0 || d.Bonuses.PowerCells <= 0 ||
		d.Bonuses.SpeedMilliCellsPerSecond <= 0 || d.Bonuses.Healing <= 0 {
		return invalid("bonuses")
	}
	if d.Spiral.StartUS < 0 || d.Spiral.IntervalUS <= 0 || d.Spiral.StartUS > math.MaxInt64-d.Spiral.IntervalUS ||
		d.Spiral.Order != "clockwise_from_top_left" {
		return invalid("spiral schedule")
	}
	seen := make(map[string]bool, len(d.Items))
	for _, item := range d.Items {
		if !validKey(item.Key) || item.Key == "ordinary" || seen[item.Key] {
			return invalid("duplicate/invalid item key")
		}
		seen[item.Key] = true
		if err := validateItem(item); err != nil {
			return err
		}
	}
	return nil
}

func validCharge(charge Charge) bool {
	return charge.Damage > 0 && charge.BaseRangeCells > 0 && charge.FireUS > 0
}

func validateItem(item Item) error {
	groups := 0
	for _, present := range []bool{item.Charge != nil, item.Trap != nil, item.Visual != nil, item.Healing != nil} {
		if present {
			groups++
		}
	}
	if groups != 1 {
		return invalid("item must have exactly one parameter group")
	}
	switch item.Family {
	case ChargeFamily:
		if item.Charge == nil || !validCharge(*item.Charge) {
			return invalid("charge item")
		}
	case TrapFamily:
		if item.Trap == nil || item.Trap.Damage <= 0 || item.Trap.ArmUS <= 0 {
			return invalid("trap item")
		}
	case HealingFamily:
		if item.Healing == nil || item.Healing.Health <= 0 {
			return invalid("healing item")
		}
	case VisualFamily:
		if item.Visual == nil || !validVisual(*item.Visual) {
			return invalid("visual item")
		}
	default:
		return invalid("unsupported item family")
	}
	return nil
}

func validVisual(visual Visual) bool {
	if visual.DurationUS <= 0 {
		return false
	}
	switch visual.Kind {
	case "camouflage":
		return visual.Smoke == nil
	case "smoke":
		if visual.Smoke == nil {
			return false
		}
		phases := *visual.Smoke
		if phases.GrowthUS <= 0 || phases.HoldUS <= 0 || phases.DissipationUS <= 0 ||
			phases.GrowthUS > math.MaxInt64-phases.HoldUS {
			return false
		}
		combined := phases.GrowthUS + phases.HoldUS
		return combined <= math.MaxInt64-phases.DissipationUS && combined+phases.DissipationUS == visual.DurationUS
	default:
		return false
	}
}

func validKey(key string) bool {
	if key == "" || key[0] < 'a' || key[0] > 'z' || key[len(key)-1] == '-' {
		return false
	}
	previousDash := false
	for _, char := range key {
		if char == '-' && !previousDash {
			previousDash = true
			continue
		}
		if (char < 'a' || char > 'z') && (char < '0' || char > '9') {
			return false
		}
		previousDash = false
	}
	return true
}
