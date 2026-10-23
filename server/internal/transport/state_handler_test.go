package transport

import (
	"encoding/json"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
)

func TestLobbyStateResponsePreservesPlayersNilAndEmptyJSON(t *testing.T) {
	for _, test := range []struct {
		name    string
		players []app.LobbyPlayer
		wantNil bool
	}{
		{name: "outside_room", wantNil: true},
		{name: "inside_empty_room", players: []app.LobbyPlayer{}, wantNil: false},
	} {
		t.Run(test.name, func(t *testing.T) {
			encoded, err := json.Marshal(lobbyStateResponseFromApp(app.LobbySnapshot{Players: test.players}))
			if err != nil {
				t.Fatal(err)
			}
			var decoded struct {
				Players []json.RawMessage `json:"players"`
			}
			if err := json.Unmarshal(encoded, &decoded); err != nil {
				t.Fatal(err)
			}
			if (decoded.Players == nil) != test.wantNil {
				t.Fatalf("json=%s players=%v wantNil=%t", encoded, decoded.Players, test.wantNil)
			}
		})
	}
}

func TestLobbyStateResponseUsesSuppliedPreSortColorIndex(t *testing.T) {
	response := lobbyStateResponseFromApp(app.LobbySnapshot{Players: []app.LobbyPlayer{{Nickname: "alphabetically first", ColorIndex: 2}, {Nickname: "alphabetically second", ColorIndex: 0}}})
	if response.Players[0].Color != "#f28a78" || response.Players[1].Color != "#f0bc37" {
		t.Fatalf("colors=%+v", response.Players)
	}
}
