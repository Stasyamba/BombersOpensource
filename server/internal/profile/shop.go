package profile

// ShopStage is monotonic UI metadata, separate from the economic profile version.
type ShopStage int16

const (
	ShopUnseen ShopStage = iota
	ShopShown
	ShopDismissed
)
