//go:build integration

package botbehavior

import (
	"math"
	"sort"
)

type IntegrationSiteEntry struct {
	Goal                           Cell
	Depth                          int
	Manhattan, Benefit, Stickiness float64
	OldScore, NewScore             float64
	EnemyHit, CrateHit             bool
	Targets                        []Cell
}
type IntegrationSiteRanking struct {
	Pool, Score             string
	Members, Positive, TopK []Cell
}
type IntegrationActionSiteAudit struct {
	Applicable    bool
	Reason        string
	Universe      []IntegrationSiteEntry
	Rankings      []IntegrationSiteRanking
	CurrentAttack float64
	BonusGoal     Cell
	BonusScore    float64
	HasBonus      bool
	SiteRayVisits int
}

// IntegrationActionSitePool compares archived schema1 scoring with schema2 on
// one unchanged public input/reachability map. It never executes Decide/World.
func (frame AdaptiveFrame) IntegrationActionSitePool(memory AdaptiveMemory) IntegrationActionSiteAudit {
	board := frame.board
	if frame.Urgent || !board.self.Alive || memory != (AdaptiveMemory{RandomState: memory.RandomState}) || memory.RandomState == 0 {
		return IntegrationActionSiteAudit{Reason: "initial fresh alive nonurgent input only; archived cycle raw required"}
	}
	avoidPower := false
	for _, source := range board.sources {
		avoidPower = avoidPower || source.own
	}
	routes := board.routes(memory, avoidPower)
	result := IntegrationActionSiteAudit{Applicable: true, Reason: "setup-only 2x2; old pool before net cutoff/topK; archived schema1 values28/1/32", Universe: []IntegrationSiteEntry{}}
	result.CurrentAttack, _ = board.actionSiteBenefit(board.start)
	bonus, _ := board.goalCandidates(routes, memory, frame.observation)
	result.HasBonus = bonus.goal >= 0
	if result.HasBonus {
		result.BonusGoal = adaptiveCell(bonus.goal)
		result.BonusScore = bonus.score
	}
	used := 1
	if bonus.goal >= 0 {
		used++
	}
	if result.CurrentAttack > 0 && !memory.BombPending {
		used++
	}
	for _, goal := range routes.order {
		if goal == adaptiveIndex(board.start) || board.potential(goal) > 0 || board.blocked[goal] || board.bomb[goal] {
			continue
		}
		cell := adaptiveCell(goal)
		oldValue := float64(0)
		proximity := float64(0)
		for _, rival := range frame.observation.Players {
			if rival.Alive && rival.Name != frame.observation.Self {
				distance := math.Abs(rival.X-float64(cell.X)) + math.Abs(rival.Y-float64(cell.Y))
				proximity = max(proximity, 28-distance)
			}
		}
		oldValue = proximity
		for _, direction := range directions {
			adjacent := advance(cell, direction)
			if adaptiveInside(adjacent) && board.tiles[adaptiveIndex(adjacent)].Kind == "crate" {
				oldValue = max(oldValue, 32)
			}
		}
		benefit, visits := board.actionSiteBenefit(cell)
		result.SiteRayVisits += visits
		e := IntegrationSiteEntry{Goal: cell, Depth: routes.depth[goal], Manhattan: proximity, Benefit: benefit}
		if memory.GoalValid && memory.Goal == cell {
			e.Stickiness = 3
		}
		e.OldScore = oldValue - 2*float64(e.Depth) + e.Stickiness
		e.NewScore = benefit - 2*float64(e.Depth) + e.Stickiness
		board.walkRay(cell, board.self.OrdinaryPowerCells, func(index int) {
			if board.enemy[index] {
				e.EnemyHit = true
				e.Targets = append(e.Targets, adaptiveCell(index))
			}
			if board.tiles[index].Kind == "crate" {
				e.CrateHit = true
				e.Targets = append(e.Targets, adaptiveCell(index))
			}
		})
		result.Universe = append(result.Universe, e)
	}
	for _, newPool := range []bool{false, true} {
		for _, newScore := range []bool{false, true} {
			ranking := IntegrationSiteRanking{Pool: "old", Score: "old", Members: []Cell{}, Positive: []Cell{}, TopK: []Cell{}}
			if newPool {
				ranking.Pool = "new"
			}
			if newScore {
				ranking.Score = "new"
			}
			entries := []IntegrationSiteEntry{}
			for _, e := range result.Universe {
				if newPool && (board.self.Charges <= 0 || memory.BombPending || e.Benefit <= 0) {
					continue
				}
				ranking.Members = append(ranking.Members, e.Goal)
				score := e.OldScore
				if newScore {
					score = e.NewScore
				}
				if score > 0 {
					entries = append(entries, e)
				}
			}
			sort.SliceStable(entries, func(i, j int) bool {
				if newScore {
					return entries[i].NewScore > entries[j].NewScore
				}
				return entries[i].OldScore > entries[j].OldScore
			})
			for i, e := range entries {
				ranking.Positive = append(ranking.Positive, e.Goal)
				if i < adaptiveCandidates-used {
					ranking.TopK = append(ranking.TopK, e.Goal)
				}
			}
			result.Rankings = append(result.Rankings, ranking)
		}
	}
	return result
}
