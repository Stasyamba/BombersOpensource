package transport

import (
	"encoding/json"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
	"github.com/Stasyamba/BombersOpensource/server/internal/botcontrol"
)

// EncodeMatchView is the sole game-snapshot JSON encoder. App publishes only
// immutable typed views; all protocol field names and omission rules live here.
func EncodeMatchView(value app.MatchView) ([]byte, error) {
	return json.Marshal(matchResponseFromApp(value))
}

type matchResponse struct {
	ProtocolVersion int               `json:"protocol_version"`
	Type            string            `json:"type"`
	Phase           string            `json:"phase"`
	Players         []matchPlayer     `json:"players"`
	Bombs           []matchBomb       `json:"bombs"`
	Fires           []matchFire       `json:"fires"`
	Tiles           []matchTile       `json:"tiles"`
	Winner          string            `json:"winner,omitempty"`
	MatchID         string            `json:"match_id"`
	AtUS            int64             `json:"at_us"`
	Sequence        uint64            `json:"sequence"`
	ArenaCode       string            `json:"arena_code"`
	ServerEpochID   string            `json:"server_epoch_id,omitempty"`
	ProducedAtMS    int64             `json:"produced_at_ms,omitempty"`
	Equipment       matchEquipment    `json:"equipment"`
	Mines           []matchMine       `json:"mines"`
	Smoke           []matchSmoke      `json:"smoke"`
	Spiral          matchSpiral       `json:"spiral"`
	PickupTotals    matchPickupTotals `json:"pickup_totals"`
}

type matchSpiral struct {
	StartsAtUS int64 `json:"starts_at_us"`
	Active     bool  `json:"active"`
}

type matchPickupTotals struct {
	Capacity                 int                    `json:"capacity"`
	PowerCells               int                    `json:"power_cells"`
	SpeedMilliCellsPerSecond int                    `json:"speed_milli_cells_per_second"`
	HealedHealth             int                    `json:"healed_health"`
	Gold                     int                    `json:"gold"`
	Collected                matchPickupCollections `json:"collected"`
}

type matchPickupCollections struct {
	Capacity int `json:"capacity"`
	Range    int `json:"range"`
	Speed    int `json:"speed"`
	Health   int `json:"health"`
	Gold     int `json:"gold"`
}

type matchPlayer struct {
	BotType             string             `json:"bot_type,omitempty"`
	InvulnerableUntilUS int64              `json:"invulnerable_until_us"`
	Name                string             `json:"name"`
	X                   float64            `json:"x"`
	Y                   float64            `json:"y"`
	Health              int                `json:"health"`
	Alive               bool               `json:"alive"`
	Color               string             `json:"color"`
	ColorCode           string             `json:"color_code"`
	Cursor              uint64             `json:"cursor"`
	Held                []string           `json:"held"`
	Speed               int                `json:"speed"`
	Carry               int64              `json:"carry"`
	MaxHealth           int                `json:"max_health"`
	Charges             int                `json:"charges"`
	Capacity            int                `json:"capacity"`
	Character           string             `json:"character"`
	Camouflage          bool               `json:"camouflage"`
	Path                []matchPathSegment `json:"path"`
	PathComplete        bool               `json:"path_complete"`
	AppliedCursor       uint64             `json:"applied_cursor"`
	AppliedAtUS         int64              `json:"applied_at_us"`
	OrdinaryPowerCells  int                `json:"ordinary_power_cells"`
	Level               int16              `json:"level"`
}

type matchPathSegment struct {
	FromUS int64 `json:"from_us"`
	ToUS   int64 `json:"to_us"`
	FromX  int64 `json:"from_x"`
	FromY  int64 `json:"from_y"`
	ToX    int64 `json:"to_x"`
	ToY    int64 `json:"to_y"`
}

type matchBomb struct {
	X     int    `json:"x"`
	Y     int    `json:"y"`
	Owner string `json:"owner"`
	Kind  string `json:"kind"`
}

type matchItemUses struct {
	Total int    `json:"total"`
	Code  string `json:"code"`
	Uses  int    `json:"uses"`
}

type matchActionResult struct {
	Cursor uint64 `json:"cursor"`
	Error  string `json:"error,omitempty"`
}

type matchEquipment struct {
	MineTriggers uint64            `json:"mine_triggers,omitempty"`
	Selected     string            `json:"selected"`
	Items        []matchItemUses   `json:"items"`
	Action       matchActionResult `json:"action"`
}

type matchMine struct {
	X       int     `json:"x"`
	Y       int     `json:"y"`
	Opacity float64 `json:"opacity"`
}

type matchSmoke struct {
	ID          string `json:"id"`
	X           int    `json:"x"`
	Y           int    `json:"y"`
	StartsAtUS  int64  `json:"starts_at_us"`
	ExpiresAtUS int64  `json:"expires_at_us"`
}

type matchFire struct {
	X      int    `json:"x"`
	Y      int    `json:"y"`
	Sprite string `json:"sprite"`
}

type matchTile struct {
	X     int    `json:"x"`
	Y     int    `json:"y"`
	Kind  string `json:"kind"`
	Bonus string `json:"bonus,omitempty"`
}

