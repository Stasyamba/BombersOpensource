package transport

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
	telemetryarchive "github.com/Stasyamba/BombersOpensource/server/internal/telemetry"
)

func TestContextTelemetryPathPreservesContextCookieScope(t *testing.T) {
	inner := http.NewServeMux()
	inner.HandleFunc("GET /api/telemetry/v1/config", func(w http.ResponseWriter, r *http.Request) {
		if cookieNameFor(r) != "bombers_playable_abcdefghijkl" {
			t.Fatalf("nested cookie=%q", cookieNameFor(r))
		}
		w.WriteHeader(http.StatusNoContent)
	})
	outer := http.NewServeMux()
	outer.HandleFunc("GET /c/{context}/api/telemetry/", NewContextTelemetryHandler(inner))
	recorder := httptest.NewRecorder()
	outer.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/c/abcdefghijkl/api/telemetry/v1/config", nil))
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("status=%d", recorder.Code)
	}
}

type scopedCookieAuthorizer struct{ sawScopedCookie bool }

func (a *scopedCookieAuthorizer) AuthorizeTelemetry(request *http.Request, _ string) error {
	a.sawScopedCookie = cookieNameFor(request) == "bombers_playable_abcdefghijkl"
	return nil
}
func (a *scopedCookieAuthorizer) AuthorizeDiagnostics(_ *http.Request) error { return nil }

func TestContextTelemetryHandlerPreservesScopeThroughNestedReceiverMux(t *testing.T) {
	archive, err := telemetryarchive.Open(telemetryarchive.Config{Root: t.TempDir(), QueueCapacity: 2, MaxAggregateBytes: 8 << 10, MaxTraceBytes: 64 << 10, AggregateQuotaBytes: 64 << 10, TraceQuotaBytes: 64 << 10, AggregateRetention: time.Hour, TraceRetention: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = archive.Close() }()
	authorizer := &scopedCookieAuthorizer{}
	limiter := telemetryarchive.NewLimiter(telemetryarchive.LimitConfig{ClientBytesSecond: 1, GlobalBytesSecond: 1, BurstBytes: 1, MaxClients: 1})
	receiver, err := telemetryarchive.NewHTTP(telemetryarchive.HTTPConfig{Archive: archive, AggregateLimiter: limiter, TraceLimiter: telemetryarchive.NewLimiter(telemetryarchive.LimitConfig{ClientBytesSecond: 1, GlobalBytesSecond: 1, BurstBytes: 1, MaxClients: 1}), Authorize: authorizer, ServerConfig: func() telemetryarchive.ServerConfig {
		return telemetryarchive.ServerConfig{Enabled: true, SchemaID: telemetryarchive.SchemaID, PolicyID: telemetryarchive.PolicyID, ServerEpochID: "epoch", ServerVersion: "server"}
	}, Validation: telemetryarchive.ValidationConfig{}, CapabilityTTL: time.Minute, MaxCapabilities: 1, MaxCapabilityRequest: 1024})
	if err != nil {
		t.Fatal(err)
	}
	routes := testHTTPRoutes(NewContextTelemetryHandler(receiver.Handler()))
	outer := NewHTTP(routes)
	response := httptest.NewRecorder()
	outer.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/c/abcdefghijkl/api/telemetry/v1/config", nil))
	if response.Code != http.StatusOK || !authorizer.sawScopedCookie {
		t.Fatalf("status=%d scoped=%t body=%s", response.Code, authorizer.sawScopedCookie, response.Body.String())
	}
}

type telemetryAuthorizationStub struct{ diagnostics int }

func (s *telemetryAuthorizationStub) TelemetryIdentity(context.Context, []byte) (app.TelemetryIdentity, error) {
	return app.TelemetryIdentity{}, errors.New("not used")
}
func (s *telemetryAuthorizationStub) AuthorizeTelemetry(app.TelemetryIdentity, string) error {
	return errors.New("not used")
}
func (s *telemetryAuthorizationStub) AuthorizeDiagnostics(string) error {
	s.diagnostics++
	return nil
}

func TestTelemetryAuthorizerRequiresExactBearerPrefix(t *testing.T) {
	stub := &telemetryAuthorizationStub{}
	authorizer := NewTelemetryAuthorizer(stub)
	for _, test := range []struct {
		name, authorization string
		wantAuthorized      bool
	}{
		{name: "lowercase_refused", authorization: "bearer secret"},
		{name: "uppercase_refused", authorization: "BEARER secret"},
		{name: "exact_prefix_accepted", authorization: "Bearer secret", wantAuthorized: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/internal/telemetry/metrics", nil)
			request.Header.Set("Authorization", test.authorization)
			before := stub.diagnostics
			err := authorizer.AuthorizeDiagnostics(request)
			if (err == nil) != test.wantAuthorized || stub.diagnostics-before != boolToInt(test.wantAuthorized) {
				t.Fatalf("err=%v calls=%d wantAuthorized=%t", err, stub.diagnostics-before, test.wantAuthorized)
			}
		})
	}
}

func testHTTPRoutes(contextTelemetry http.HandlerFunc) HTTPRoutes {
	handler := func(http.ResponseWriter, *http.Request) {}
	return HTTPRoutes{Health: handler, Login: handler, State: handler, Ready: handler, Arena: handler, ListRooms: handler, CreateRoom: handler, QuickRoom: handler, JoinRoom: handler, LeaveRoom: handler, Catalog: handler, Purchase: handler, Character: handler, Notifications: handler, Acknowledge: handler, WebSocket: handler, Telemetry: http.NotFoundHandler(), ContextTelemetry: contextTelemetry}
}

func boolToInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
