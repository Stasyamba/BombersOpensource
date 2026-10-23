package botbehavior

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"

	"github.com/Stasyamba/BombersOpensource/server/internal/botcontrol"
)

const SelectedAdvancedPairPurpose = "selected-advanced-pair-v1"
const ActiveRoleAdmission = "potential-active-runtime-v1"

type PairRoleArtifact struct {
	ID     string `json:"id"`
	SHA256 string `json:"sha256"`
}

// This is frozen admission DATA. Expected canonical SHA comes independently
// from server/bootstrap or an authoritative assignment, never a role wrapper.
type SelectedPairAdmission struct {
	Purpose       string             `json:"purpose"`
	BundleSHA     string             `json:"bundle_sha256"`
	ReceiptSHA    string             `json:"receipt_sha256"`
	OutcomeSHA    string             `json:"outcome_sha256"`
	PlanSHA       string             `json:"plan_sha256"`
	ViewSHA       string             `json:"view_sha256"`
	IDs           []string           `json:"ids"`
	RoleArtifacts []PairRoleArtifact `json:"role_artifacts"`
	QAArtifacts   []PairRoleArtifact `json:"qa_artifacts"`
	Series        string             `json:"series"`
	SourceCommit  string             `json:"source_commit"`
	SourceHash    string             `json:"source_hash"`
	BinarySHA     string             `json:"binary_sha256"`
	SafetyVersion string             `json:"safety_version,omitempty"`
	SafetyPlanSHA string             `json:"safety_plan_sha256,omitempty"`
}

func (a SelectedPairAdmission) Valid() bool {
	hash := regexp.MustCompile(`^[0-9a-f]{64}$`)
	id := regexp.MustCompile(`^potential-sha256:[0-9a-f]{64}$`)
	purposeOK := a.Purpose == SelectedAdvancedPairPurpose && a.SafetyVersion == "" && a.SafetyPlanSHA == "" || a.Purpose == botcontrol.SelectedPairPurposeV2 && a.SafetyVersion == botcontrol.SafetySpiralTransit && hash.MatchString(a.SafetyPlanSHA)
	if !purposeOK || len(a.IDs) != 2 || a.IDs[0] == a.IDs[1] || len(a.RoleArtifacts) != 2 || len(a.QAArtifacts) > 2 || !regexp.MustCompile(`^E[1-9][0-9]*$`).MatchString(a.Series) || !regexp.MustCompile(`^[0-9a-f]{40}$`).MatchString(a.SourceCommit) {
		return false
	}
	for _, v := range []string{a.BundleSHA, a.ReceiptSHA, a.OutcomeSHA, a.PlanSHA, a.ViewSHA, a.SourceHash, a.BinarySHA} {
		if !hash.MatchString(v) {
			return false
		}
	}
	seen := map[string]bool{}
	for i, r := range a.RoleArtifacts {
		if !id.MatchString(r.ID) || r.ID != a.IDs[i] || !hash.MatchString(r.SHA256) || seen[r.ID] {
			return false
		}
		seen[r.ID] = true
	}
	for _, r := range a.QAArtifacts {
		if !id.MatchString(r.ID) || !hash.MatchString(r.SHA256) || seen[r.ID] {
			return false
		}
		seen[r.ID] = true
	}
	return true
}
func (a SelectedPairAdmission) SHA() string {
	raw, err := json.Marshal(a)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
func (a SelectedPairAdmission) ArtifactSHA(id string, qa bool) string {
	rows := a.RoleArtifacts
	if qa {
		rows = a.QAArtifacts
	}
	for _, r := range rows {
		if r.ID == id {
			return r.SHA256
		}
	}
	return ""
}
