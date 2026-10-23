package match

import "testing"

func TestCanonicalActor_AcceptsFirstMovementCursorAfterSmokeAndBomb(t *testing.T) {
	for _, direction := range []string{"right", "left"} {
		t.Run(direction, func(t *testing.T) {
			actor := contentActor(t, "smoke")
			actor.inputs <- input{profileID: "a", kind: "select_item", item: "smoke", cursor: 1}
			actor.inputs <- input{profileID: "a", kind: "use_item", item: "smoke", cursor: 2}
			actor.step()
			actor.inputs <- input{profileID: "a", kind: "bomb", cursor: 3}
			actor.step()

			for range 200 {
				if actor.state.Players[0].Equipment.Hero.Health == 10 {
					break
				}
				actor.step()
			}
			if actor.state.Players[0].Equipment.Hero.Health != 10 || usesOf(actor, "smoke") != 1 {
				t.Fatalf("setup health=%d smoke=%d", actor.state.Players[0].Equipment.Hero.Health, usesOf(actor, "smoke"))
			}
			actor.inputs <- input{profileID: "a", kind: "move", direction: direction, pressed: true, cursor: 1}
			actor.step()
			if actor.cursors["a"] != 1 {
				t.Fatalf("first movement cursor=%d, want 1", actor.cursors["a"])
			}
			for _, player := range actor.state.Players {
				if player.ID == "a" && len(player.Movement.Held) == 1 && directionName(player.Movement.Held[0]) == direction {
					return
				}
			}
			t.Fatalf("first movement %q not held after smoke and bomb: %+v", direction, actor.state.Players)
		})
	}
}
