package transport

import (
	"errors"
	"net/http"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
)

type LobbyHandlers struct{ service app.Lobby }

func NewLobbyHandlers(service app.Lobby) LobbyHandlers { return LobbyHandlers{service: service} }

func (h LobbyHandlers) Ready(w http.ResponseWriter, r *http.Request) {
	var request ReadyRequest
	if DecodeOptionalJSONBody(w, r, 512, &request) != nil {
		fail(w, http.StatusBadRequest, "Некорректные параметры готовности.")
		return
	}
	token, err := credential(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	if err := h.service.ReadyProfile(r.Context(), token); err != nil {
		h.readyError(w, err)
		return
	}
	jsonOut(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h LobbyHandlers) Arena(w http.ResponseWriter, r *http.Request) {
	var request ArenaRequest
	if DecodeJSONBody(w, r, 512, &request) != nil {
		fail(w, http.StatusBadRequest, "Выберите арену.")
		return
	}
	token, err := credential(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	code, err := h.service.SelectArena(r.Context(), token, request.Code)
	if err != nil {
		h.arenaError(w, err)
		return
	}
	jsonOut(w, http.StatusOK, map[string]string{"arena_code": code})
}

func (h LobbyHandlers) readyError(w http.ResponseWriter, err error) {
	switch {
	case isSessionFailure(err):
		sessionError(w, err)
	case errors.Is(err, app.ErrBusy):
		w.Header().Set("Retry-After", "1")
		fail(w, http.StatusServiceUnavailable, "Сервер занят, повторите запрос.")
	case errors.Is(err, app.ErrRoomRequired):
		fail(w, http.StatusConflict, "Сначала войдите в комнату.")
	case errors.Is(err, app.ErrPreparationChanged):
		fail(w, http.StatusConflict, "Подготовка изменилась, обновите комнату.")
	case errors.Is(err, app.ErrReadyConflict):
		fail(w, http.StatusConflict, "Операция подготовки конфликтует.")
	default:
		fail(w, http.StatusConflict, "Недостаточно энергии или сессия завершена.")
	}
}

func (h LobbyHandlers) arenaError(w http.ResponseWriter, err error) {
	switch {
	case isSessionFailure(err):
		sessionError(w, err)
	case errors.Is(err, app.ErrBusy):
		w.Header().Set("Retry-After", "1")
		fail(w, http.StatusServiceUnavailable, "Сервер занят, повторите запрос.")
	case errors.Is(err, app.ErrArenaUnavailable):
		fail(w, http.StatusBadRequest, "Арена недоступна.")
	case errors.Is(err, app.ErrRoomRequired):
		fail(w, http.StatusConflict, "Сначала войдите в комнату.")
	case errors.Is(err, app.ErrArenaLocked):
		fail(w, http.StatusConflict, "Карта уже зафиксирована для этого матча.")
	default:
		fail(w, http.StatusServiceUnavailable, "Сервер восстанавливает соединение с игрой.")
	}
}
