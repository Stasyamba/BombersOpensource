package transport

import (
	"encoding/json"
	"github.com/Stasyamba/BombersOpensource/server/internal/app"
	"testing"
)

func TestParticipantTypeIsOptionalAndNeverChangesRawName(t *testing.T) {
	for _, kind := range []string{"basic", "a", "b", "", "unknown"} {
		wire, err := EncodeMatchView(app.MatchView{Players: []app.MatchPlayerView{{Name: "Original", BotType: kind}}})
		if err != nil {
			t.Fatal(err)
		}
		var frame struct {
			Players []map[string]any `json:"players"`
		}
		if err := json.Unmarshal(wire, &frame); err != nil {
			t.Fatal(err)
		}
		p := frame.Players[0]
		if p["name"] != "Original" {
			t.Fatal("raw identity changed")
		}
		_, present := p["bot_type"]
		want := kind == "basic" || kind == "a" || kind == "b"
		if present != want || present && p["bot_type"] != kind {
			t.Fatal("wire type", p)
		}
		lobby := lobbyStateResponseFromApp(app.LobbySnapshot{Players: []app.LobbyPlayer{{Nickname: "Original", BotType: kind}}, LastResult: &app.LastResult{Participants: []app.LastResultParticipant{{Nickname: "Original", BotType: kind}}}})
		if lobby.Players[0].Nickname != "Original" || lobby.LastResult.Participants[0].Nickname != "Original" {
			t.Fatal("HTTP identity changed")
		}
		if (lobby.Players[0].BotType != "") != want || (lobby.LastResult.Participants[0].BotType != "") != want {
			t.Fatal("HTTP optional type")
		}
	}
}
