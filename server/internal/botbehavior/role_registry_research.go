//go:build botresearch

package botbehavior

import (
	"bytes"
	"encoding/json"
	"io"
	"regexp"
	"strings"

	"github.com/Stasyamba/BombersOpensource/server/internal/botcontrol"
)

const RoleFixedPrefixID = "potential-sha256:e3442bec307021ec949cce7cf12315ac215d3520c6b83a9b1758fde17718f3d8"
const RoleGeneViewSHA = "6634ff92602fcd513c0ac8d0ae8baa6894009e9a58d62900cf5897032bfe35ae"

func roleFacts(d PreviewDescriptor, role RoleRegistration) (botcontrol.PreviewBinding, PreviewFacts, error) {
	b := botcontrol.PreviewBinding{SchemaVersion: 2, ServerBuild: d.ServerBuild, RulesID: d.RulesID, EngineContract: d.EngineContract, RoleKind: role.Kind, DescriptorSHA: RoleDescriptorSHA(d)}
	if d.PairAdmission != nil {
		b.PairAdmissionSHA = d.PairAdmission.SHA()
	}
	legacy := d
	legacy.SchemaVersion = 0
	legacy.Roles = nil
	legacy.PairAdmission = nil
	switch role.Kind {
	case botcontrol.RoleBasic:
		var definition UtilityDefinition
		decoder := json.NewDecoder(bytes.NewReader(role.Definition))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&definition) != nil || decoder.Decode(&struct{}{}) != io.EOF || role.Provenance != nil || role.GeneViewSHA != "" || role.AdmissionVersion != "" || role.ActiveView != nil || role.SafetyVersion != "" {
			return b, PreviewFacts{}, ErrPreviewCompatibility
		}
		profile, err := NewUtilityProfile(definition)
		if err != nil || profile.ID() != CanonicalBasicUtilityID || role.ID != profile.ID() {
			return b, PreviewFacts{}, ErrPreviewCompatibility
		}
		registry, err := NewPreviewRegistry(legacy, d.ServerBuild)
		if err != nil {
			return b, PreviewFacts{}, err
		}
		facts, err := registry.Resolve(BasicV2Preview, BasicUtilityVersion, profile.ID())
		b.Policy, b.UtilityVersion, b.UtilityID = BasicV2Preview, BasicUtilityVersion, profile.ID()
		b.RoleID = botcontrol.RoleIdentity(role.Kind, role.ID)
		b.DefinitionSHA = strings.TrimPrefix(role.ID, "utility-sha256:")
		if err != nil || !b.ValidFor(b.Policy) {
			return b, PreviewFacts{}, ErrPreviewCompatibility
		}
		return b, facts, nil
	case botcontrol.RolePotentialV2:
		var definition PotentialNonlinearDefinition
		if json.Unmarshal(role.Definition, &definition) != nil {
			return b, PreviewFacts{}, ErrPreviewCompatibility
		}
		id, err := ValidatePotentialNonlinear(definition)
		var prefix PotentialGenes
		copy(prefix[:], definition.Genes[:62])
		_, prefixID, prefixErr := CanonicalPotential(prefix)
		p := role.Provenance
		if err != nil || id != role.ID || p == nil || !regexp.MustCompile(`^E[1-9][0-9]*$`).MatchString(p.Series) || !roleSHA(p.OutcomeAcceptanceSHA) || !roleSHA(p.RoleArtifactSHA) || p.DescriptorSHA != b.DescriptorSHA {
			return b, PreviewFacts{}, ErrPreviewCompatibility
		}
		switch role.AdmissionVersion {
		case "":
			if role.SafetyVersion != "" || role.ActiveView != nil || d.PairAdmission != nil || prefixErr != nil || prefixID != RoleFixedPrefixID || p.PrefixID != prefixID || role.GeneViewSHA != RoleGeneViewSHA || (p.Purpose != "QA" && p.Purpose != "m4-finalist") || p.SourceCommit != "" || p.SourceHash != "" || p.BinarySHA != "" {
				return b, PreviewFacts{}, ErrPreviewCompatibility
			}
		case ActiveRoleAdmission:
			if role.ActiveView == nil || role.ActiveView.ValidateGenes(definition.Genes, role.GeneViewSHA) != nil || p.PrefixID != "" || !regexp.MustCompile(`^[0-9a-f]{40}$`).MatchString(p.SourceCommit) || !roleSHA(p.SourceHash) || !roleSHA(p.BinarySHA) {
				return b, PreviewFacts{}, ErrPreviewCompatibility
			}
			switch p.Purpose {
			case SelectedAdvancedPairPurpose, botcontrol.SelectedPairPurposeV2:
				if d.PairAdmission == nil || !d.PairAdmission.Valid() || p.Purpose != d.PairAdmission.Purpose || role.SafetyVersion != d.PairAdmission.SafetyVersion || p.Series != d.PairAdmission.Series || p.OutcomeAcceptanceSHA != d.PairAdmission.OutcomeSHA || p.RoleArtifactSHA != d.PairAdmission.ArtifactSHA(id, false) || d.PairAdmission.ArtifactSHA(id, false) == "" || role.GeneViewSHA != d.PairAdmission.ViewSHA || p.SourceCommit != d.PairAdmission.SourceCommit || p.SourceHash != d.PairAdmission.SourceHash || p.BinarySHA != d.PairAdmission.BinarySHA {
					return b, PreviewFacts{}, ErrPreviewCompatibility
				}
				b.PairAdmissionSHA = d.PairAdmission.SHA()
				b.PairBundleSHA, b.PairReceiptSHA, b.PairPlanSHA = d.PairAdmission.BundleSHA, d.PairAdmission.ReceiptSHA, d.PairAdmission.PlanSHA
			case "QA":
				if d.PairAdmission == nil || !d.PairAdmission.Valid() || role.SafetyVersion != d.PairAdmission.SafetyVersion || d.PairAdmission.ArtifactSHA(id, true) == "" || d.PairAdmission.ArtifactSHA(id, false) != "" || p.RoleArtifactSHA != d.PairAdmission.ArtifactSHA(id, true) || p.SourceCommit != d.PairAdmission.SourceCommit || p.SourceHash != d.PairAdmission.SourceHash || p.BinarySHA != d.PairAdmission.BinarySHA {
					return b, PreviewFacts{}, ErrPreviewCompatibility
				}
			default:
				return b, PreviewFacts{}, ErrPreviewCompatibility
			}
			b.RoleAdmissionVersion = role.AdmissionVersion
			b.PairAdmissionSHA = d.PairAdmission.SHA()
		default:
			return b, PreviewFacts{}, ErrPreviewCompatibility
		}
		legacy.Utilities = []UtilityRegistration{RegisterUtility(BasicUtilityDefinition()), RegisterUtility(StandardArbitrationUtilityDefinition())}
		facts, err := PotentialNonlinearResearchFacts(legacy, definition, id)
		if err != nil {
			return b, PreviewFacts{}, err
		}
		public := legacy
		public.Roles = nil
		public.Utilities = nil
		public.Definition = facts.definition
		facts.publicDescriptor = public
		facts.installedGeneViewSHA = role.GeneViewSHA
		facts.installedRoleAdmission = role.AdmissionVersion
		facts, err = facts.WithPotentialSafetyVersion(role.SafetyVersion)
		b.SafetyVersion = role.SafetyVersion
		b.Policy = StandardV2Preview
		b.RoleID = botcontrol.RoleIdentity(role.Kind, id)
		b.PotentialID = id
		b.DefinitionSHA = strings.TrimPrefix(id, "potential-sha256:")
		b.GeneViewSHA = role.GeneViewSHA
		b.RolePurpose, b.RoleSeries, b.OutcomeAcceptanceSHA, b.RoleArtifactSHA = p.Purpose, p.Series, p.OutcomeAcceptanceSHA, p.RoleArtifactSHA
		if err != nil || !b.ValidFor(b.Policy) {
			return b, PreviewFacts{}, ErrPreviewCompatibility
		}
		return b, facts, nil
	default:
		return b, PreviewFacts{}, ErrPreviewCompatibility
	}
}

