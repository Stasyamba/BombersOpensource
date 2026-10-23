package botclient

import (
	"encoding/json"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/botbehavior"
)

func TestObservationKeepsNicknameSeparateFromOwnedBombProfileID(t *testing.T) {
	const profileID = "11111111-1111-4111-8111-111111111111"
	const nickname = "Игрок 0001"
	tiles := make([]map[string]any, 0, 24)
	for y := 0; y < 3; y++ {
		for x := 0; x < 8; x++ {
			kind := "hard_wall"
			if y == 1 {
				kind = "floor"
			}
			tiles = append(tiles, map[string]any{"x": x, "y": y, "kind": kind})
		}
	}
	raw, err := json.Marshal(map[string]any{
		"type": "snapshot", "phase": "playing", "tiles": tiles,
		"players": []map[string]any{
			{"name": nickname, "x": 3, "y": 1, "alive": true, "ordinary_power_cells": 1},
			{"name": "Opponent", "x": 0, "y": 1, "alive": true},
		},
		"bombs": []map[string]any{{"x": 0, "y": 1, "kind": "ordinary", "owner": profileID}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var snapshot wireSnapshot
	if err := json.Unmarshal(raw, &snapshot); err != nil {
		t.Fatal(err)
	}
	observation := observationFromSnapshot(snapshot, nickname, profileID)
	if observation.Self != nickname || observation.SelfProfileID != profileID || observation.Bombs[0].Owner != profileID {
		t.Fatalf("identity lost across wire adapter: %+v", observation)
	}
	intent, _ := botbehavior.Decide(observation, botbehavior.Memory{})
	if intent.Direction != "left" || intent.Bomb {
		t.Fatalf("own power-one bomb was treated as an unknown full-ray threat: %+v", intent)
	}
	observation.Bombs[0].Owner = "22222222-2222-4222-8222-222222222222"
	intent, _ = botbehavior.Decide(observation, botbehavior.Memory{})
	if intent.Direction != "right" {
		t.Fatalf("foreign bomb did not retain conservative full-ray hazard: %+v", intent)
	}
}
