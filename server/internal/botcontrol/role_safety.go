package botcontrol

const (
	SafetyLegacy          = "legacy-v1"
	SafetySpiralTransit   = "spiral-transit-v1"
	SelectedPairPurposeV2 = "selected-advanced-pair-v2"
)

// Empty legacy metadata means the unchanged path, never an enabled upgrade.
func EffectiveSafetyVersion(value string) string {
	if value == "" {
		return SafetyLegacy
	}
	return value
}
