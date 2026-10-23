package botclient

// PublicFrame is the existing decoded public wire contract, without World access.
// Its slices are immutable while ObserveFrame executes; the controller does not retain them.
type PublicFrame struct {
	MatchID       string `json:"match_id"`
	Type          string `json:"type"`
	Phase         string `json:"phase"`
	AtUS          int64  `json:"at_us"`
	Sequence      uint64 `json:"sequence"`
	ServerEpochID string `json:"server_epoch_id"`
	Spiral        struct {
		StartsAtUS int64 `json:"starts_at_us"`
		Active     bool  `json:"active"`
	} `json:"spiral"`
	Equipment struct {
		Items []struct {
			Code string `json:"code"`
			Uses int    `json:"uses"`
		} `json:"items"`
	} `json:"equipment"`
	Players []PublicPlayer `json:"players"`
	Bombs   []PublicBomb   `json:"bombs"`
	Fires   []PublicCell   `json:"fires"`
	Mines   []PublicMine   `json:"mines"`
	Smoke   []PublicSmoke  `json:"smoke"`
	Tiles   []PublicTile   `json:"tiles"`
}

type PublicPlayer = struct {
	Name                string `json:"name"`
	X, Y                float64
	Alive               bool     `json:"alive"`
	Held                []string `json:"held"`
	Health              int      `json:"health"`
	MaxHealth           int      `json:"max_health"`
	Speed               int      `json:"speed"`
	Camouflage          bool     `json:"camouflage"`
	Charges             int      `json:"charges"`
	OrdinaryPowerCells  int      `json:"ordinary_power_cells"`
	Cursor              uint64   `json:"cursor"`
	AppliedCursor       uint64   `json:"applied_cursor"`
	InvulnerableUntilUS int64    `json:"invulnerable_until_us"`
	Character           string   `json:"character"`
}

type PublicBomb = struct {
	X, Y  int
	Kind  string `json:"kind"`
	Owner string `json:"owner"`
}

type PublicMine = struct {
	X, Y    int
	Opacity float64 `json:"opacity"`
}

type PublicSmoke = struct {
	X, Y        int
	ExpiresAtUS int64 `json:"expires_at_us"`
}

type PublicTile = struct {
	X, Y  int
	Kind  string `json:"kind"`
	Bonus string `json:"bonus"`
}

type PublicCell = struct{ X, Y int }
