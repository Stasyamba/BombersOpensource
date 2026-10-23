package botbehavior

import "math"

const PotentialNonlinearModelID = "candidate-potential-v2"

type potentialNonlinearHead struct {
	hidden  [4][11]float64
	output  [3][5]float64
	neutral bool
	id      string
}

// Units are logical requests at the existing residual boundary, not actions.
type PotentialNonlinearAudit struct {
	ResidualRequests [3]int
	HeadEvals        [3]int
	HeadBypass       [3]int
	V2EntryCalls     int
	V1Delegations    int
}

func (h *potentialNonlinearHead) delta(channel int, x [10]float64) float64 {
	var hidden [4]float64
	for i := range hidden {
		acc := h.hidden[i][0]
		for j, value := range x {
			product := float64(h.hidden[i][j+1] * value)
			acc = float64(acc + product)
		}
		hidden[i] = math.Tanh(acc)
	}
	acc := h.output[channel][0]
	for i, value := range hidden {
		product := float64(h.output[channel][i+1] * value)
		acc = float64(acc + product)
	}
	return math.Tanh(acc)
}

// Actual instantiated facts, not an intended CLI/header role.
func (facts PreviewFacts) NonlinearIdentity() (model, id string, neutral bool) {
	if facts.potential == nil || facts.potential.head == nil {
		return "", "", false
	}
	return PotentialNonlinearModelID, facts.potential.head.id, facts.potential.head.neutral
}
