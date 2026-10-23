package app

import "context"

// TelemetryIdentity is an authenticated runtime fact without HTTP or cookie
// details. Transport obtains the credential before asking app to resolve it.
type TelemetryIdentity struct {
	ProfileID string
	SessionID string
}

// TelemetryAuthorizer owns participation and diagnostics authorization.
// Request paths, cookies, and Authorization header parsing remain transport.
type TelemetryAuthorizer interface {
	TelemetryIdentity(context.Context, []byte) (TelemetryIdentity, error)
	AuthorizeTelemetry(TelemetryIdentity, string) error
	AuthorizeDiagnostics(string) error
}
