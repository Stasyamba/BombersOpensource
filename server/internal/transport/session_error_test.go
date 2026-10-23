package transport

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
)

func TestSessionErrorClassifiesCredentialExpiryAndInfrastructure(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want int
		code string
	}{
		{name: "missing", err: errSessionCredential, want: http.StatusUnauthorized, code: "session_missing"},
		{name: "expired", err: session.ErrExpired, want: http.StatusUnauthorized, code: "session_expired"},
		{name: "stale_epoch", err: session.ErrOldEpoch, want: http.StatusUnauthorized, code: "session_expired"},
		{name: "storage", err: errors.New("pool unavailable"), want: http.StatusServiceUnavailable, code: "session_unavailable"},
		{name: "unready", err: session.ErrNotReady, want: http.StatusServiceUnavailable, code: "session_unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			sessionError(response, tc.err)
			if response.Code != tc.want {
				t.Fatalf("status=%d body=%s, want %d", response.Code, response.Body.String(), tc.want)
			}
			if got := response.Header().Get("Content-Type"); got != "application/json" {
				t.Fatalf("content-type=%q, want application/json", got)
			}
			var body struct {
				Code string `json:"code"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || body.Code != tc.code {
				t.Fatalf("body=%s err=%v, want code=%q", response.Body.String(), err, tc.code)
			}
		})
	}
}
