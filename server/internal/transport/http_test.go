package transport

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestHTTPRegistersBothStablePathFamilies(t *testing.T) {
	calls := 0
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.WriteHeader(http.StatusNoContent)
	})
	routes := HTTPRoutes{
		Health: handler,
		Login:  handler, State: handler, Ready: handler, Arena: handler,
		ListRooms: handler, CreateRoom: handler, QuickRoom: handler,
		JoinRoom: handler, LeaveRoom: handler, Catalog: handler,
		Purchase: handler, Character: handler, Notifications: handler,
		Acknowledge: handler, WebSocket: handler,
	}
	server := NewHTTP(routes)
	for _, test := range []struct{ method, path string }{
		{http.MethodPost, "/api/login"},
		{http.MethodPost, "/c/a/api/purchase"},
		{http.MethodGet, "/c/a/ws"},
		{http.MethodGet, "/healthz"},
	} {
		response := httptest.NewRecorder()
		server.ServeHTTP(response, httptest.NewRequest(test.method, test.path, nil))
		if response.Code != http.StatusNoContent {
			t.Fatalf("%s %s status=%d", test.method, test.path, response.Code)
		}
	}
	if calls != 4 {
		t.Fatalf("calls=%d", calls)
	}
}

// R2 test mapping: moved from playable/TestTransportLobbyAdmissionRejectsWithoutWaiting.
func TestTransportLobbyAdmissionRejectsWithoutWaiting(t *testing.T) {
	entered := make(chan struct{}, 8)
	release := make(chan struct{})
	handler := lobbyAdmissionHandler(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		entered <- struct{}{}
		<-release
	}))
	var waiting sync.WaitGroup
	for range 8 {
		waiting.Add(1)
		go func() {
			defer waiting.Done()
			handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/state", nil))
		}()
	}
	for range 8 {
		<-entered
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/state", nil))
	if response.Code != http.StatusServiceUnavailable || response.Header().Get("Retry-After") != "1" {
		t.Fatalf("overload status=%d retry-after=%q", response.Code, response.Header().Get("Retry-After"))
	}
	close(release)
	waiting.Wait()
}
