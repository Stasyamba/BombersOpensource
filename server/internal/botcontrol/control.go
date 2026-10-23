// Package botcontrol defines the small game-to-bot-service assignment protocol.
package botcontrol

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	BehaviorGreedyV1          = "greedy-v1" // existing game-owned assignments
	BehaviorBasicV1           = "basic-v1"
	BehaviorStandardV1        = "standard-v1"
	BehaviorAdvancedV1        = "advanced-v1"
	BehaviorBasicV2Preview    = "basic-v2-preview"
	BehaviorStandardV2Preview = "standard-v2-preview"
)

var ErrPreviewIncompatible = errors.New("bot preview infrastructure incompatibility")
var ErrPreviewUnavailable = errors.New("bot preview declaration temporarily unavailable")
var ErrPreviewFailed = errors.New("bot preview worker terminated after incompatibility")

// PreviewBinding pins the observed declaration to an assignment. It carries no
// permission to change rules or to apply defaults to an unknown executable.
// Exact enabled preview identities; legacy and unqualified configs fail closed.
const BasicPreviewUtilityVersion = "basic-action-sites-r2"
const StandardPreviewUtilityVersionPrefix = "std-centering-r1-"
const StandardH11PreviewUtilityVersion = "std-action-sites-h11-r1"
const StandardH12PreviewUtilityVersion = "std-near-enemy-r1"
const StandardH13PreviewUtilityVersion = "std-combat-bonus-r1"
const StandardH14PreviewUtilityVersion = "std-exit-quality-r1"
const StandardH15PreviewUtilityVersion = "std-spiral-position-r2"
const StandardH16PreviewUtilityVersion = "std-refuge-mobility-r1"
const StandardH17PreviewUtilityVersion = "std-ray-confinement-r1"
const StandardArbitrationPreviewUtilityVersion = "std-arbitration-r1"
const StandardContextPreviewUtilityVersion = "std-context-r1"
const CanonicalStandardH11PreviewUtilityID = "utility-sha256:0a8fef72c30a5ba53ad3c699dec23344bbe551115bb4c54ea9f817979342cd86"
const CanonicalBasicPreviewUtilityID = "utility-sha256:8925984beedbc76713ff497c95d15550a816481e7919c3afc0e5a51584de9ede"

// H11 configurations are the single fixed version/coefficient source. Hashes
// are derived from canonical definitions by botbehavior, not copied here.
type H11Configuration struct {
	Version           string
	ExtraCrateUtility float64
}

func H11Configurations() []H11Configuration {
	return []H11Configuration{{"std-action-sites-h11-l10-r1", 10}, {StandardH11PreviewUtilityVersion, 20}, {"std-action-sites-h11-l40-r1", 40}, {"std-action-sites-h11-l80-r1", 80}}
}
func H11Coefficient(version string) (float64, bool) {
	for _, config := range H11Configurations() {
		if config.Version == version {
			return config.ExtraCrateUtility, true
		}
	}
	return 0, false
}

type PreviewBinding struct {
	SchemaVersion        int    `json:"schema_version,omitempty"`
	ServerBuild          string `json:"server_build"`
	RulesID              string `json:"rules_id"`
	EngineContract       string `json:"engine_contract"`
	Policy               string `json:"policy"`
	UtilityVersion       string `json:"utility_version"`
	UtilityID            string `json:"utility_id"`
	RoleKind             string `json:"role_kind,omitempty"`
	RoleID               string `json:"role_id,omitempty"`
	PotentialID          string `json:"potential_id,omitempty"`
	DescriptorSHA        string `json:"descriptor_sha256,omitempty"`
	DefinitionSHA        string `json:"definition_sha256,omitempty"`
	GeneViewSHA          string `json:"gene_view_sha256,omitempty"`
	RolePurpose          string `json:"role_purpose,omitempty"`
	RoleSeries           string `json:"role_series,omitempty"`
	OutcomeAcceptanceSHA string `json:"outcome_acceptance_sha256,omitempty"`
	RoleArtifactSHA      string `json:"role_artifact_sha256,omitempty"`
	RoleAdmissionVersion string `json:"role_admission_version,omitempty"`
	PairBundleSHA        string `json:"pair_bundle_sha256,omitempty"`
	PairReceiptSHA       string `json:"pair_receipt_sha256,omitempty"`
	PairAdmissionSHA     string `json:"pair_admission_sha256,omitempty"`
	PairPlanSHA          string `json:"pair_plan_sha256,omitempty"`
	SafetyVersion        string `json:"safety_version,omitempty"`
}

func PreviewBehavior(value string) bool {
	return value == BehaviorBasicV2Preview || value == BehaviorStandardV2Preview
}

