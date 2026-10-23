package botbehavior

import "github.com/Stasyamba/BombersOpensource/server/internal/botcontrol"

// InstalledSafetyVersion is actual immutable facts, not a wrapper echo.
func (facts PreviewFacts) InstalledSafetyVersion() (string, error) {
	if !facts.valid {
		return "", ErrPreviewCompatibility
	}
	if facts.installedSafetyVersion == "" {
		return botcontrol.SafetyLegacy, nil
	}
	if facts.installedSafetyVersion != botcontrol.SafetySpiralTransit || facts.potential == nil {
		return "", ErrPreviewCompatibility
	}
	return facts.installedSafetyVersion, nil
}

// Called only after versioned bootstrap/native admission. Numeric definitions
// and public observations stay unchanged; unknown versions fail closed.
func (facts PreviewFacts) WithPotentialSafetyVersion(version string) (PreviewFacts, error) {
	if !facts.valid || facts.potential == nil {
		return PreviewFacts{}, ErrPreviewCompatibility
	}
	switch version {
	case "":
		facts.installedSafetyVersion = ""
	case botcontrol.SafetySpiralTransit:
		facts.installedSafetyVersion = version
	default:
		return PreviewFacts{}, ErrPreviewCompatibility
	}
	return facts, nil
}
