// Package botpool validates the immutable named profile reserve independently
// of matchmaking and of the behavior actually assigned to a profile.
package botpool

import (
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"

	"github.com/Stasyamba/BombersOpensource/server/internal/identity/nickname"
)

const Size = 306
const SHA256 = "fc4b28e69f1161db5d53707b0f792c3a40de09c9cd1c2cc66fd419ba48870b34"
const ActivationKey = "bot-pool:activate:" + SHA256

//go:embed names.json
var raw []byte

type Entry struct {
	Slot  int    `json:"batch_ordinal"`
	Name  string `json:"base_nickname"`
	Type  string `json:"nominal_type"`
	Level int    `json:"initial_level"`
}

func Load() ([]Entry, error) {
	if fmt.Sprintf("%x", sha256.Sum256(raw)) != SHA256 {
		return nil, fmt.Errorf("bot pool manifest digest mismatch")
	}
	var document struct {
		Records []Entry `json:"records"`
	}
	if err := json.Unmarshal(raw, &document); err != nil {
		return nil, err
	}
	if len(document.Records) != Size {
		return nil, fmt.Errorf("bot pool requires %d entries", Size)
	}
	keys := map[string]bool{}
	for i, e := range document.Records {
		level := 1
		if i >= 300 {
			level = 4
		}
		n, err := nickname.Normalize(e.Name)
		if err != nil || n.Display != e.Name || keys[n.Key] || e.Slot != i+1 || e.Type != []string{"Basic", "A", "B"}[i%3] || e.Level != level {
			return nil, fmt.Errorf("invalid bot pool entry %d", i+1)
		}
		keys[n.Key] = true
	}
	return document.Records, nil
}
