package botbehavior

import (
	"github.com/Stasyamba/BombersOpensource/server/internal/botcontrol"
	"os"
	"reflect"
	"testing"
)

func TestOrdinaryCatalogExactModelsAndAdmission(t *testing.T) {
	c, err := LoadOrdinaryCatalog("../../../content/bot-models/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{CanonicalBasicUtilityID, AdvancedAID, AdvancedBID} {
		b, err := c.Binding(i+1, false)
		if err != nil || b.ModelID != want {
			t.Fatal(b, err)
		}
		f, err := c.Resolve(b)
		if err != nil {
			t.Fatal(err)
		}
		actual, err := f.InstalledModelID()
		if err != nil || actual != want {
			t.Fatal(actual, err)
		}
		for _, mutate := range []func(*botcontrol.CatalogBinding){func(x *botcontrol.CatalogBinding) { x.Mode = "" }, func(x *botcontrol.CatalogBinding) { x.ModelID = AdvancedBID + "x" }, func(x *botcontrol.CatalogBinding) { x.Catalog += "x" }, func(x *botcontrol.CatalogBinding) { x.LiveFacts += "x" }, func(x *botcontrol.CatalogBinding) { x.Envelope += "x" }, func(x *botcontrol.CatalogBinding) { x.Safety += "x" }} {
			bad := b
			mutate(&bad)
			if _, err := c.Resolve(bad); err == nil {
				t.Fatal("accepted mismatch", bad)
			}
		}
		basic, _ := c.Binding(i+1, true)
		if basic.ModelID != CanonicalBasicUtilityID {
			t.Fatal("basic substituted")
		}
		if botcontrol.CatalogBehavior(botcontrol.BehaviorGreedyV1, b) != (i == 0) {
			t.Fatal("legacy-basic alias mismatch")
		}
		o := catalogObservation()
		frame, err := f.PrepareAdaptive(o)
		if err != nil {
			t.Fatal(err)
		}
		memory := NewAdaptiveMemory("self", "match")
		g0 := frame.Decide(memory)
		accepted := f
		accepted.ordinary = false
		original, err := accepted.PrepareAdaptive(o)
		if err != nil {
			t.Fatal(err)
		}
		// A fresh frame retains the same calibrated decision. Only the
		// ordinary executor prepares to continue the selected goal.
		firstOrdinary := g0
		firstOrdinary.Memory.ordinary = ordinaryMemory{}
		if !reflect.DeepEqual(firstOrdinary, original.Decide(memory)) {
			t.Fatal("ordinary changes accepted G0 decision")
		}
		o.Items = []Item{{Code: "dynamite", Uses: 3}, {Code: "mine", Uses: 2}, {Code: "medium-medkit", Uses: 1}}
		frame, err = f.PrepareAdaptive(o)
		if err != nil {
			t.Fatal(err)
		}
		owned := frame.Decide(memory)
		if !reflect.DeepEqual(g0, owned) || owned.Intent.Item != "" {
			t.Fatal("owned inventory changed decision")
		}
		f.ordinary = false
		if _, err := f.PrepareAdaptive(o); err == nil {
			t.Fatal("QA admitted owned uses")
		}
	}
	for slot := 1; slot <= 24; slot++ {
		a, _ := c.Binding(slot, false)
		b, _ := c.Binding((slot-1)%3+1, false)
		if a != b {
			t.Fatal("unstable slot")
		}
	}
	raw, _ := os.ReadFile("../../../content/bot-models/catalog.json")
	raw = append(raw, []byte(" {}")...)
	if _, err := ParseOrdinaryCatalog(raw); err == nil {
		t.Fatal("trailing input")
	}
}

func catalogObservation() Observation {
	o := Observation{Self: "self", SelfProfileID: "self", AtUS: 100000, Players: []Player{{Name: "self", Character: "joe", X: 1, Y: 1, Alive: true, Health: 15, MaxHealth: 15, Speed: 2000, Charges: 1, OrdinaryPowerCells: 1}}}
	for y := 0; y < 11; y++ {
		for x := 0; x < 17; x++ {
			o.Tiles = append(o.Tiles, Tile{X: x, Y: y, Kind: "floor"})
		}
	}
	return o
}

func TestOrdinaryR2DecisionMatchesJoeForAllModels(t *testing.T) {
	c, err := LoadOrdinaryCatalog("../../../content/bot-models/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	for slot := 1; slot <= 3; slot++ {
		binding, err := c.Binding(slot, false)
		if err != nil {
			t.Fatal(err)
		}
		facts, err := c.Resolve(binding)
		if err != nil {
			t.Fatal(err)
		}
		observation := catalogObservation()
		observation.Players[0].Speed = 2500
		joe, err := facts.PrepareAdaptive(observation)
		if err != nil {
			t.Fatal(err)
		}
		observation.Players[0].Character = "r2-d3"
		robot, err := facts.PrepareAdaptive(observation)
		if err != nil {
			t.Fatal(err)
		}
		memory := NewAdaptiveMemory("self", "match")
		if !reflect.DeepEqual(joe.Decide(memory), robot.Decide(memory)) {
			t.Fatalf("R2 changed %s model decision", binding.Variant)
		}
		preview := facts
		preview.ordinary = false
		if _, err := preview.PrepareAdaptive(observation); err == nil {
			t.Fatal("preview admitted R2 outside ordinary pool")
		}
		observation.Players[0].Character = "zombie"
		if _, err := facts.PrepareAdaptive(observation); err == nil {
			t.Fatal("ordinary catalog admitted Zombie")
		}
	}
}

func TestOrdinaryDynamiteEnvelopeHasNoFuseWindow(t *testing.T) {
	c, err := LoadOrdinaryCatalog("../../../content/bot-models/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	for slot := 1; slot <= 3; slot++ {
		b, _ := c.Binding(slot, false)
		f, _ := c.Resolve(b)
		for _, power := range []int{1, 4} {
			for _, at := range []int64{1, 1750000, 2000000, 2100000, 2400000, 2799999} {
				o := catalogObservation()
				o.AtUS = at
				o.Players[0].OrdinaryPowerCells = power
				o.Players[0].X = 6
				o.Players[0].Y = 1
				o.Bombs = []Bomb{{X: 1, Y: 1, Kind: "dynamite", Owner: "other"}}
				frame, err := f.PrepareAdaptive(o)
				if err != nil {
					t.Fatal(err)
				}
				if !frame.Urgent || frame.board.physicalRisk(6, 1) == 0 {
					t.Fatal("false fixed5 safe window", slot, power, at)
				}
			}
		}
	}
}
