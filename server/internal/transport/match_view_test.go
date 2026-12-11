package transport

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
)

func TestWirePathSegmentPreservesAllSixJSONFields(t *testing.T) {
	body, err := EncodeMatchView(app.MatchView{Players: []app.MatchPlayerView{{Path: []app.MatchPathSegmentView{{FromUS: 0, ToUS: 25_000, FromX: 0, FromY: 7, ToX: 11, ToY: 0}}}}})
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Players []struct {
			Path []struct {
				FromUS int64 `json:"from_us"`
				ToUS   int64 `json:"to_us"`
				FromX  int64 `json:"from_x"`
				FromY  int64 `json:"from_y"`
				ToX    int64 `json:"to_x"`
				ToY    int64 `json:"to_y"`
			} `json:"path"`
		} `json:"players"`
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatal(err)
	}
	path := decoded.Players[0].Path
	if len(path) != 1 || path[0].FromUS != 0 || path[0].ToUS != 25_000 || path[0].FromX != 0 || path[0].FromY != 7 || path[0].ToX != 11 || path[0].ToY != 0 {
		t.Fatalf("json=%s decoded=%+v", body, decoded)
	}
}

func TestMatchViewPreservesNilAndEmptySliceJSON(t *testing.T) {
	body, err := EncodeMatchView(app.MatchView{Players: []app.MatchPlayerView{{Held: []string{}, Path: nil}}, Equipment: app.MatchEquipmentView{Items: nil}})
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Players []struct {
			Held []string `json:"held"`
			Path any      `json:"path"`
		} `json:"players"`
		Equipment struct {
			Items any `json:"items"`
		} `json:"equipment"`
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Players[0].Held == nil || len(decoded.Players[0].Held) != 0 || decoded.Players[0].Path != nil || decoded.Equipment.Items != nil {
		t.Fatalf("json=%s decoded=%+v", body, decoded)
	}
}

func TestMatchProjectionRendersFireSpritesAndMineVisibility(t *testing.T) {
	fires := matchFires([]app.MatchFireView{
		{X: 1, Y: 1, Center: true}, {X: 1, Y: 0, Connections: app.FireConnectDown},
		{X: 1, Y: 2, Connections: app.FireConnectUp | app.FireConnectDown}, {X: 1, Y: 3, Connections: app.FireConnectUp},
		{X: 0, Y: 1, Connections: app.FireConnectRight}, {X: 2, Y: 1, Connections: app.FireConnectLeft | app.FireConnectRight},
		{X: 3, Y: 1, Connections: app.FireConnectLeft}, {X: 2, Y: 3, Connections: app.FireConnectUp | app.FireConnectLeft | app.FireConnectRight},
	})
	want := []string{"cross", "up", "vertical", "down", "left", "horizontal", "right", "cross"}
	for index, fire := range fires {
		if fire.Sprite != want[index] {
			t.Fatalf("fire[%d]=%q want=%q", index, fire.Sprite, want[index])
		}
	}
	mines := matchMines([]app.MatchMineView{{Own: true, Armed: true}, {Own: true, Armed: false}, {Own: false, Armed: false}, {Own: false, Armed: true}})
	if mines[0].Opacity != 1 || mines[1].Opacity != 1 || mines[2].Opacity != 1 || mines[3].Opacity != .3 {
		t.Fatalf("mines=%+v", mines)
	}
}

func TestMatchViewEncoderMatchesFullContractFixture(t *testing.T) {
	view := app.MatchView{
		Phase: "playing", Winner: "Ada", MatchID: "match-1", AtUS: 25_000, Sequence: 7, ArenaCode: "fields-2", ServerEpochID: "epoch-1", ProducedAtMS: 42,
		Players: []app.MatchPlayerView{{InvulnerableUntilUS: 99, Name: "Ada", PositionX: 60_000, PositionY: 90_000, Health: 8, Alive: true, ColorIndex: 0, Cursor: 4, Held: []string{"left"}, Speed: 123, Carry: 5, MaxHealth: 10, Charges: 2, Capacity: 3, Character: "joe", Camouflage: true, Path: []app.MatchPathSegmentView{{FromUS: 1, ToUS: 2, FromX: 3, FromY: 4, ToX: 5, ToY: 6}}, PathComplete: true, AppliedCursor: 3, AppliedAtUS: 24_000, OrdinaryPowerCells: 1, Level: 7}},
		Bombs:   []app.MatchBombView{{X: 1, Y: 2, Owner: "Ada", Kind: "ordinary"}}, Fires: []app.MatchFireView{{X: 3, Y: 4, Connections: app.FireConnectLeft | app.FireConnectRight}}, Tiles: []app.MatchTileView{{X: 5, Y: 6, Kind: "wall", Bonus: "gold"}},
		Equipment: app.MatchEquipmentView{Selected: "smoke", Items: []app.MatchItemUsesView{{Total: 2, Code: "smoke", Uses: 1}}, Action: app.MatchActionResultView{Cursor: 4, Error: "no uses"}}, Mines: []app.MatchMineView{{X: 7, Y: 8, Own: false, Armed: true}}, Smoke: []app.MatchSmokeView{{ID: "smoke-1", X: 9, Y: 10, StartsAtUS: 11, ExpiresAtUS: 12}}, Spiral: app.MatchSpiralView{StartsAtUS: 13, Active: true}, PickupTotals: app.MatchPickupTotalsView{Capacity: 1, PowerCells: 2, SpeedMilliCellsPerSecond: 3, HealedHealth: 4, Gold: 5, Collected: app.MatchPickupCollectionsView{Capacity: 1, Range: 2, Speed: 3, Health: 4, Gold: 5}},
	}
	got, err := EncodeMatchView(view)
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/match-view-full.json")
	if err != nil {
		t.Fatal(err)
	}
	var gotValue, wantValue any
	if err := json.Unmarshal(got, &gotValue); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(want, &wantValue); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotValue, wantValue) {
		t.Fatalf("encoded view differs from fixture\ngot:  %s\nwant: %s", got, want)
	}
}
