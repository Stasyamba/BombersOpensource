//go:build integration

package botbehavior

import "sort"

// IntegrationPositionScore is detached engineering evidence, never an input
// to the policy. Degree inspection runs only in the tagged fixture path.
type IntegrationPositionScore struct {
	Error       string  `json:",omitempty"`
	Goal        Cell    `json:"goal"`
	Depth       int     `json:"depth"`
	Degree      int     `json:"degree"`
	Base        float64 `json:"base"`
	Score       float64 `json:"score"`
	Rank        int     `json:"rank"`
	Shortlisted bool    `json:"shortlisted"`
	OldBenefit  float64 `json:"old_benefit"`
	Benefit     float64 `json:"benefit"`
	Extra       float64 `json:"extra"`
	Confinement bool    `json:"confinement"`
}

type IntegrationCandidateAudit struct {
	Applicable  bool                       `json:"applicable"`
	Reason      string                     `json:"reason"`
	Urgent      bool                       `json:"urgent"`
	AttackScore float64                    `json:"attack_score"`
	BonusScore  float64                    `json:"bonus_score"`
	Root        Cell                       `json:"root"`
	RootTerms   IntegrationPositionScore   `json:"root_terms"`
	HasBonus    bool                       `json:"has_bonus"`
	Positions   []IntegrationPositionScore `json:"positions"`
}

// IntegrationCandidates shares the production goal builder and strict sort.
// It performs no Decide/path admission and changes no caller memory.
func (frame AdaptiveFrame) IntegrationCandidates(memory AdaptiveMemory) IntegrationCandidateAudit {
	board := frame.board
	board.rayPhysical = nil // detached diagnostics never change observed scoring cache
	audit := AdaptiveDiagnostics{}
	board.audit = &audit
	if frame.Urgent || !board.self.Alive || memory.RandomState == 0 || memory != (AdaptiveMemory{RandomState: memory.RandomState}) {
		return IntegrationCandidateAudit{Applicable: false, Reason: "requires_fresh_alive_nonurgent_memory", Urgent: frame.Urgent}
	}
	board.observeProgress(&memory, frame.Urgent)
	avoidPower := false
	for _, source := range board.sources {
		avoidPower = avoidPower || source.own
	}
	routes := board.routes(memory, avoidPower)
	bonus, positions := board.goalCandidates(routes, memory, frame.observation)
	result := IntegrationCandidateAudit{Applicable: true, Reason: "fresh_alive_nonurgent_scores_only", Urgent: frame.Urgent, HasBonus: bonus.goal >= 0, BonusScore: bonus.score}
	result.Root = board.start
	used := 1
	if result.HasBonus {
		used++
	}
	if board.self.Charges > 0 && !memory.BombPending && (memory.BombIssuedUS == 0 || board.now-memory.BombIssuedUS >= adaptiveConfirmUS) {
		result.AttackScore = board.attackUtility(board.start, frame.observation)
		if result.AttackScore > 0 {
			used++
		}
	}
	result.RootTerms = board.integrationSiteTerms(board.start, 0, 0, result.AttackScore, false)
	if result.RootTerms.Error != "" {
		result.Applicable = false
		result.Reason = "inspection_profile_error"
		return result
	}
	sort.SliceStable(positions, func(i, j int) bool { return positions[i].score > positions[j].score })
	for rank, candidate := range positions {
		cell := adaptiveCell(candidate.goal)
		degree := 0
		for _, direction := range directions {
			neighbor := advance(cell, direction)
			if adaptiveInside(neighbor) && !board.blocked[adaptiveIndex(neighbor)] && !board.bomb[adaptiveIndex(neighbor)] {
				degree++
			}
		}
		row := board.integrationSiteTerms(cell, routes.depth[candidate.goal], degree, candidate.score, rank < adaptiveCandidates-used)
		if row.Error != "" {
			result.Applicable = false
			result.Reason = "inspection_profile_error"
			return result
		}
		row.Base, row.Rank = candidate.baseScore, rank+1
		result.Positions = append(result.Positions, row)
	}
	return result
}

// Terms only, using the same scalar scorer; never a second Decide/argmax/path
// admission. The temporary zero coefficient recovers oldBenefit in this tagged
// diagnostic alone and cannot enter a controller's enabled registry.
func (board *adaptiveBoard) integrationSiteTerms(cell Cell, depth, degree int, score float64, shortlisted bool) IntegrationPositionScore {
	value, _ := board.actionSiteBenefit(cell)
	old := *board
	definition := old.facts.utility.Definition()
	definition.Weights.AttackRayConfinement = 0
	profile, err := NewUtilityProfile(definition)
	if err != nil {
		return IntegrationPositionScore{Goal: cell, Error: err.Error()}
	}
	old.facts.utility = profile
	before, _ := old.actionSiteBenefit(cell)
	extra := value - before
	return IntegrationPositionScore{Goal: cell, Depth: depth, Degree: degree, Score: score, Shortlisted: shortlisted, OldBenefit: before, Benefit: value, Extra: extra, Confinement: board.facts.utility.definition.Weights.AttackRayConfinement != 0 && extra == float64(board.facts.utility.definition.Weights.AttackRayConfinement)}
}
