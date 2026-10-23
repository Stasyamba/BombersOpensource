package transport

import (
	"bytes"
	"context"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
)

type reviewRewriteTransport struct{ target string }

func (v reviewRewriteTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	c := r.Clone(r.Context())
	u := *r.URL
	u.Host = v.target
	c.URL = &u
	return http.DefaultTransport.RoundTrip(c)
}

type reviewBotAdmission struct{}

func (reviewBotAdmission) AdmitBot(context.Context, string, string) ([]byte, error) {
	return []byte("test-cookie-token"), nil
}
func (reviewBotAdmission) CompleteBot(context.Context, string, string) error { return nil }
func TestIndependentReviewInternalBotCookieWithSecureBrowserPolicy(t *testing.T) {
	t.Setenv("BOMBERS_COOKIE_SECURE", "true")
	received := false
	mux := http.NewServeMux()
	mux.HandleFunc("POST /internal/bots/admit", NewBotAdmitHandler(reviewBotAdmission{}, "game"))
	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) {
		_, err := r.Cookie(cookieName)
		received = err == nil
		if !received {
			w.WriteHeader(401)
		}
	})
	game := httptest.NewServer(mux)
	defer game.Close()
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Transport: reviewRewriteTransport{target: strings.TrimPrefix(game.URL, "http://")}}
	req, _ := http.NewRequest("POST", "http://app:18102"+"/internal/bots/admit", bytes.NewBufferString(`{"assignment_id":"test","ticket":"test"}`))
	req.Header.Set("Authorization", "Bearer game")
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatal(resp.StatusCode)
	}
	resp, err = client.Get("http://app:18102" + "/api/state")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	t.Logf("ordinary_state_status=%d cookie_received=%v", resp.StatusCode, received)
	if resp.StatusCode != 200 {
		t.Error("documented Secure browser policy breaks internal plain-HTTP bot cookie")
	}
}
