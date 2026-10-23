package transport

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"testing"
	"time"
)

func TestTransportWireVersionAndOrigin(t *testing.T) {
	for raw, want := range map[string]bool{"": true, "v=1": true, "v=2": false, "v=1&v=1": false} {
		query, err := url.ParseQuery(raw)
		if err != nil {
			t.Fatal(err)
		}
		if got := SupportedWireVersion(query); got != want {
			t.Fatalf("version %q accepted=%t, want %t", raw, got, want)
		}
	}
	request := httptest.NewRequest(http.MethodGet, "http://game.test/ws", nil)
	request.Host = "game.test"
	if !SameHostOrigin(request) {
		t.Fatal("legacy request without Origin was rejected")
	}
	request.Header.Set("Origin", "https://game.test")
	if !SameHostOrigin(request) {
		t.Fatal("same host Origin was rejected")
	}
	request.Header.Set("Origin", "https://other.test")
	if SameHostOrigin(request) {
		t.Fatal("foreign Origin was accepted")
	}
}

func TestTransportWireInputAndRateLimit(t *testing.T) {
	if _, err := DecodeWireInput([]byte(`{"type":"move","direction":"right","pressed":true,"cursor":1}`)); err != nil {
		t.Fatalf("valid move: %v", err)
	}
	for _, body := range [][]byte{[]byte(`{"type":"move","direction":"diagonal","cursor":1}`), []byte(`{"type":"bomb"}`), []byte(`{"type":"bomb","cursor":9007199254740992}`), []byte(`{"type":"unknown","cursor":1}`), []byte(`{"type":"move","direction":"right","cursor":1,"extra":true}`)} {
		if _, err := DecodeWireInput(body); err == nil {
			t.Fatalf("invalid input accepted: %s", body)
		}
	}
	now := time.Unix(100, 0)
	limiter := newMatchInputLimiter(now)
	for range matchInputBurst {
		if !limiter.allow(now) {
			t.Fatal("initial burst rejected")
		}
	}
	if limiter.allow(now) {
		t.Fatal("burst limit was not enforced")
	}
	if !limiter.allow(now.Add(20 * time.Millisecond)) {
		t.Fatal("one replenished token was rejected")
	}
}

func TestTransportWireInputMatchesV1Examples(t *testing.T) {
	raw, err := os.ReadFile("../../../contracts/playable/command-v1.examples.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Version int `json:"version"`
		Cases   []struct {
			Name  string `json:"name"`
			Valid bool   `json:"valid"`
			Wire  string `json:"wire"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	if fixture.Version != 1 || len(fixture.Cases) == 0 {
		t.Fatalf("fixture version=%d cases=%d", fixture.Version, len(fixture.Cases))
	}
	for _, sample := range fixture.Cases {
		_, err := DecodeWireInput([]byte(sample.Wire))
		if got := err == nil; got != sample.Valid {
			t.Errorf("%s valid=%t err=%v", sample.Name, got, err)
		}
	}
}
