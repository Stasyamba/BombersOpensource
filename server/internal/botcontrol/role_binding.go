package botcontrol

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"io"
	"regexp"
	"strings"
)

func (binding *PreviewBinding) UnmarshalJSON(raw []byte) error {
	type plain PreviewBinding
	var value plain
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&value) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		return ErrPreviewIncompatible
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return ErrPreviewIncompatible
	}
	if value.SchemaVersion != 2 {
		for key := range fields {
			for _, roleKey := range []string{"role_kind", "role_id", "potential_id", "descriptor_sha256", "definition_sha256", "gene_view_sha256", "role_purpose", "role_series", "outcome_acceptance_sha256", "role_artifact_sha256", "role_admission_version", "pair_bundle_sha256", "pair_receipt_sha256", "pair_plan_sha256", "pair_admission_sha256", "safety_version"} {
				if strings.EqualFold(key, roleKey) {
					return ErrPreviewIncompatible
				}
			}
		}
	}
	if value.SchemaVersion != 0 && value.SchemaVersion != 1 && value.SchemaVersion != 2 {
		return ErrPreviewIncompatible
	}
	*binding = PreviewBinding(value)
	return nil
}

const (
	RoleBasic       = "basic"
	RolePotentialV2 = "potential-v2"
)

func ResearchRolesAvailable() bool { return privateRolesEnabled }

// RoleIdentity leaves the canonical definition ID intact and distinguishes
// its model kind from the legacy policy used by the controller.
func RoleIdentity(kind, canonicalID string) string {
	return kind + "/" + canonicalID
}

func canonicalDigest(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, c := range value {
		if c < '0' || c > '9' && c < 'a' || c > 'f' {
			return false
		}
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func (binding PreviewBinding) validRoleFor(behavior string) bool {
	if !privateRolesEnabled || !PreviewBehavior(behavior) || binding.Policy != behavior || !canonicalDigest(binding.DescriptorSHA) || !canonicalDigest(binding.DefinitionSHA) {
		return false
	}
	switch binding.RoleKind {
	case RoleBasic:
		return binding.SafetyVersion == "" && behavior == BehaviorBasicV2Preview && binding.UtilityVersion == BasicPreviewUtilityVersion && binding.UtilityID == CanonicalBasicPreviewUtilityID && binding.PotentialID == "" && binding.GeneViewSHA == "" && binding.RoleID == RoleIdentity(RoleBasic, CanonicalBasicPreviewUtilityID) && binding.DefinitionSHA == CanonicalBasicPreviewUtilityID[len("utility-sha256:"):] && binding.RolePurpose == "" && binding.RoleSeries == "" && binding.OutcomeAcceptanceSHA == "" && binding.RoleArtifactSHA == "" && binding.RoleAdmissionVersion == "" && binding.PairBundleSHA == "" && binding.PairReceiptSHA == "" && binding.PairPlanSHA == "" && (binding.PairAdmissionSHA == "" || canonicalDigest(binding.PairAdmissionSHA))
	case RolePotentialV2:
		const prefix = "potential-sha256:"
		return behavior == BehaviorStandardV2Preview && binding.UtilityVersion == "" && binding.UtilityID == "" && len(binding.PotentialID) == len(prefix)+64 && binding.PotentialID[:len(prefix)] == prefix && canonicalDigest(binding.PotentialID[len(prefix):]) && binding.DefinitionSHA == binding.PotentialID[len(prefix):] && canonicalDigest(binding.GeneViewSHA) && binding.RoleID == RoleIdentity(RolePotentialV2, binding.PotentialID) && validRolePurpose(binding) && len(binding.RoleSeries) <= 32 && regexp.MustCompile(`^E[1-9][0-9]*$`).MatchString(binding.RoleSeries) && canonicalDigest(binding.OutcomeAcceptanceSHA) && canonicalDigest(binding.RoleArtifactSHA)
	default:
		return false
	}
}

func validRolePurpose(b PreviewBinding) bool {
	if b.RoleAdmissionVersion == "" {
		return b.SafetyVersion == "" && (b.RolePurpose == "QA" || b.RolePurpose == "m4-finalist") && b.PairBundleSHA == "" && b.PairReceiptSHA == "" && b.PairPlanSHA == "" && b.PairAdmissionSHA == ""
	}
	if b.RoleAdmissionVersion != "potential-active-runtime-v1" {
		return false
	}
	if b.RolePurpose == "QA" {
		return (b.SafetyVersion == "" || b.SafetyVersion == SafetySpiralTransit) && b.PairBundleSHA == "" && b.PairReceiptSHA == "" && b.PairPlanSHA == "" && canonicalDigest(b.PairAdmissionSHA)
	}
	purposeOK := b.RolePurpose == "selected-advanced-pair-v1" && b.SafetyVersion == "" || b.RolePurpose == SelectedPairPurposeV2 && b.SafetyVersion == SafetySpiralTransit
	return purposeOK && canonicalDigest(b.PairBundleSHA) && canonicalDigest(b.PairReceiptSHA) && canonicalDigest(b.PairPlanSHA) && canonicalDigest(b.PairAdmissionSHA)
}
