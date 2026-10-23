package botbehavior

import "math"

const potentialUnit = 140.0 // canonical A0 AttackEnemy, not an empty-cell preference
const (
	potentialCurrent = iota
	potentialHeal
	potentialMove
	potentialBonus
	potentialBomb
)

type potentialPreferences struct {
	local [3][10]float64
	head  *potentialNonlinearHead
}

func (p *potentialPreferences) legacy() bool {
	if p.head != nil && !p.head.neutral {
		return false
	}
	for _, row := range p.local {
		for _, x := range row {
			if x != 0 {
				return false
			}
		}
	}
	return true
}

type PotentialCommitment struct {
	Valid, Productive bool
	Kind              int
	Goal              Cell
	Bonus             string
}
type PotentialAudit struct {
	ResolverApplied, ResolverNeutral                                                   int
	EmptyMove, ProductiveMove                                                          int
	Fresh, Urgent, Legacy, Invalid, Excluded, BudgetWait, Scored, Completed, Cancelled int
	Selected                                                                           [5]int
	Nonlinear                                                                          PotentialNonlinearAudit
}

type potentialSite struct {
	features     [10]float64
	benefit, phi float64
	known        bool
}
type potentialTarget struct {
	name             string
	cell             int
	x, y             float64
	injury           float64
	protected, valid bool
}
type potentialBoard struct {
	sites   [adaptiveCells]potentialSite
	targets [3]potentialTarget
	count   int
	valid   bool
}

func (board *adaptiveBoard) preparePotential(routes adaptiveRoutes) potentialBoard {
	p := potentialBoard{valid: true}
	names := map[string]bool{}
	self := board.self
	if self.MaxHealth <= 0 || self.Health < 0 || self.Health > self.MaxHealth || self.Charges < 0 || board.evolutionUnknown {
		p.valid = false
		return p
	}
	for _, player := range board.potentialObservation.Players {
		if player.Name == "" || names[player.Name] {
			p.valid = false
			return p
		}
		names[player.Name] = true
		if player.Name == board.potentialObservation.Self || !player.Alive {
			continue
		}
		if p.count == 3 || math.IsNaN(player.X) || math.IsInf(player.X, 0) || math.IsNaN(player.Y) || math.IsInf(player.Y, 0) {
			p.valid = false
			return p
		}
		cell := Cell{resolveCell(player.X), resolveCell(player.Y)}
		if !adaptiveInside(cell) {
			p.valid = false
			return p
		}
		target := potentialTarget{name: player.Name, cell: adaptiveIndex(cell), x: player.X, y: player.Y, protected: player.Invulnerable,
			valid: player.MaxHealth > 0 && player.Health > 0 && player.Health <= player.MaxHealth}
		if target.valid {
			target.injury = 1 - float64(player.Health)/float64(player.MaxHealth)
		}
		p.targets[p.count] = target
		p.count++
	}
	weights := board.scoringWeights()
	// One bounded existing geometry/ray pass, including root, independent of charges.
	for _, index := range routes.order {
		cell := adaptiveCell(index)
		site := potentialSite{known: board.present[index] && potentialTileKnown(board.tiles[index].Kind)}
		switch board.tiles[index].Bonus {
		case "gold":
			site.features[0] = 1
		case "speed":
			site.features[1] = 1
		case "power":
			site.features[2] = 1
		case "capacity":
			site.features[3] = 1
		}
		hits := [3]bool{}
		crates := 0
		visits := board.walkRay(cell, board.self.OrdinaryPowerCells, func(at int) {
			if !board.present[at] || !potentialTileKnown(board.tiles[at].Kind) {
				site.known = false
				return
			}
			if board.tiles[at].Kind == "crate" {
				crates++
				site.benefit = max(site.benefit, weights.AttackCrate)
			}
			for i := 0; i < p.count; i++ {
				if p.targets[i].cell == at {
					hits[i] = true
					site.benefit = max(site.benefit, weights.AttackEnemy)
				}
			}
		})
		if board.audit != nil {
			board.audit.ActionSites++
			board.audit.SiteRayVisits += visits
		}
		hit, protected := 0, 0
		injury := 0.0
		for i := 0; i < p.count; i++ {
			if hits[i] {
				hit++
				if !p.targets[i].valid {
					site.known = false
				}
				injury += p.targets[i].injury
				if p.targets[i].protected {
					protected++
				}
			}
		}
		site.features[4] = float64(hit) / 3
		site.features[5] = float64(crates) / 4
		if hit > 0 {
			site.features[6] = injury / float64(hit)
			site.features[7] = float64(protected) / float64(hit)
		}
		open := 0
		for _, direction := range directions {
			next := advance(cell, direction)
			if !adaptiveInside(next) {
				continue
			}
			at := adaptiveIndex(next)
			if !board.present[at] || !potentialTileKnown(board.tiles[at].Kind) {
				site.known = false
				continue
			}
			if passable(board.tiles[at].Kind) && !board.bomb[at] {
				open++
			}
		}
		site.features[8] = float64(open) / 4
		site.features[9] = 1
		for i := 0; i < p.count; i++ {
			distance := (math.Abs(float64(cell.X)-p.targets[i].x) + math.Abs(float64(cell.Y)-p.targets[i].y)) / float64(adaptiveWidth+adaptiveHeight-2)
			site.features[9] = min(site.features[9], distance)
		}
		for i, x := range site.features {
			if math.IsNaN(x) || math.IsInf(x, 0) {
				site.known = false
			}
			site.features[i] = max(0, min(1, x))
		}
		site.phi = site.benefit/potentialUnit + board.potentialResidual(1, site.features)
		p.sites[index] = site
	}
	return p
}
func (board *adaptiveBoard) potentialResidual(row int, features [10]float64) float64 {
	h := board.facts.potential.head
	if receiver := board.nonlinearReceiver; receiver != nil {
		receiver.ResidualRequests[row]++
		if h.neutral {
			receiver.HeadBypass[row]++
		} else {
			receiver.HeadEvals[row]++
		}
	}
	v := 0.0
	for i, x := range features {
		v += board.facts.potential.local[row][i] * x
	}
	if h != nil && !h.neutral {
		return v + h.delta(row, features)
	}
	return v
}

func potentialTileKnown(kind string) bool {
	switch kind {
	case "floor", "visible_bonus", "crate", "destroying_crate", "hard_wall", "deadly_wall":
		return true
	}
	return false
}
