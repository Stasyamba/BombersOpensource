package botcontrol

// PublicBotType admits only the public type vocabulary. Unknown historical
// metadata remains unlabelled; callers establish trusted bot participation.
func PublicBotType(value string) string {
	switch value {
	case "basic", "a", "b":
		return value
	default:
		return ""
	}
}
