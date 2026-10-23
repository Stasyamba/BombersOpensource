package botclient

import "github.com/Stasyamba/BombersOpensource/server/internal/legacybotbehavior"

// The disabled-catalog path retains the installed legacy policy and cadence.
func (c *playControl) legacyDecision(s PublicFrame, self string) ([]botCommand, bool, bool) {
	o := legacybotbehavior.Observation{Self: self, SelfProfileID: c.profileID}
	for _, p := range s.Players {
		o.Players = append(o.Players, legacybotbehavior.Player{Name: p.Name, X: p.X, Y: p.Y, Alive: p.Alive, Charges: p.Charges, OrdinaryPowerCells: p.OrdinaryPowerCells})
	}
	for _, p := range s.Tiles {
		o.Tiles = append(o.Tiles, legacybotbehavior.Tile{X: p.X, Y: p.Y, Kind: p.Kind})
	}
	for _, p := range s.Bombs {
		o.Bombs = append(o.Bombs, legacybotbehavior.Bomb{X: p.X, Y: p.Y, Kind: p.Kind, Owner: p.Owner})
	}
	for _, p := range s.Fires {
		o.Fires = append(o.Fires, legacybotbehavior.Cell{X: p.X, Y: p.Y})
	}
	intent, next := legacybotbehavior.Decide(o, c.legacyMemory)
	c.legacyMemory = next
	var commands []botCommand
	if intent.Direction != c.previousDirection {
		if c.previousDirection != "" {
			c.cursor++
			commands = append(commands, botCommand{kind: "move", direction: c.previousDirection, cursor: c.cursor})
		}
		if intent.Direction != "" {
			c.cursor++
			commands = append(commands, botCommand{kind: "move", direction: intent.Direction, pressed: true, cursor: c.cursor})
		}
		c.previousDirection = intent.Direction
	}
	if intent.Bomb {
		c.cursor++
		commands = append(commands, botCommand{kind: "bomb", cursor: c.cursor})
	}
	return commands, true, false
}
