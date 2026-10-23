package rules

// Defaults returns a fresh definition of the accepted current combat values.
// It is not consulted by a frozen Snapshot or by a running match. Wiring this
// definition to release/World admission belongs to the next migration slice.
func Defaults() Definition {
	return Definition{
		SchemaVersion: SchemaVersion,
		Explosions:    ExplosionTiming{ReadinessUS: 2_000_000, PulseUS: 800_000},
		Ordinary:      Charge{Damage: 5, BaseRangeCells: 1, FireUS: 1_000_000},
		Items: []Item{
			{Key: "dynamite", Family: ChargeFamily, Charge: &Charge{Damage: 15, BaseRangeCells: 5, FireUS: 1_500_000}},
			{Key: "mine", Family: TrapFamily, Trap: &Trap{Damage: 15, ArmUS: 2_000_000}},
			{Key: "smoke", Family: VisualFamily, Visual: &Visual{Kind: "smoke", DurationUS: 130_000_000,
				Smoke: &SmokePhases{GrowthUS: 10_000_000, HoldUS: 110_000_000, DissipationUS: 10_000_000}}},
			{Key: "chameleon", Family: VisualFamily, Visual: &Visual{Kind: "camouflage", DurationUS: 15_000_000}},
			{Key: "small-medkit", Family: HealingFamily, Healing: &Healing{Health: 5}},
			{Key: "medium-medkit", Family: HealingFamily, Healing: &Healing{Health: 10}},
		},
		Bonuses:    Bonuses{Capacity: 1, PowerCells: 1, SpeedMilliCellsPerSecond: 125, Healing: 5},
		ImmunityUS: 3_000_000,
		Spiral:     Spiral{StartUS: 90_000_000, IntervalUS: 1_250_000, Order: "clockwise_from_top_left"},
	}
}
