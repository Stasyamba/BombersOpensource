package transport

import (
	"net/http"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
)

// Services names the application boundaries used by the current HTTP surface.
// Bootstrap constructs the owners; transport constructs handlers and routes.
type Services struct {
	Health               app.Health
	Profiles             app.Profile
	Distribution         *app.DistributionService
	DisableNicknameLogin bool
	State                app.State
	Lobby                app.Lobby
	Rooms                app.Rooms
	Notifications        app.Notifications
	Matches              app.MatchGateway
	Sockets              *SocketRegistry
	Telemetry            http.Handler
	BotAdmission         BotAdmission
	BotGameToken         string
}

func NewHandler(services Services) http.Handler {
	profiles := NewProfileHandlers(services.Profiles)
	profiles.disableNicknameLogin = services.DisableNicknameLogin
	lobby := NewLobbyHandlers(services.Lobby)
	rooms := NewRoomHandlers(services.Rooms)
	notifications := NewNotificationHandlers(services.Notifications)
	routes := HTTPRoutes{
		Health:        NewHealthHandler(services.Health),
		ItemSelection: profiles.ItemSelection, ShopOnboarding: profiles.ShopOnboarding, ControlsIntro: profiles.ControlsIntro, OwnedResult: newOwnedResultHandler(services.State), ReleaseQuick: rooms.ReleaseQuick,
		Login: profiles.Login, State: NewStateHandler(services.State), Ready: lobby.Ready, Arena: lobby.Arena,
		ListRooms: rooms.List, CreateRoom: rooms.Create, QuickRoom: rooms.Quick, CancelQuick: rooms.CancelQuick,
		JoinRoom: rooms.Join, RoomInvitation: rooms.Invitation, LeaveRoom: rooms.Leave, Catalog: profiles.Catalog,
		Purchase: profiles.Purchase, Character: profiles.Character, Notifications: notifications.List,
		Acknowledge: notifications.Acknowledge, WebSocket: NewMatchWebSocketHandler(services.Matches, services.Sockets),
	}
	if services.Distribution != nil {
		distribution := distributionHandlers{services.Distribution}
		routes.ProviderLogin, routes.PaymentOffers, routes.PaymentConfirm = distribution.login, distribution.offers, distribution.confirm
	}
	if services.Telemetry != nil {
		routes.Telemetry = services.Telemetry
		routes.ContextTelemetry = NewContextTelemetryHandler(services.Telemetry)
	}
	if services.BotAdmission != nil && services.BotGameToken != "" {
		routes.BotAdmit = NewBotAdmitHandler(services.BotAdmission, services.BotGameToken)
		routes.BotComplete = NewBotCompleteHandler(services.BotAdmission, services.BotGameToken)
	}
	return NewHTTP(routes)
}