func (binding PreviewBinding) ValidFor(behavior string) bool {
	if binding.SchemaVersion == 2 {
		return binding.validRoleFor(behavior)
	}
	if binding.SchemaVersion != 0 && binding.SchemaVersion != 1 || binding.RoleKind != "" || binding.RoleID != "" || binding.PotentialID != "" || binding.DescriptorSHA != "" || binding.DefinitionSHA != "" || binding.GeneViewSHA != "" || binding.RolePurpose != "" || binding.RoleSeries != "" || binding.OutcomeAcceptanceSHA != "" || binding.RoleArtifactSHA != "" || binding.RoleAdmissionVersion != "" || binding.PairBundleSHA != "" || binding.PairReceiptSHA != "" || binding.PairPlanSHA != "" || binding.PairAdmissionSHA != "" || binding.SafetyVersion != "" {
		return false
	}
	if behavior == BehaviorBasicV2Preview && (binding.UtilityVersion != BasicPreviewUtilityVersion || binding.UtilityID != CanonicalBasicPreviewUtilityID) {
		return false
	}
	if behavior == BehaviorStandardV2Preview {
		if _, known := H11Coefficient(binding.UtilityVersion); !known && binding.UtilityVersion != StandardH12PreviewUtilityVersion && binding.UtilityVersion != StandardH13PreviewUtilityVersion && binding.UtilityVersion != StandardH14PreviewUtilityVersion && binding.UtilityVersion != StandardH15PreviewUtilityVersion && binding.UtilityVersion != StandardH16PreviewUtilityVersion && binding.UtilityVersion != StandardH17PreviewUtilityVersion {
			return false
		}
		// Keep the accepted20 identity guard. Other hashes are constructor-derived
		// and checked against the declared canonical definition by the registry
		// before admission/reconnect; ValidFor cannot observe that definition.
		if binding.UtilityVersion == StandardH11PreviewUtilityVersion && binding.UtilityID != CanonicalStandardH11PreviewUtilityID {
			return false
		}
	}

	if !PreviewBehavior(behavior) || binding.Policy != behavior || binding.UtilityVersion == "" || len(binding.UtilityVersion) > 64 || !strings.HasPrefix(binding.UtilityID, "utility-sha256:") || len(binding.UtilityID) != len("utility-sha256:")+64 {
		return false
	}
	_, err := hex.DecodeString(strings.TrimPrefix(binding.UtilityID, "utility-sha256:"))
	return err == nil
}

func (binding PreviewBinding) SameRules(other PreviewBinding) bool {
	if binding.SchemaVersion == 2 || other.SchemaVersion == 2 {
		return binding.SchemaVersion == 2 && other.SchemaVersion == 2 && binding.DescriptorSHA == other.DescriptorSHA && binding.ServerBuild == other.ServerBuild && binding.RulesID == other.RulesID && binding.EngineContract == other.EngineContract
	}
	return binding.ServerBuild == other.ServerBuild && binding.RulesID == other.RulesID && binding.EngineContract == other.EngineContract
}

func SupportedBehavior(value string) bool {
	switch value {
	case BehaviorCatalog, BehaviorGreedyV1, BehaviorBasicV1, BehaviorStandardV1, BehaviorAdvancedV1, BehaviorBasicV2Preview, BehaviorStandardV2Preview:
		return true
	default:
		return false
	}
}

type Assignment struct {
	Catalog           *CatalogBinding `json:"catalog,omitempty"`
	ID                string          `json:"id"`
	Generation        int64           `json:"generation"`
	ProfileID         string          `json:"profile_id"`
	RoomID            string          `json:"room_id"`
	SearchID          string          `json:"search_id"`
	NotBefore         time.Time       `json:"not_before"`
	Deadline          time.Time       `json:"deadline"`
	LeaseUntil        time.Time       `json:"lease_until"`
	Behavior          string          `json:"behavior"`
	Ticket            string          `json:"ticket"`
	Reason            string          `json:"reason"`
	MatchID           string          `json:"match_id"`
	PostMatchPurchase *Purchase       `json:"post_match_purchase,omitempty"`
	Preview           *PreviewBinding `json:"preview,omitempty"`
}

type Purchase struct {
	OperationID       string `json:"operation_id"`
	Kind              string `json:"kind"`
	Code              string `json:"code"`
	ExpectedPriceGold int64  `json:"expected_price_gold"`
}

type Dispatcher interface {
	Assign(context.Context, Assignment) error
	Cancel(context.Context, string) error
}

type Client struct {
	base  string
	token string
	http  *http.Client
}

func NewClient(rawURL, token string) (*Client, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("invalid bot service URL")
	}
	if token == "" {
		return nil, errors.New("bot control token required")
	}
	return &Client{base: strings.TrimRight(rawURL, "/"), token: token, http: &http.Client{Timeout: 2 * time.Second}}, nil
}

func (c *Client) Assign(ctx context.Context, assignment Assignment) error {
	return c.send(ctx, http.MethodPut, "/assignments/"+assignment.ID, assignment)
}
func (c *Client) Cancel(ctx context.Context, id string) error {
	return c.send(ctx, http.MethodDelete, "/assignments/"+id, nil)
}

func (c *Client) send(ctx context.Context, method, path string, value any) error {
	var body io.Reader
	if value != nil {
		encoded, err := json.Marshal(value)
		if err != nil {
			return err
		}
		body = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if assignment, ok := value.(Assignment); ok && PreviewBehavior(assignment.Behavior) {
			return fmt.Errorf("%w: %v", ErrPreviewUnavailable, err)
		}
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		var failure struct {
			Code string `json:"code"`
		}
		if json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&failure) == nil && failure.Code == "preview_incompatible" {
			return ErrPreviewIncompatible
		}
		if failure.Code == "preview_failed" {
			return ErrPreviewFailed
		}
		if failure.Code == "preview_unavailable" {
			return ErrPreviewUnavailable
		}
		if assignment, ok := value.(Assignment); ok && PreviewBehavior(assignment.Behavior) && resp.StatusCode >= 500 {
			return ErrPreviewUnavailable
		}
		return fmt.Errorf("bot service status %d", resp.StatusCode)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return nil
}
