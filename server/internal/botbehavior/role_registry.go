package botbehavior

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/Stasyamba/BombersOpensource/server/internal/botcontrol"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/rules"
)

// RoleProvenance is an admitted external artifact binding, not old fitness.
// The input admission verifies its files; this codec never parses a series'
// internal checkpoint or selects a model from previous fresh scores.
type RoleProvenance struct {
	Purpose              string `json:"purpose"`
	Series               string `json:"series"`
	OutcomeAcceptanceSHA string `json:"outcome_acceptance_sha256"`
	RoleArtifactSHA      string `json:"role_artifact_sha256"`
	DescriptorSHA        string `json:"descriptor_sha256"`
	PrefixID             string `json:"prefix_id"`
	SourceCommit         string `json:"source_commit,omitempty"`
	SourceHash           string `json:"source_hash,omitempty"`
	BinarySHA            string `json:"binary_sha256,omitempty"`
}

type RoleRegistration struct {
	Kind             string               `json:"kind"`
	ID               string               `json:"id"`
	Definition       json.RawMessage      `json:"definition"`
	GeneViewSHA      string               `json:"gene_view_sha256,omitempty"`
	Provenance       *RoleProvenance      `json:"provenance,omitempty"`
	AdmissionVersion string               `json:"admission_version,omitempty"`
	ActiveView       *PotentialActiveView `json:"active_view,omitempty"`
	SafetyVersion    string               `json:"safety_version,omitempty"`
}

type registeredRole struct {
	binding botcontrol.PreviewBinding
	facts   PreviewFacts
}

type RolePreviewRegistry struct{ roles []registeredRole }

// RoleDescriptorSHA binds the same public combat facts for every role. The
// catalog is checked independently by canonical model IDs and definitions.
func RoleDescriptorSHA(d PreviewDescriptor) string {
	snapshot, err := rules.New(d.Definition)
	if err != nil {
		return ""
	}
	public := struct {
		Schema                                                                 string
		ServerBuild, EngineContract, ContentVersion, RulesID, SupportedLoadout string
		Definition                                                             rules.Definition
	}{"private-role-public-facts-v1", d.ServerBuild, d.EngineContract, d.ContentVersion, d.RulesID, d.SupportedLoadout, snapshot.Definition()}
	raw, _ := json.Marshal(public)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func NewRolePreviewRegistry(d PreviewDescriptor, expectedBuild string) (RolePreviewRegistry, error) {
	return NewRolePreviewRegistryBound(d, expectedBuild, "")
}

func NewRolePreviewRegistryBound(d PreviewDescriptor, expectedBuild, expectedPairSHA string) (RolePreviewRegistry, error) {
	if !botcontrol.ResearchRolesAvailable() || d.SchemaVersion != 2 || len(d.Roles) < 1 || len(d.Roles) > 3 || d.Policy != BasicV2Preview || len(d.Utilities) != 1 || d.Utilities[0].ID != CanonicalBasicUtilityID {
		return RolePreviewRegistry{}, ErrPreviewCompatibility
	}
	for _, role := range d.Roles {
		if len(role.Definition) > 8192 {
			return RolePreviewRegistry{}, ErrPreviewCompatibility
		}
	}
	raw, marshalErr := json.Marshal(d)
	if marshalErr != nil || len(raw) > 32768 {
		return RolePreviewRegistry{}, ErrPreviewCompatibility
	}
	legacy := d
	legacy.SchemaVersion = 0
	legacy.Roles = nil
	legacy.PairAdmission = nil
	if _, err := NewPreviewRegistry(legacy, expectedBuild); err != nil {
		return RolePreviewRegistry{}, err
	}
	if (d.PairAdmission != nil && (!d.PairAdmission.Valid() || expectedPairSHA == "" || d.PairAdmission.SHA() != expectedPairSHA)) || (d.PairAdmission == nil && expectedPairSHA != "") {
		return RolePreviewRegistry{}, ErrPreviewCompatibility
	}
	registry := RolePreviewRegistry{roles: make([]registeredRole, 0, len(d.Roles))}
	basic := false
	potentials := 0
	for _, role := range d.Roles {
		binding, facts, err := roleFacts(d, role)
		if err != nil {
			return RolePreviewRegistry{}, err
		}
		for _, previous := range registry.roles {
			if previous.binding.RoleID == binding.RoleID {
				return RolePreviewRegistry{}, ErrPreviewCompatibility
			}
		}
		if role.Kind == botcontrol.RoleBasic {
			if basic {
				return RolePreviewRegistry{}, ErrPreviewCompatibility
			}
			basic = true
		} else {
			potentials++
		}
		registry.roles = append(registry.roles, registeredRole{binding: binding, facts: facts})
	}
	if !basic || potentials > 2 {
		return RolePreviewRegistry{}, ErrPreviewCompatibility
	}
	if d.PairAdmission != nil {
		qaCatalog := false
		for _, role := range d.Roles {
			if role.Kind == botcontrol.RolePotentialV2 && role.Provenance != nil && role.Provenance.Purpose == "QA" {
				qaCatalog = true
			}
		}
		if !qaCatalog && potentials != 2 {
			return RolePreviewRegistry{}, ErrPreviewCompatibility
		}
		ids := d.PairAdmission.IDs
		if qaCatalog {
			ids = nil
			for _, asset := range d.PairAdmission.QAArtifacts {
				ids = append(ids, asset.ID)
			}
			if potentials != len(ids) {
				return RolePreviewRegistry{}, ErrPreviewCompatibility
			}
		}
		for _, id := range ids {
			if _, err := registry.Binding(botcontrol.RoleIdentity(botcontrol.RolePotentialV2, id)); err != nil {
				return RolePreviewRegistry{}, err
			}
		}
	}
	return registry, nil
}

func (registry RolePreviewRegistry) Binding(roleID string) (botcontrol.PreviewBinding, error) {
	for _, role := range registry.roles {
		if role.binding.RoleID == roleID {
			return role.binding, nil
		}
	}
	return botcontrol.PreviewBinding{}, ErrPreviewCompatibility
}

func (registry RolePreviewRegistry) Resolve(binding botcontrol.PreviewBinding) (PreviewFacts, error) {
	for _, role := range registry.roles {
		if role.binding == binding {
			return role.facts, nil
		}
	}
	return PreviewFacts{}, ErrPreviewCompatibility
}
