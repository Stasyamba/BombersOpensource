package botbehavior

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/Stasyamba/BombersOpensource/server/internal/game/rules"
)

func (descriptor *PreviewDescriptor) UnmarshalJSON(raw []byte) error {
	type plain PreviewDescriptor
	var value plain
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&value) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		return ErrPreviewCompatibility
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return ErrPreviewCompatibility
	}
	if value.SchemaVersion != 2 {
		for key := range fields {
			if strings.EqualFold(key, "roles") || strings.EqualFold(key, "pair_admission") {
				return ErrPreviewCompatibility
			}
		}
	}
	if value.SchemaVersion != 0 && value.SchemaVersion != 1 && value.SchemaVersion != 2 {
		return ErrPreviewCompatibility
	}
	*descriptor = PreviewDescriptor(value)
	return nil
}

const (
	BasicV2Preview        = "basic-v2-preview"
	PreviewRulesID        = "rules-sha256:c5427b19625d67a0b7f4c77a2b4e0c6e9262f3a7767bbaed20b1b7ccc937104c"
	PreviewEngineContract = "fixed-legacy-v1-d24-dyn02"
)

var ErrPreviewCompatibility = errors.New("bot preview: incompatible server, rules or loadout")

// PreviewDescriptor is an explicit declaration by the executable serving the
// preview. It does not establish provenance for a World or support rehydration.
// The caller must pin ServerBuild and obtain this declaration before admission.
type PreviewDescriptor struct {
	SchemaVersion    int                    `json:"schema_version,omitempty"`
	ServerBuild      string                 `json:"server_build"`
	EngineContract   string                 `json:"engine_contract"`
	ContentVersion   string                 `json:"content_version"`
	RulesID          string                 `json:"rules_id"`
	Policy           string                 `json:"policy"`
	SupportedLoadout string                 `json:"supported_loadout"`
	Definition       rules.Definition       `json:"definition"`
	Utilities        []UtilityRegistration  `json:"utilities"`
	Roles            []RoleRegistration     `json:"roles,omitempty"`
	PairAdmission    *SelectedPairAdmission `json:"pair_admission,omitempty"`
}

// PreviewFacts contains detached, validated public combat facts. There is no
// zero-value fallback; admission and native fixtures must supply a descriptor.
type PreviewFacts struct {
	ordinary               bool
	lateFirePercent        int
	potential              *potentialPreferences
	evolution              *evolutionPreferences
	definition             rules.Definition
	utility                UtilityProfile
	valid                  bool
	researchExposure       bool
	contextCounters        bool
	publicDescriptor       PreviewDescriptor
	installedGeneViewSHA   string
	installedRoleAdmission string
	installedSafetyVersion string
}

func FixedPreviewDescriptor(build string) PreviewDescriptor {
	return PreviewDescriptor{ServerBuild: build, EngineContract: PreviewEngineContract,
		ContentVersion: "content-05", RulesID: PreviewRulesID, Policy: BasicV2Preview, SupportedLoadout: "joe/G0", Definition: rules.Defaults(),
		Utilities: []UtilityRegistration{RegisterUtility(BasicUtilityDefinition())}}
}

func NewPreviewFacts(descriptor PreviewDescriptor, expectedBuild string) (PreviewFacts, error) {
	identityOK := expectedBuild != "" && expectedBuild != "development" && descriptor.ServerBuild == expectedBuild
	contractOK := descriptor.EngineContract == PreviewEngineContract && descriptor.ContentVersion == "content-05"
	knownPolicy := descriptor.Policy == BasicV2Preview
	policyOK := descriptor.RulesID == PreviewRulesID && knownPolicy && descriptor.SupportedLoadout == "joe/G0"
	if !identityOK || !contractOK || !policyOK {
		return PreviewFacts{}, ErrPreviewCompatibility
	}
	snapshot, err := rules.New(descriptor.Definition)
	if err != nil || snapshot.ID() != PreviewRulesID {
		return PreviewFacts{}, ErrPreviewCompatibility
	}
	definition := BasicUtilityDefinition()
	utility, err := NewUtilityProfile(definition)
	if err != nil {
		return PreviewFacts{}, err
	}
	public := descriptor
	public.Roles = nil
	public.PairAdmission = nil
	public.Utilities = nil
	public.Definition = snapshot.Definition()
	return PreviewFacts{definition: snapshot.Definition(), utility: utility, valid: true, publicDescriptor: public}, nil
}

// Identity comes from the installed immutable rules and retained validated
// public header, not an assignment/request copy. Catalog/definitions remain
// separately bound by their actual model accessor.
func (facts PreviewFacts) InstalledPublicIdentity() (descriptorSHA, rulesID, build, engine string, err error) {
	if !facts.valid {
		err = ErrPreviewCompatibility
		return
	}
	snapshot, e := rules.New(facts.definition)
	if e != nil {
		err = ErrPreviewCompatibility
		return
	}
	public := facts.publicDescriptor
	public.Definition = snapshot.Definition()
	public.RulesID = snapshot.ID()
	return RoleDescriptorSHA(public), snapshot.ID(), public.ServerBuild, public.EngineContract, nil
}

func (facts PreviewFacts) UtilityProfile() UtilityProfile { return facts.utility }

// WithUtilityProfile admits an immutable preference snapshot before controller
// creation. It returns a new facts value and never modifies an existing frame.
func (facts PreviewFacts) WithUtilityProfile(profile UtilityProfile) (PreviewFacts, error) {
	if !facts.valid || !profile.Valid() || profile.PolicyID() != facts.utility.PolicyID() {
		return PreviewFacts{}, ErrUtilityProfile
	}
	facts.utility = profile
	return facts, nil
}

// WithContextCounters changes diagnostics only, never the admitted strategy.
func (facts PreviewFacts) WithContextCounters(enabled bool) PreviewFacts {
	facts.contextCounters = enabled
	return facts
}
