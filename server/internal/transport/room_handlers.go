package transport

import (
	"context"
	"errors"
	"github.com/google/uuid"
	"net/http"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
)

type RoomHandlers struct{ service app.Rooms }

func NewRoomHandlers(service app.Rooms) RoomHandlers { return RoomHandlers{service: service} }

func (h RoomHandlers) List(w http.ResponseWriter, r *http.Request) {
	token, err := credential(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	rooms, err := h.service.ListRooms(r.Context(), token)
	if err != nil {
		h.roomError(w, err)
		return
	}
	jsonOut(w, http.StatusOK, map[string]any{"rooms": roomResponses(rooms)})
}

func (h RoomHandlers) Create(w http.ResponseWriter, r *http.Request) {
	var request CreateRoomRequest
	if DecodeJSONBody(w, r, 2048, &request) != nil {
		fail(w, http.StatusBadRequest, "Некорректные параметры комнаты.")
		return
	}
	token, err := credential(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	created, err := h.service.CreateRoom(r.Context(), token, app.CreateRoomCommand{Title: request.Title, LocationCode: request.LocationCode, Private: request.Private, Password: request.Password, Capacity: request.Capacity})
	if err != nil {
		h.roomError(w, err)
		return
	}
	jsonOut(w, http.StatusOK, map[string]any{"room": roomResponseFromApp(created)})
}

func (h RoomHandlers) Quick(w http.ResponseWriter, r *http.Request) {
	var request QuickRoomRequest
	if DecodeJSONBody(w, r, 512, &request) != nil || request.SearchID != "" && uuid.Validate(request.SearchID) != nil {
		fail(w, http.StatusBadRequest, "Выберите доступную локацию.")
		return
	}
	token, err := credential(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	var quickErr error
	if quick, ok := h.service.(app.QuickSearch); ok {
		quickErr = quick.StartQuick(r.Context(), token, app.QuickCommand{LocationCode: request.LocationCode, SearchID: request.SearchID})
	} else {
		quickErr = h.service.QuickRoom(r.Context(), token, request.LocationCode)
	}
	if err := quickErr; err != nil {
		h.roomError(w, err)
		return
	}
	jsonOut(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h RoomHandlers) CancelQuick(w http.ResponseWriter, r *http.Request) {
	var request CancelQuickRequest
	if DecodeOptionalJSONBody(w, r, 512, &request) != nil || request.SearchID != "" && uuid.Validate(request.SearchID) != nil {
		fail(w, http.StatusBadRequest, "Некорректный поиск игры.")
		return
	}
	token, err := credential(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	quick, ok := h.service.(app.QuickSearch)
	if !ok {
		fail(w, http.StatusServiceUnavailable, "Быстрая игра недоступна.")
		return
	}
	if err := quick.CancelQuick(r.Context(), token, request.SearchID); err != nil {
		h.roomError(w, err)
		return
	}
	jsonOut(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h RoomHandlers) Invitation(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var request struct {
		InviteToken string `json:"invite_token"`
	}
	if DecodeJSONBody(w, r, 256, &request) != nil || request.InviteToken == "" {
		fail(w, http.StatusBadRequest, "Некорректная ссылка на комнату.")
		return
	}
	invitations, ok := h.service.(app.RoomInvitations)
	if !ok {
		h.roomError(w, app.ErrRoomUnavailable)
		return
	}
	room, err := invitations.PreviewInvitation(request.InviteToken)
	if err != nil {
		h.roomError(w, err)
		return
	}
	jsonOut(w, http.StatusOK, map[string]string{
		"title": room.Title, "short_code": room.ShortCode, "location_code": room.LocationCode,
	})
}

func (h RoomHandlers) Join(w http.ResponseWriter, r *http.Request) {
	var request JoinRoomRequest
	if DecodeJSONBody(w, r, 1024, &request) != nil ||
		(request.RoomID == "") == (request.InviteToken == "") ||
		request.InviteToken != "" && request.Password != "" {
		fail(w, http.StatusBadRequest, "Некорректный идентификатор комнаты.")
		return
	}
	token, err := credential(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	if err := h.service.JoinRoom(r.Context(), token, app.JoinRoomCommand{
		RoomID: request.RoomID, Password: request.Password, InviteToken: request.InviteToken,
	}); err != nil {
		h.roomError(w, err)
		return
	}
	jsonOut(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h RoomHandlers) Leave(w http.ResponseWriter, r *http.Request) {
	var request LeaveRoomRequest
	if DecodeOptionalJSONBody(w, r, 512, &request) != nil {
		fail(w, http.StatusBadRequest, "Некорректные параметры выхода.")
		return
	}
	token, err := credential(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	var leaveErr error
	if request.RoomID != "" && uuid.Validate(request.RoomID) != nil || request.MatchID != "" && uuid.Validate(request.MatchID) != nil {
		fail(w, http.StatusBadRequest, "Некорректная комната или матч.")
		return
	}
	if expected, ok := h.service.(interface {
		LeaveRoomExpected(context.Context, []byte, bool, string, string) error
	}); ok {
		leaveErr = expected.LeaveRoomExpected(r.Context(), token, request.Forfeit, request.RoomID, request.MatchID)
	} else {
		leaveErr = h.service.LeaveRoom(r.Context(), token, request.Forfeit)
	}
	if err := leaveErr; err != nil {
		h.leaveError(w, err)
		return
	}
	jsonOut(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h RoomHandlers) roomError(w http.ResponseWriter, err error) {
	switch {
	case isSessionFailure(err):
		sessionError(w, err)
	case errors.Is(err, app.ErrBusy):
		w.Header().Set("Retry-After", "1")
		fail(w, http.StatusServiceUnavailable, "Сервер занят, повторите запрос.")
	case errors.Is(err, app.ErrRoomNotFound):
		fail(w, http.StatusNotFound, "Комната не найдена.")
	case errors.Is(err, app.ErrRoomFull):
		fail(w, http.StatusConflict, "Комната уже заполнена.")
	case errors.Is(err, app.ErrMatchStarted):
		fail(w, http.StatusConflict, "Матч в комнате уже начался.")
	case errors.Is(err, app.ErrForfeitRequired):
		fail(w, http.StatusConflict, "Матч уже начался; подтвердите выход с поражением.")
	case errors.Is(err, app.ErrWrongRoomPassword):
		fail(w, http.StatusForbidden, "Неверный пароль комнаты.")
	case errors.Is(err, app.ErrLocationLocked):
		fail(w, http.StatusForbidden, "Локация недоступна.")
	case errors.Is(err, app.ErrInsufficientEnergy):
		fail(w, http.StatusConflict, "Недостаточно энергии.")
	case errors.Is(err, app.ErrRoomSessionActive):
		fail(w, http.StatusConflict, "Профиль уже занят активной сессией.")
	case errors.Is(err, app.ErrRoomKind), errors.Is(err, app.ErrQuickStale):
		fail(w, http.StatusConflict, "Этот поиск игры уже изменился.")
	case errors.Is(err, app.ErrRoomInvalid):
		fail(w, http.StatusBadRequest, "Некорректные параметры комнаты.")
	default:
		fail(w, http.StatusServiceUnavailable, "Комната временно недоступна.")
	}
}

func (h RoomHandlers) leaveError(w http.ResponseWriter, err error) {
	switch {
	case isSessionFailure(err):
		sessionError(w, err)
	case errors.Is(err, app.ErrBusy):
		w.Header().Set("Retry-After", "1")
		fail(w, http.StatusServiceUnavailable, "Сервер занят, повторите запрос.")
	case errors.Is(err, app.ErrRoomNotMember):
		fail(w, http.StatusConflict, "Вы не состоите в комнате.")
	case errors.Is(err, app.ErrForfeitRequired):
		fail(w, http.StatusConflict, "Подтвердите поражение для выхода из матча.")
	case errors.Is(err, app.ErrMatchBusy):
		fail(w, http.StatusServiceUnavailable, "Матч занят, повторите выход.")
	case errors.Is(err, app.ErrPreparationChanged):
		fail(w, http.StatusConflict, "Подготовка изменилась, обновите комнату.")
	case errors.Is(err, app.ErrReadyConflict):
		fail(w, http.StatusConflict, "Операция подготовки конфликтует.")
	case errors.Is(err, app.ErrReadyRefused):
		fail(w, http.StatusConflict, "Недостаточно энергии или сессия завершена.")
	default:
		h.roomError(w, err)
	}
}

type roomResponse struct {
	ID           string `json:"id"`
	ShortCode    string `json:"short_code"`
	Title        string `json:"title"`
	LocationCode string `json:"location_code"`
	Private      bool   `json:"private"`
	Capacity     int    `json:"capacity"`
	MemberCount  int    `json:"member_count"`
	Started      bool   `json:"started"`
	ArenaCode    string `json:"arena_code"`
	Kind         string `json:"kind"`
}

func roomResponses(values []app.Room) []roomResponse {
	result := make([]roomResponse, 0, len(values))
	for _, value := range values {
		result = append(result, roomResponseFromApp(value))
	}
	return result
}

func roomResponseFromApp(value app.Room) roomResponse {
	return roomResponse{ID: value.ID, ShortCode: value.ShortCode, Title: value.Title, LocationCode: value.LocationCode, Private: value.Private, Capacity: value.Capacity, MemberCount: value.MemberCount, Started: value.Started, ArenaCode: value.ArenaCode, Kind: value.Kind}
}