func matchResponseFromApp(value app.MatchView) matchResponse {
	result := matchResponse{ProtocolVersion: 1, Type: "snapshot", Phase: value.Phase, Players: matchPlayers(value.Players), Bombs: matchBombs(value.Bombs), Fires: matchFires(value.Fires), Tiles: matchTiles(value.Tiles), Winner: value.Winner, MatchID: value.MatchID, AtUS: value.AtUS, Sequence: value.Sequence, ArenaCode: value.ArenaCode, ServerEpochID: value.ServerEpochID, ProducedAtMS: value.ProducedAtMS, Equipment: matchEquipmentFromApp(value.Equipment), Mines: matchMines(value.Mines), Smoke: matchSmokeViews(value.Smoke), Spiral: matchSpiral{StartsAtUS: value.Spiral.StartsAtUS, Active: value.Spiral.Active}, PickupTotals: matchPickupTotals{Capacity: value.PickupTotals.Capacity, PowerCells: value.PickupTotals.PowerCells, SpeedMilliCellsPerSecond: value.PickupTotals.SpeedMilliCellsPerSecond, HealedHealth: value.PickupTotals.HealedHealth, Gold: value.PickupTotals.Gold, Collected: matchPickupCollections{Capacity: value.PickupTotals.Collected.Capacity, Range: value.PickupTotals.Collected.Range, Speed: value.PickupTotals.Collected.Speed, Health: value.PickupTotals.Collected.Health, Gold: value.PickupTotals.Collected.Gold}}}
	return result
}

func matchPlayers(values []app.MatchPlayerView) []matchPlayer {
	if values == nil {
		return nil
	}
	result := make([]matchPlayer, len(values))
	for index, value := range values {
		if value.ColorCode == "" {
			value.ColorCode = "default"
		}
		var paths []matchPathSegment
		if value.Path != nil {
			paths = make([]matchPathSegment, len(value.Path))
			for pathIndex, path := range value.Path {
				paths[pathIndex] = matchPathSegment{FromUS: path.FromUS, ToUS: path.ToUS, FromX: path.FromX, FromY: path.FromY, ToX: path.ToX, ToY: path.ToY}
			}
		}
		var held []string
		if value.Held != nil {
			held = append(make([]string, 0, len(value.Held)), value.Held...)
		}
		result[index] = matchPlayer{InvulnerableUntilUS: value.InvulnerableUntilUS, Name: value.Name, BotType: botcontrol.PublicBotType(value.BotType), X: float64(value.PositionX) / 40000, Y: float64(value.PositionY) / 40000, Health: value.Health, Alive: value.Alive, Color: playerColor(value.ColorIndex), ColorCode: value.ColorCode, Cursor: value.Cursor, Held: held, Speed: value.Speed, Carry: value.Carry, MaxHealth: value.MaxHealth, Charges: value.Charges, Capacity: value.Capacity, Character: value.Character, Camouflage: value.Camouflage, Path: paths, PathComplete: value.PathComplete, AppliedCursor: value.AppliedCursor, AppliedAtUS: value.AppliedAtUS, OrdinaryPowerCells: value.OrdinaryPowerCells, Level: value.Level}
	}
	return result
}

func matchBombs(values []app.MatchBombView) []matchBomb {
	if values == nil {
		return nil
	}
	result := make([]matchBomb, len(values))
	for index, value := range values {
		result[index] = matchBomb{X: value.X, Y: value.Y, Owner: value.Owner, Kind: value.Kind}
	}
	return result
}
func matchFires(values []app.MatchFireView) []matchFire {
	if values == nil {
		return nil
	}
	result := make([]matchFire, len(values))
	for index, value := range values {
		result[index] = matchFire{X: value.X, Y: value.Y, Sprite: fireSprite(value)}
	}
	return result
}
func matchTiles(values []app.MatchTileView) []matchTile {
	if values == nil {
		return nil
	}
	result := make([]matchTile, len(values))
	for index, value := range values {
		result[index] = matchTile{X: value.X, Y: value.Y, Kind: value.Kind, Bonus: value.Bonus}
	}
	return result
}
func matchMines(values []app.MatchMineView) []matchMine {
	if values == nil {
		return nil
	}
	result := make([]matchMine, len(values))
	for index, value := range values {
		opacity := 1.0
		if !value.Own && value.Armed {
			opacity = .3
		}
		result[index] = matchMine{X: value.X, Y: value.Y, Opacity: opacity}
	}
	return result
}
func matchSmokeViews(values []app.MatchSmokeView) []matchSmoke {
	if values == nil {
		return nil
	}
	result := make([]matchSmoke, len(values))
	for index, value := range values {
		result[index] = matchSmoke{ID: value.ID, X: value.X, Y: value.Y, StartsAtUS: value.StartsAtUS, ExpiresAtUS: value.ExpiresAtUS}
	}
	return result
}

func matchEquipmentFromApp(value app.MatchEquipmentView) matchEquipment {
	var items []matchItemUses
	if value.Items != nil {
		items = make([]matchItemUses, len(value.Items))
		for index, item := range value.Items {
			items[index] = matchItemUses{Total: item.Total, Code: item.Code, Uses: item.Uses}
		}
	}
	return matchEquipment{MineTriggers: value.MineTriggers, Selected: value.Selected, Items: items, Action: matchActionResult{Cursor: value.Action.Cursor, Error: value.Action.Error}}
}

func playerColor(index int) string {
	colors := [...]string{"#f0bc37", "#8fd88a", "#f28a78", "#7ec9e7"}
	if index < 0 {
		return colors[0]
	}
	return colors[index%len(colors)]
}

func fireSprite(value app.MatchFireView) string {
	if value.Center {
		return "cross"
	}
	switch value.Connections {
	case app.FireConnectUp | app.FireConnectDown:
		return "vertical"
	case app.FireConnectLeft | app.FireConnectRight:
		return "horizontal"
	case app.FireConnectDown:
		return "up"
	case app.FireConnectUp:
		return "down"
	case app.FireConnectRight:
		return "left"
	case app.FireConnectLeft:
		return "right"
	default:
		return "cross"
	}
}
