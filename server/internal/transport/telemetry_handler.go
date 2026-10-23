package transport

import (
	"context"
	"net/http"
	"strings"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
)

type TelemetryAuthorizer struct{ service app.TelemetryAuthorizer }

func NewTelemetryAuthorizer(service app.TelemetryAuthorizer) TelemetryAuthorizer {
	return TelemetryAuthorizer{service: service}
}

func (a TelemetryAuthorizer) AuthorizeTelemetry(request *http.Request, matchID string) error {
	token, err := credential(request)
	if err != nil {
		return err
	}
	identity, err := a.service.TelemetryIdentity(request.Context(), token)
	if err != nil {
		return err
	}
	return a.service.AuthorizeTelemetry(identity, matchID)
}

func (a TelemetryAuthorizer) AuthorizeDiagnostics(request *http.Request) error {
	provided := request.Header.Get("Authorization")
	const prefix = "Bearer "
	if len(provided) < len(prefix) || provided[:len(prefix)] != prefix {
		return errSessionCredential
	}
	return a.service.AuthorizeDiagnostics(provided[len(prefix):])
}

type telemetryContextKey struct{}

// NewContextTelemetryHandler restores the receiver's fixed /api path while
// retaining the validated context ID for its scoped cookie lookup.
func NewContextTelemetryHandler(receiver http.Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if receiver == nil || contextID(r) == "" {
			fail(w, http.StatusNotFound, "Телеметрия недоступна.")
			return
		}
		rewritten, ok := contextTelemetryRequest(r)
		if !ok {
			fail(w, http.StatusNotFound, "Телеметрия недоступна.")
			return
		}
		receiver.ServeHTTP(w, rewritten)
	}
}

func contextTelemetryRequest(r *http.Request) (*http.Request, bool) {
	scoped := contextID(r)
	prefix := "/c/" + scoped + "/api/telemetry/"
	if scoped == "" || !strings.HasPrefix(r.URL.Path, prefix) {
		return nil, false
	}
	clone := r.Clone(context.WithValue(r.Context(), telemetryContextKey{}, scoped))
	clone.URL.Path = "/api/telemetry/" + strings.TrimPrefix(r.URL.Path, prefix)
	return clone, true
}
