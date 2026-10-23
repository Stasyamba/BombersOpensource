package botbehavior

import "math"

// These versions freeze both arbitration and the scorer, not just JSON weights.
func StandardArbitrationUtilityDefinition() UtilityDefinition {
	d := BasicUtilityDefinition()
	d.PolicyID, d.Version = StandardV2Preview, StandardArbitrationUtilityVersion
	return d
}

func StandardContextUtilityDefinition() UtilityDefinition {
	d := BasicUtilityDefinition()
	d.PolicyID, d.Version = StandardV2Preview, StandardContextUtilityVersion
	return d
}

func (profile UtilityProfile) ContextCounterMode() string {
	if profile.PolicyID() != StandardV2Preview {
		return "disabled"
	}
	switch profile.Definition().Version {
	case StandardArbitrationUtilityVersion:
		return "A0"
	case StandardContextUtilityVersion:
		return "A1"
	default:
		return "disabled"
	}
}

type contextCell struct {
	neutral, protected, vulnerable bool
	injury                         float64
}

type contextIdentity struct {
	name         string
	cell         int
	contribution contextCell
	duplicate    bool
}

// A1 only: fixed public summaries, no persistent identity or future state.
type actionContext struct {
	cells      [adaptiveCells]contextCell
	identities [3]contextIdentity
	count      int
	selfCount  int
	invalid    bool
}

func (context *actionContext) observe(player Player, self string) {
	if player.Name == self {
		context.selfCount++
		context.invalid = context.invalid || context.selfCount > 1
		return
	}
	if !player.Alive || context.invalid {
		return
	}
	if context.count == len(context.identities) {
		context.invalid = true
		return
	}
	if math.IsNaN(player.X) || math.IsNaN(player.Y) || math.IsInf(player.X, 0) || math.IsInf(player.Y, 0) {
		context.invalid = true
		return
	}
	cell := Cell{X: resolveCell(player.X), Y: resolveCell(player.Y)}
	if !adaptiveInside(cell) {
		context.invalid = true
		return
	}
	index := adaptiveIndex(cell)
	identity := contextIdentity{name: player.Name, cell: index, contribution: contextContribution(player)}
	for i := range context.count {
		previous := &context.identities[i]
		if player.Name != "" && previous.name == player.Name {
			previous.duplicate, identity.duplicate = true, true
		}
	}
	context.identities[context.count] = identity
	context.count++
	context.rebuildCell(index)
	for _, previous := range context.identities[:context.count-1] {
		if identity.duplicate && previous.name == player.Name && previous.cell != index {
			context.rebuildCell(previous.cell)
		}
	}
}

func contextContribution(player Player) contextCell {
	if player.Name == "" || player.MaxHealth <= 0 || player.Health <= 0 || player.Health > player.MaxHealth {
		return contextCell{neutral: true}
	}
	if player.Invulnerable {
		return contextCell{protected: true}
	}
	return contextCell{vulnerable: true, injury: 1 - float64(player.Health)/float64(player.MaxHealth)}
}

// At most three stored contributions are revisited; no additional player/ray pass.
// Neutralize only duplicate IDs, preserving distinct occupants' MAX and activity.
func (context *actionContext) rebuildCell(index int) {
	var summary contextCell
	for _, identity := range context.identities[:context.count] {
		if identity.cell != index {
			continue
		}
		if identity.duplicate {
			summary.neutral = true
			continue
		}
		summary.neutral = summary.neutral || identity.contribution.neutral
		summary.protected = summary.protected || identity.contribution.protected
		summary.vulnerable = summary.vulnerable || identity.contribution.vulnerable
		summary.injury = max(summary.injury, identity.contribution.injury)
	}
	context.cells[index] = summary
}

func (board *adaptiveBoard) contextEnemyBenefit(index, depth int) (float64, bool) {
	base := board.facts.utility.definition.Weights.AttackEnemy
	if board.context == nil || board.context.invalid || depth < 0 {
		return base, false
	}
	summary := board.context.cells[index]
	if !summary.neutral && !summary.protected && !summary.vulnerable {
		return base, false
	}
	var value float64
	active := false
	if summary.neutral {
		value = base
	}
	if summary.protected {
		protected := base
		if board.facts.definition.ImmunityUS > board.facts.definition.Explosions.ReadinessUS {
			protected *= 1 - .25/(1+float64(depth))
			active = true
		}
		value = max(value, protected)
	}
	if summary.vulnerable {
		value = max(value, base*(1+(.5+summary.injury)/(1+float64(depth))))
		active = active || summary.injury > 0
	}
	return value, active
}

func (board *adaptiveBoard) keepContextAttack(c, bonus adaptiveCandidate, memory AdaptiveMemory, rootTried bool) bool {
	if board.facts.utility.ContextCounterMode() == "disabled" || c.action != "position" || c.goal < 0 || bonus.goal < 0 {
		return false
	}
	return c.enemyHit && board.self.Charges > 0 && !memory.BombPending && !rootTried &&
		c.score > bonus.score && bonus.score > 0 && board.tiles[bonus.goal].Bonus != "heal"
}
