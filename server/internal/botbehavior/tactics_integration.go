//go:build integration

package botbehavior

// IntegrationFactors removes one tactical factor before selection. It never
// changes public stock, profile, safety or the profile's node budget.
type IntegrationFactors struct {
	ExcludedWeapon     string
	MaxDepth           int
	NoSpiral           bool
	NoBonus            bool
	NoRouteReuse       bool
	LegacyRouteStorage bool
}

func IntegrationDecideProfile(o Observation, m Memory, profile Profile, factors IntegrationFactors) (Intent, Memory) {
	cfg := configFor(profile)
	cfg.excludedWeapon = factors.ExcludedWeapon
	if factors.MaxDepth > 0 {
		cfg.depth = min(cfg.depth, factors.MaxDepth)
	}
	cfg.noSpiral, cfg.noBonus = factors.NoSpiral, factors.NoBonus
	cfg.noRouteReuse = factors.NoRouteReuse
	cfg.legacyRouteStorage = factors.LegacyRouteStorage
	return decideProfileConfigured(o, m, profile, cfg)
}

func IntegrationAuditDecisionQueries(o Observation, m Memory, p Profile) []RouteQueryRecord {
	records := []RouteQueryRecord{}
	cfg := configFor(p)
	cfg.queryAudit = &records
	_, _ = decideProfileConfigured(o, m, p, cfg)
	return records
}

func IntegrationDecisionWithQueryAudit(o Observation, m Memory, p Profile, noReuse bool) (Intent, Memory, []RouteQueryRecord) {
	records := []RouteQueryRecord{}
	cfg := configFor(p)
	cfg.noRouteReuse = noReuse
	cfg.queryAudit = &records
	i, next := decideProfileConfigured(o, m, p, cfg)
	return i, next, records
}

func IntegrationReferenceLabelVectorEqual(o Observation) bool {
	self, found := selfPlayer(o)
	if !found {
		return false
	}
	current := Cell{resolveCell(self.X), resolveCell(self.Y)}
	a := newField(o)
	a.addPublicHazards(o)
	b := newField(o)
	b.addPublicHazards(o)
	b.legacyRouteStorage = true
	x := a.reachable(current, self, "", 0, Cell{}, false)
	y := b.reachable(current, self, "", 0, Cell{}, false)
	if len(x) != len(y) {
		return false
	}
	for index := range x {
		left, right := x[index], y[index]
		if left.cell != right.cell || left.depth != right.depth || left.parent != right.parent || left.elapsedUS != right.elapsedUS || left.powerMask != right.powerMask || left.firstDirection() != right.firstDirection() {
			return false
		}
	}
	return true
}

type IntegrationRouteProof struct {
	Self         Player
	AtUS         int64
	ClosingAtUS  int64
	Path         []Cell
	Safe         bool
	UrgentEscape bool
	FullRetreat  bool
	ETAUS        int64
	RivalETAUS   int64
	RivalHasPath bool
}

// Read-only fixture prerequisite through the existing common search, using
// only the ordinary decoded public observation and its frozen threat model.
func IntegrationStableEscape(o Observation) (string, bool) {
	self, found := selfPlayer(o)
	if !found {
		return "", false
	}
	field := newField(o)
	field.addPublicHazards(o)
	next, safe := field.findEscape(Cell{resolveCell(self.X), resolveCell(self.Y)}, len(field.tiles), self, "", &Memory{}, true, nil, 0)
	return next.name, safe
}

func IntegrationReachableStateCount(o Observation) int {
	self, found := selfPlayer(o)
	if !found {
		return 0
	}
	field := newField(o)
	field.addPublicHazards(o)
	return len(field.reachable(Cell{resolveCell(self.X), resolveCell(self.Y)}, self, "", 0, Cell{}, false))
}

// IntegrationProveRoute exposes the existing common safety predicates only
// for controlled fixture prerequisites. It does not select or execute a tactic.
func IntegrationProveRoute(o Observation, goal Cell) IntegrationRouteProof {
	self, found := selfPlayer(o)
	proof := IntegrationRouteProof{Self: self, AtUS: o.AtUS}
	if !found {
		return proof
	}
	field := newField(o)
	field.addPublicHazards(o)
	current := Cell{resolveCell(self.X), resolveCell(self.Y)}
	_, proof.UrgentEscape = field.spiralEscape(current, self, &Memory{})
	proof.ClosingAtUS = field.spiralAt[goal]
	proof.FullRetreat = field.canBombFrom(goal, current, self)
	routes := field.reachable(current, self, "", 0, Cell{}, false)
	for index, route := range routes {
		if route.cell != goal {
			continue
		}
		proof.Safe = field.physicalDanger(self) == 0 && !field.imminentDanger(self, route.firstDirection())
		proof.ETAUS = route.elapsedUS
		for cursor := index; cursor >= 0; cursor = routes[cursor].parent {
			cell := routes[cursor].cell
			proof.Path = append(proof.Path, cell)
			proof.Safe = proof.Safe && field.safe(cell) && field.safeThrough(cell, o.AtUS+route.elapsedUS+spiralLookaheadUS)
		}
		for left, right := 0, len(proof.Path)-1; left < right; left, right = left+1, right-1 {
			proof.Path[left], proof.Path[right] = proof.Path[right], proof.Path[left]
		}
		for _, other := range o.Players {
			if !other.Alive || other.Name == o.Self {
				continue
			}
			otherAt := Cell{resolveCell(other.X), resolveCell(other.Y)}
			for _, otherRoute := range field.reachable(otherAt, other, "", 0, Cell{}, false) {
				if otherRoute.cell == goal && (!proof.RivalHasPath || otherRoute.elapsedUS < proof.RivalETAUS) {
					proof.RivalHasPath, proof.RivalETAUS = true, otherRoute.elapsedUS
				}
			}
		}
		return proof
	}
	return proof
}
