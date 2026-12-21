package transport

import (
	"context"
	"net/http"
	"strings"
	"time"
)

// HTTPRoutes is the complete current playable HTTP surface. The callbacks are
// supplied by app composition; transport owns route registration, both public
// path families, and browser-origin protection.
type HTTPRoutes struct {
	ItemSelection    http.HandlerFunc
	ShopOnboarding   http.HandlerFunc
	ControlsIntro    http.HandlerFunc
	OwnedResult      http.HandlerFunc
	ReleaseQuick     http.HandlerFunc
	Health           http.HandlerFunc
	Login            http.HandlerFunc
	ProviderLogin    http.HandlerFunc
	PaymentOffers    http.HandlerFunc
	PaymentConfirm   http.HandlerFunc
	State            http.HandlerFunc
	Ready            http.HandlerFunc
	Arena            http.HandlerFunc
	ListRooms        http.HandlerFunc
	CreateRoom       http.HandlerFunc
	QuickRoom        http.HandlerFunc
	CancelQuick      http.HandlerFunc
	JoinRoom         http.HandlerFunc
	RoomInvitation   http.HandlerFunc
	LeaveRoom        http.HandlerFunc
	Catalog          http.HandlerFunc
	Purchase         http.HandlerFunc
	Character        http.HandlerFunc
	Notifications    http.HandlerFunc
	Acknowledge      http.HandlerFunc
	WebSocket        http.HandlerFunc
	Telemetry        http.Handler
	ContextTelemetry http.HandlerFunc
	BotAdmit         http.HandlerFunc
	BotComplete      http.HandlerFunc
}

// NewHTTP registers the stable direct and /c/{context} routes once. Its
// bounded HTTP slots and request deadline are transport limits; application
// readiness/purchase serialization remains a separate app concern.
func NewHTTP(routes HTTPRoutes) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", routes.Health)
	mux.HandleFunc("GET /ws", routes.WebSocket)
	if routes.BotAdmit != nil {
		mux.HandleFunc("POST /internal/bots/admit", routes.BotAdmit)
	}
	if routes.BotComplete != nil {
		mux.HandleFunc("POST /internal/bots/complete", routes.BotComplete)
	}
	register := func(prefix string) {
		mux.HandleFunc("POST "+prefix+"/login", routes.Login)
		if routes.ProviderLogin != nil {
			mux.HandleFunc("POST "+prefix+"/login/provider", routes.ProviderLogin)
		}
		if routes.PaymentOffers != nil {
			mux.HandleFunc("GET "+prefix+"/payments/offers", routes.PaymentOffers)
			mux.HandleFunc("POST "+prefix+"/payments/confirm", routes.PaymentConfirm)
		}
		if routes.ItemSelection != nil {
			mux.HandleFunc("POST "+prefix+"/item-selection", routes.ItemSelection)
		}
		if routes.ShopOnboarding != nil {
			mux.HandleFunc("POST "+prefix+"/profile/shop-onboarding", routes.ShopOnboarding)
		}
		if routes.ControlsIntro != nil {
			mux.HandleFunc("POST "+prefix+"/profile/controls-intro", routes.ControlsIntro)
		}
		if routes.OwnedResult != nil {
			mux.HandleFunc("GET "+prefix+"/results/{match_id}", routes.OwnedResult)
		}
		if routes.ReleaseQuick != nil {
			mux.HandleFunc("POST "+prefix+"/rooms/quick/release", routes.ReleaseQuick)
		}
		mux.HandleFunc("GET "+prefix+"/state", routes.State)
		mux.HandleFunc("POST "+prefix+"/ready", routes.Ready)
		mux.HandleFunc("POST "+prefix+"/arena", routes.Arena)
		mux.HandleFunc("GET "+prefix+"/rooms", routes.ListRooms)
		mux.HandleFunc("POST "+prefix+"/rooms/create", routes.CreateRoom)
		mux.HandleFunc("POST "+prefix+"/rooms/quick", routes.QuickRoom)
		if routes.CancelQuick != nil {
			mux.HandleFunc("POST "+prefix+"/rooms/quick/cancel", routes.CancelQuick)
		}
		mux.HandleFunc("POST "+prefix+"/rooms/join", routes.JoinRoom)
		if routes.RoomInvitation != nil {
			mux.HandleFunc("POST "+prefix+"/rooms/invitation", routes.RoomInvitation)
		}
		mux.HandleFunc("POST "+prefix+"/rooms/leave", routes.LeaveRoom)
		mux.HandleFunc("GET "+prefix+"/catalog", routes.Catalog)
		mux.HandleFunc("POST "+prefix+"/purchase", routes.Purchase)
		mux.HandleFunc("POST "+prefix+"/character", routes.Character)
		mux.HandleFunc("GET "+prefix+"/notifications", routes.Notifications)
		mux.HandleFunc("POST "+prefix+"/notifications/ack", routes.Acknowledge)
	}
	register("/api")
	register("/c/{context}/api")
	mux.HandleFunc("GET /c/{context}/ws", routes.WebSocket)
	if routes.Telemetry != nil {
		mux.Handle("/api/telemetry/", routes.Telemetry)
		mux.Handle("/internal/telemetry/", routes.Telemetry)
		mux.Handle("/c/{context}/api/telemetry/", routes.ContextTelemetry)
	}
	return lobbyAdmissionHandler(http.NewCrossOriginProtection().Handler(mux))
}

func lobbyAdmissionHandler(next http.Handler) http.Handler {
	slots := make(chan struct{}, 8)
	return http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if !isLobbyRequest(request) {
			next.ServeHTTP(w, request)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			w.Header().Set("Retry-After", "1")
			writeBusy(w)
			return
		}
		ctx, cancel := context.WithTimeout(request.Context(), 2*time.Second)
		defer cancel()
		next.ServeHTTP(w, request.WithContext(ctx))
	})
}

func isLobbyRequest(request *http.Request) bool {
	if request.Method != http.MethodGet && request.Method != http.MethodPost {
		return false
	}
	path := request.URL.Path
	if path == "/healthz" || path == "/ws" || strings.HasSuffix(path, "/ws") ||
		path == "/api/notifications" || strings.HasSuffix(path, "/api/notifications") ||
		path == "/api/notifications/ack" || strings.HasSuffix(path, "/api/notifications/ack") ||
		strings.HasPrefix(path, "/api/telemetry/") || strings.HasPrefix(path, "/internal/telemetry/") || strings.Contains(path, "/api/telemetry/") {
		return false
	}
	return strings.HasPrefix(path, "/api/") || strings.Contains(path, "/api/")
}

func writeBusy(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusServiceUnavailable)
	_, _ = w.Write([]byte(`{"error":"Сервер занят, повторите запрос."}` + "\n"))
}
