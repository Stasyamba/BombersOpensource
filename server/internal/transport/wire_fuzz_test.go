package transport

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// R2 test mapping: this is the direct owner counterpart of the retained
// playable adapter regression TestTransportWireInputAndRateLimit.
func TestWireBoundaryV1(t *testing.T) {
	for raw, want := range map[string]bool{"": true, "v=1": true, "v=2": false, "v=1&v=1": false} {
		query, err := url.ParseQuery(raw)
		if err != nil {
			t.Fatal(err)
		}
		if got := SupportedWireVersion(query); got != want {
			t.Fatalf("version %q accepted=%t want=%t", raw, got, want)
		}
	}
	request := httptest.NewRequest(http.MethodGet, "http://game.test/ws", nil)
	request.Host = "game.test"
	if !SameHostOrigin(request) {
		t.Fatal("legacy origin was rejected")
	}
	request.Header.Set("Origin", "https://foreign.test")
	if SameHostOrigin(request) {
		t.Fatal("foreign origin was accepted")
	}
}

// R2 test mapping: moved from playable/FuzzWireInputBoundary. Its corpus is
// fixed below and runs under ordinary go test; fuzzing adds only new bytes.
func FuzzWireInputBoundary(f *testing.F) {
	for _, seed := range [][]byte{
		[]byte(`{"type":"heartbeat"}`),
		[]byte(`{"type":"move","direction":"right","pressed":true,"cursor":9007199254740991}`),
		[]byte(`{"type":"bomb","cursor":0}`),
		[]byte(`{"type":"use_item","item":"small-medkit","cursor":7}`),
		[]byte(`{"type":"move","direction":"right","pressed":true,"cursor":9007199254740992}`),
		[]byte(`{"type":"move","direction":"right","pressed":true,"cursor":1,"extra":false}`),
		[]byte(`{"type":"heartbeat"} {"type":"heartbeat"}`),
		[]byte(strings.Repeat("x", 4<<10+1)),
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		first, firstErr := DecodeWireInput(body)
		second, secondErr := DecodeWireInput(body)
		if (firstErr == nil) != (secondErr == nil) || first != second {
			t.Fatal("non-deterministic decode")
		}
		if firstErr != nil {
			return
		}
		switch first.Kind {
		case "heartbeat":
			if first.Direction != "" || first.Item != "" || first.Pressed || first.Cursor != 0 {
				t.Fatalf("heartbeat carries action data: %+v", first)
			}
		case "move":
			if !validDirection(first.Direction) || first.Cursor > MaxWireCursor {
				t.Fatalf("invalid accepted move: %+v", first)
			}
		case "bomb":
			if first.Cursor > MaxWireCursor || first.Direction != "" || first.Item != "" || first.Pressed {
				t.Fatalf("invalid accepted bomb: %+v", first)
			}
		case "select_item", "use_item":
			if !ValidWireItemCode(first.Item) || first.Cursor > MaxWireCursor {
				t.Fatalf("invalid accepted item action: %+v", first)
			}
		default:
			t.Fatalf("unknown accepted wire kind: %+v", first)
		}
	})
}