func roleSHA(value string) bool { return regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(value) }

// InstalledPotentialDefinition reconstructs the model from the actual detached
// controller facts. It neither hashes a request copy nor trusts the cached ID.
func (facts PreviewFacts) InstalledPotentialDefinition() (PotentialNonlinearDefinition, string, error) {
	if !facts.valid || facts.evolution == nil || facts.potential == nil || facts.potential.head == nil {
		return PotentialNonlinearDefinition{}, "", ErrPreviewCompatibility
	}
	var genes PotentialNonlinearGenes
	for i, row := range facts.evolution.genes {
		copy(genes[i*8:(i+1)*8], row[:])
	}
	for i, row := range facts.potential.local {
		copy(genes[32+i*10:32+(i+1)*10], row[:])
	}
	for i, row := range facts.potential.head.hidden {
		copy(genes[62+i*11:62+(i+1)*11], row[:])
	}
	for i, row := range facts.potential.head.output {
		copy(genes[106+i*5:106+(i+1)*5], row[:])
	}
	raw, id, err := CanonicalPotentialNonlinear(genes)
	var definition PotentialNonlinearDefinition
	if err != nil || json.Unmarshal(raw, &definition) != nil {
		return definition, "", ErrPreviewCompatibility
	}
	neutral := true
	for _, value := range genes[62:] {
		neutral = neutral && value == 0
	}
	if facts.potential.head.id != id || facts.potential.head.neutral != neutral {
		return definition, "", ErrPreviewCompatibility
	}
	return definition, id, nil
}
