package app

// MatchView is an immutable, recipient-specific game snapshot. Match owners
// construct a fresh value for each publication; transport serializes it and
// never passes the backing slices to a later world tick.
type MatchView struct {
	Phase         string
	Players       []MatchPlayerView
	Bombs         []MatchBombView
	Fires         []MatchFireView
	Tiles         []MatchTileView
	Winner        string
	MatchID       string
	AtUS          int64
	Sequence      uint64
	ArenaCode     string
	ServerEpochID string
	ProducedAtMS  int64
	Equipment     MatchEquipmentView
	Mines         []MatchMineView
	Smoke         []MatchSmokeView
	Spiral        MatchSpiralView
	PickupTotals  MatchPickupTotalsView
}

type MatchSpiralView struct {
	StartsAtUS int64
	Active     bool
}

type MatchPickupTotalsView struct {
	Capacity                 int
	PowerCells               int
	SpeedMilliCellsPerSecond int
	HealedHealth             int
	Gold                     int
	Collected                MatchPickupCollectionsView
}

type MatchPickupCollectionsView struct {
	Capacity, Range, Speed, Health, Gold int
}

type MatchPlayerView struct {
	BotType             string
	InvulnerableUntilUS int64
	Name                string
	PositionX           int64
	PositionY           int64
	Health              int
	Alive               bool
	ColorIndex          int
	ColorCode           string
	Cursor              uint64
	Held                []string
	Speed               int
	Carry               int64
	MaxHealth           int
	Charges             int
	Capacity            int
	Character           string
	Camouflage          bool
	Path                []MatchPathSegmentView
	PathComplete        bool
	AppliedCursor       uint64
	AppliedAtUS         int64
	OrdinaryPowerCells  int
	Level               int16
}

type MatchPathSegmentView struct {
	FromUS int64
	ToUS   int64
	FromX  int64
	FromY  int64
	ToX    int64
	ToY    int64
}

type MatchBombView struct {
	X     int
	Y     int
	Owner string
	Kind  string
}

type MatchItemUsesView struct {
	Total int
	Code  string
	Uses  int
}

type MatchActionResultView struct {
	Cursor uint64
	Error  string
}

type MatchEquipmentView struct {
	MineTriggers uint64
	Selected     string
	Items        []MatchItemUsesView
	Action       MatchActionResultView
}

type MatchMineView struct {
	X     int
	Y     int
	Own   bool
	Armed bool
}

type MatchSmokeView struct {
	ID          string
	X           int
	Y           int
	StartsAtUS  int64
	ExpiresAtUS int64
}

type FireConnections uint8

const (
	FireConnectUp FireConnections = 1 << iota
	FireConnectDown
	FireConnectLeft
	FireConnectRight
)

type MatchFireView struct {
	X, Y        int
	Connections FireConnections
	Center      bool
}

type MatchTileView struct {
	X     int
	Y     int
	Kind  string
	Bonus string
}
