package botbehavior

import "math"

// Only the tagged research admission can attach this detached value. There is
// no public setter and no production WS registration of arbitrary genomes.
type evolutionPreferences struct{ genes [4][8]float64 }

func evolutionMultipliers(genes [4][8]float64, features [7]float64, known bool) [4]float64 {
	m := [4]float64{1, 1, 1, 1}
	if !known {
		return m
	}
	for i, row := range genes {
		v := 1 + row[0]
		for j, x := range features {
			v += row[j+1] * x
		}
		m[i] = max(.25, min(4, v))
	}
	return m
}

func (board *adaptiveBoard) observeEvolution(player Player) {
	if board.facts.evolution == nil {
		return
	}
	if player.Name == "" || board.evolutionPlayers >= 4 || math.IsNaN(player.X) || math.IsNaN(player.Y) || math.IsInf(player.X, 0) || math.IsInf(player.Y, 0) {
		board.evolutionUnknown = true
		return
	}
	for _, name := range board.evolutionNames[:board.evolutionPlayers] {
		if name == player.Name {
			board.evolutionUnknown = true
		}
	}
	board.evolutionNames[board.evolutionPlayers] = player.Name
	board.evolutionPlayers++
	if player.Alive {
		board.evolutionAlive++
	}
}

func (board *adaptiveBoard) resolveEvolution(reachable int) {
	if board.facts.evolution == nil {
		return
	}
	p := board.self
	known := !board.evolutionUnknown && p.MaxHealth > 0 && p.Health >= 0 && p.Health <= p.MaxHealth && p.OrdinaryPowerCells >= 1 && p.Speed > 0 && p.Charges >= 0 && board.evolutionAlive >= 1 && board.evolutionAlive <= 4
	x := [7]float64{}
	if known {
		x = [7]float64{1 - float64(p.Health)/float64(p.MaxHealth), float64(p.OrdinaryPowerCells) / 17, float64(p.Speed) / (float64(p.Speed) + 1000), float64(p.Charges) / (float64(p.Charges) + 1), float64(board.evolutionAlive-1) / 3, float64(board.evolutionCrates) / 187, float64(reachable) / 187}
		for i, v := range x {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				known = false
			}
			x[i] = max(0, min(1, v))
		}
	}
	m := evolutionMultipliers(board.facts.evolution.genes, x, known)
	if board.audit != nil {
		if known {
			board.audit.Potential.ResolverApplied++
		} else {
			board.audit.Potential.ResolverNeutral++
		}
	}
	w := board.facts.utility.definition.Weights
	w.AttackEnemy *= m[0]
	w.AttackCrate *= m[1]
	w.Gold *= m[2]
	w.Speed *= m[2]
	w.Power *= m[2]
	w.Capacity *= m[2]
	w.PathPenalty *= m[3]
	board.effectiveWeights = &w
}

func (board *adaptiveBoard) scoringWeights() UtilityWeights {
	if board.effectiveWeights != nil {
		return *board.effectiveWeights
	}
	return board.facts.utility.definition.Weights
}
