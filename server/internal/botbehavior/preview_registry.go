package botbehavior

// UtilityRegistration pins the public preference snapshot to its content hash.
// The preview publishes canonical Basic and at most one selected Standard.
type UtilityRegistration struct {
	ID         string            `json:"id"`
	Definition UtilityDefinition `json:"definition"`
}

func RegisterUtility(definition UtilityDefinition) UtilityRegistration {
	profile, _ := NewUtilityProfile(definition)
	return UtilityRegistration{ID: profile.ID(), Definition: definition}
}

// PreviewRegistry owns detached, validated scalar snapshots. It has no setter
// and does not share the declaration's backing slice with its caller.
type PreviewRegistry struct {
	facts    PreviewFacts
	profiles []UtilityProfile
}

func NewPreviewRegistry(descriptor PreviewDescriptor, expectedBuild string) (PreviewRegistry, error) {
	if descriptor.SchemaVersion != 0 && descriptor.SchemaVersion != 1 || len(descriptor.Roles) != 0 || descriptor.PairAdmission != nil {
		return PreviewRegistry{}, ErrPreviewCompatibility
	}
	if descriptor.Policy != BasicV2Preview || len(descriptor.Utilities) < 1 || len(descriptor.Utilities) > 2 {
		return PreviewRegistry{}, ErrPreviewCompatibility
	}
	facts, err := NewPreviewFacts(descriptor, expectedBuild)
	if err != nil {
		return PreviewRegistry{}, err
	}
	registry := PreviewRegistry{facts: facts, profiles: make([]UtilityProfile, 0, len(descriptor.Utilities))}
	hasBasic := false
	for _, entry := range descriptor.Utilities {
		profile, err := NewUtilityProfile(entry.Definition)
		if err != nil || entry.ID != profile.ID() {
			return PreviewRegistry{}, ErrPreviewCompatibility
		}
		for _, previous := range registry.profiles {
			if previous.PolicyID() == profile.PolicyID() || previous.ID() == profile.ID() {
				return PreviewRegistry{}, ErrPreviewCompatibility
			}
		}
		if profile.PolicyID() == BasicV2Preview {
			if profile.ID() != CanonicalBasicUtilityID {
				return PreviewRegistry{}, ErrPreviewCompatibility
			}
			hasBasic = true
		}
		if profile.PolicyID() == StandardV2Preview {
			canonical, err := canonicalStandardProfile(profile.Definition().Version)
			if err != nil || profile.ID() != canonical.ID() {
				return PreviewRegistry{}, ErrPreviewCompatibility
			}
		}
		registry.profiles = append(registry.profiles, profile)
	}
	if !hasBasic {
		return PreviewRegistry{}, ErrPreviewCompatibility
	}
	return registry, nil
}

// Resolve requires all three expected identities; there is no default profile
// when a declaration, assignment or reconnect requests an unknown config.
func (registry PreviewRegistry) Resolve(policy, version, id string) (PreviewFacts, error) {
	for _, profile := range registry.profiles {
		if profile.PolicyID() == policy && profile.Definition().Version == version && profile.ID() == id {
			facts := registry.facts
			facts.utility = profile
			return facts, nil
		}
	}
	return PreviewFacts{}, ErrPreviewCompatibility
}
