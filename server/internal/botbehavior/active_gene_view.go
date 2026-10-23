package botbehavior

// Admission metadata is separate from canonical policy and public observation.
const PotentialActiveViewVersion = "potential-active-gene-view-v1"

type PotentialFrozenGene struct {
	Index int     `json:"index"`
	Value float64 `json:"value"`
}

// This is admission metadata only. It never enters a controller or observation.
type PotentialActiveView struct {
	Version   string                `json:"version"`
	ModelID   string                `json:"model_id"`
	Layout    string                `json:"model_layout"`
	Dimension int                   `json:"full_dimension"`
	Active    []int                 `json:"active_indices"`
	Bounds    [][]float64           `json:"bounds"`
	Frozen    []PotentialFrozenGene `json:"frozen"`
}
