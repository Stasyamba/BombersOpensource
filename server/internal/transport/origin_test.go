package transport

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// The historical playable check now exercises the actual transport handler.
func TestTransportCrossOriginProtectionCoversUnsafeExemptRoutes(t *testing.T) {
	handler := NewHandler(Services{})
	for _, path := range []string{"/api/login", "/c/context/api/notifications/ack", "/c/context/api/telemetry/v1/windows"} {
		request := httptest.NewRequest(http.MethodPost, path, nil)
		request.Host = "game.test"
		request.Header.Set("Origin", "https://foreign.test")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusForbidden {
			t.Fatalf("%s status=%d, want cross-origin 403", path, response.Code)
		}
	}
}
