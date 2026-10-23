package room

import (
	"encoding/json"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/botbehavior"
	"github.com/Stasyamba/BombersOpensource/server/internal/botcontrol"
	domainprofile "github.com/Stasyamba/BombersOpensource/server/internal/profile"
)

func TestBotTypeUsesExactCurrentAssignmentAndTrustedProfile(t *testing.T) {
	catalog, err := botbehavior.LoadOrdinaryCatalog("../../../../content/bot-models/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	bot := domainprofile.Snapshot{ID: "bot", IsBot: true}
	c := &Coordinator{botCatalog: catalog, botAssignments: map[string]*botAssignment{}}
	for slot, want := range []string{"basic", "a", "b"} {
		binding, _ := catalog.Binding(slot+1, false)
		c.botAssignments["assignment"] = &botAssignment{value: botcontrol.Assignment{ProfileID: bot.ID, RoomID: "room", MatchID: "match", Catalog: &binding}}
		if got := c.assignedBotTypeLocked(bot, "room", "match"); got != want {
			t.Fatal(got, want)
		}
		if got := c.assignedBotTypeLocked(bot, "other", "match"); got != "" {
			t.Fatal("stale room label")
		}
		if got := c.assignedBotTypeLocked(bot, "room", "other"); got != "" {
			t.Fatal("stale match label")
		}
		human := bot
		human.IsBot = false
		if got := c.assignedBotTypeLocked(human, "room", "match"); got != "" {
			t.Fatal("human label")
		}
		binding.ModelID += "bad"
		if got := c.assignedBotTypeLocked(bot, "room", "match"); got != "" {
			t.Fatal("unvalidated model label")
		}
	}
	protected, _ := catalog.Binding(2, true)
	c.botAssignments["assignment"].value.Catalog = &protected
	if got := c.assignedBotTypeLocked(bot, "room", "match"); got != "basic" {
		t.Fatal("slot substituted for protected assignment", got)
	}
	delete(c.botAssignments, "assignment")
	if got := c.assignedBotTypeLocked(bot, "room", "match"); got != "" {
		t.Fatal("cancelled assignment label leaked")
	}
}

func TestFrozenBotTypeDoesNotInventLegacyOrHumanTypes(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		bot  bool
		want string
	}{{`{}`, true, ""}, {`{"bot_type":"unknown"}`, true, ""}, {`{"bot_type":3}`, true, ""}, {`{"bot_type":"a"}`, false, ""}, {`{"bot_type":"basic"}`, true, "basic"}, {`{"bot_type":"a"}`, true, "a"}, {`{"bot_type":"b"}`, true, "b"}} {
		if got := frozenBotType(domainprofile.Snapshot{IsBot: tc.bot}, json.RawMessage(tc.raw)); got != tc.want {
			t.Fatal(tc, got)
		}
	}
}
