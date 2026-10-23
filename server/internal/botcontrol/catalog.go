package botcontrol

const CatalogMode = "ordinary-catalog-v1"
const BehaviorCatalog = "catalog-v1"

// CatalogBinding is immutable for the assignment's entire lifetime. It binds
// the actual game's facts separately from the conservative controller envelope.
type CatalogBinding struct {
	Mode      string `json:"mode"`
	Catalog   string `json:"catalog"`
	Variant   string `json:"variant"`
	ModelID   string `json:"model_id"`
	LiveFacts string `json:"live_facts"`
	Envelope  string `json:"envelope"`
	Safety    string `json:"safety"`
}

func CatalogBehavior(behavior string, binding CatalogBinding) bool {
	return behavior == BehaviorCatalog || binding.Variant == "basic" && (behavior == BehaviorGreedyV1 || behavior == BehaviorBasicV1)
}
