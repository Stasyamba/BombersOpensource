package botbehavior

import "math"

// One versioned policy normalization, not a spiral game rule.
const SpiralPositionNormalizationUS int64 = 20_000_000

func spiralPositionValue(remaining int64) float64 {
	return float64(max(int64(0), min(remaining, SpiralPositionNormalizationUS))) / float64(SpiralPositionNormalizationUS)
}
func checkedSpiralSubtract(a, b int64) (int64, bool) {
	if b > 0 && a < math.MinInt64+b || b < 0 && a > math.MaxInt64+b {
		return 0, false
	}
	return a - b, true
}
func (board *adaptiveBoard) spiralPositionScore(score float64, depth int, goal Cell) float64 {
	weight := board.facts.utility.definition.Weights.SpiralPositionWeight
	if weight == 0 {
		return score
	}
	if score <= 0 || math.IsNaN(score) || math.IsInf(score, 0) || board.now < 0 || !adaptiveInside(board.start) || !adaptiveInside(goal) || depth <= 0 || depth >= adaptiveCells || board.self.Speed <= 0 || math.IsNaN(board.self.X) || math.IsNaN(board.self.Y) || math.IsInf(board.self.X, 0) || math.IsInf(board.self.Y, 0) {
		return score
	}
	selfClose := board.closing[adaptiveIndex(board.start)]
	goalClose := board.closing[adaptiveIndex(goal)]
	if selfClose <= 0 || goalClose <= 0 {
		return score
	}
	arrival := board.travelUS(depth, goal)
	if arrival < 0 {
		return score
	}
	selfRemaining, ok := checkedSpiralSubtract(selfClose, board.now)
	if !ok {
		return score
	}
	goalRemaining, ok := checkedSpiralSubtract(goalClose, board.now)
	if !ok {
		return score
	}
	goalRemaining, ok = checkedSpiralSubtract(goalRemaining, arrival)
	if !ok {
		return score
	}
	extra := float64(weight) * (spiralPositionValue(goalRemaining) - spiralPositionValue(selfRemaining))
	return score + extra
}
