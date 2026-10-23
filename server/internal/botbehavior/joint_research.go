//go:build botresearch

package botbehavior

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/rules"
)

const JointResearchProtocol = "joint-utility-research-v1"
const JointResearchPlanSHA = "2624e192b83e0e1da283507f25c206fadbc38bef141f27d4dd408752f8674d4e"

type JointResearchRow struct {
	Name       string            `json:"name"`
	Signs      [6]int            `json:"signs"`
	Definition UtilityDefinition `json:"definition"`
	UtilityID  string            `json:"utility_id"`
}
type JointResearchTable struct {
	Protocol        string              `json:"protocol"`
	PlanSHA         string              `json:"plan_sha"`
	Rows            [8]JointResearchRow `json:"rows"`
	BoundaryControl JointResearchRow    `json:"boundary_control"`
	TableHash       string              `json:"table_hash"`
}

// Every call returns detached immutable scalar values. No dynamic registration,
// caller override or ninth research-game candidate exists.
func JointResearchDefinitions() (JointResearchTable, error) {
	signs := [8][6]int{{-1, -1, -1, 1, 1, 1}, {-1, -1, 1, 1, -1, -1}, {-1, 1, -1, -1, 1, -1}, {-1, 1, 1, -1, -1, 1}, {1, -1, -1, -1, -1, 1}, {1, -1, 1, -1, 1, -1}, {1, 1, -1, 1, -1, -1}, {1, 1, 1, 1, 1, 1}}
	table := JointResearchTable{Protocol: JointResearchProtocol, PlanSHA: JointResearchPlanSHA}
	for i, row := range signs {
		d := jointResearchBaseline()
		if row[0] > 0 {
			d.Weights.Gold = 45
			d.Weights.Speed = 140
			d.Weights.Power = 140
			d.Weights.Capacity = 140
			d.Weights.Heal = 180
		}
		if row[1] > 0 {
			d.Weights.AttackEnemy = 240
			d.Weights.AttackCrate = 90
		}
		d.Weights.PathPenalty = 1
		if row[2] > 0 {
			d.Weights.PathPenalty = 4
		}
		d.Weights.BonusStickiness = 0
		d.Weights.PositionStickiness = 0
		if row[3] > 0 {
			d.Weights.BonusStickiness = 8
			d.Weights.PositionStickiness = 6
		}
		d.Weights.RivalRaceMarginSeconds = .6
		d.Weights.RivalRaceDistanceCells = 3
		if row[4] > 0 {
			d.Weights.RivalRaceMarginSeconds = 0
			d.Weights.RivalRaceDistanceCells = 6
		}
		if row[5] > 0 {
			d.Weights.NearEnemyBonusOverrideDepth = 3
		}
		p, err := NewUtilityProfile(d)
		if err != nil {
			return JointResearchTable{}, err
		}
		table.Rows[i] = JointResearchRow{Name: []string{"R01", "R02", "R03", "R04", "R05", "R06", "R07", "R08"}[i], Signs: row, Definition: d, UtilityID: p.ID()}
	}
	control := jointResearchBaseline()
	p, err := NewUtilityProfile(control)
	if err != nil {
		return JointResearchTable{}, err
	}
	table.BoundaryControl = JointResearchRow{Name: "R00", Definition: control, UtilityID: p.ID()}
	raw, err := json.Marshal(table.Rows)
	if err != nil {
		return JointResearchTable{}, err
	}
	sum := sha256.Sum256(raw)
	table.TableHash = hex.EncodeToString(sum[:])
	return table, nil
}
func jointResearchBaseline() UtilityDefinition {
	d := BasicUtilityDefinition()
	d.PolicyID, d.Version = StandardV2Preview, StandardH12UtilityVersion
	return d
}

func JointResearchResolve(name string, definition UtilityDefinition, id string, allowBoundary bool) (UtilityProfile, error) {
	table, err := JointResearchDefinitions()
	if err != nil {
		return UtilityProfile{}, err
	}
	for _, row := range table.Rows {
		if row.Name == name && row.Definition == definition && row.UtilityID == id {
			return NewUtilityProfile(definition)
		}
	}
	if allowBoundary && name == "R00" && table.BoundaryControl.Definition == definition && table.BoundaryControl.UtilityID == id {
		return NewUtilityProfile(definition)
	}
	return UtilityProfile{}, ErrUtilityProfile
}

// Tagged facts are constructed directly for the requested Standard policy,
// never by cross-policy WithUtilityProfile or relaxed public registry admission.
func JointResearchFacts(descriptor PreviewDescriptor, expectedBuild, name string, definition UtilityDefinition, id string, allowBoundary bool) (PreviewFacts, error) {
	profile, err := JointResearchResolve(name, definition, id, allowBoundary)
	if err != nil {
		return PreviewFacts{}, err
	}
	if expectedBuild == "" || expectedBuild == "development" || descriptor.ServerBuild != expectedBuild || descriptor.EngineContract != PreviewEngineContract || descriptor.ContentVersion != "content-05" || descriptor.RulesID != PreviewRulesID || descriptor.Policy != profile.PolicyID() || descriptor.SupportedLoadout != "joe/G0" {
		return PreviewFacts{}, ErrPreviewCompatibility
	}
	snapshot, err := rules.New(descriptor.Definition)
	if err != nil || snapshot.ID() != PreviewRulesID {
		return PreviewFacts{}, ErrPreviewCompatibility
	}
	return PreviewFacts{definition: snapshot.Definition(), utility: profile, valid: true}, nil
}
