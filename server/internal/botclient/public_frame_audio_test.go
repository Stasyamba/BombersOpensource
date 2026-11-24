package botclient

import (
	"encoding/json"
	"testing"
)

func TestPublicFrameIgnoresRecipientAudioExtension(t *testing.T) {
	var frame PublicFrame
	if err := json.Unmarshal([]byte(`{"type":"snapshot","phase":"playing","match_id":"audio","pickup_totals":{"collected":{"capacity":1,"range":1,"speed":1,"health":1,"gold":1}},"equipment":{"mine_triggers":7,"items":[{"code":"mine","uses":2}]}}`), &frame); err != nil {
		t.Fatal(err)
	}
	if frame.MatchID != "audio" || len(frame.Equipment.Items) != 1 || frame.Equipment.Items[0].Uses != 2 {
		t.Fatal("audio extension must preserve existing bot observations")
	}
}
