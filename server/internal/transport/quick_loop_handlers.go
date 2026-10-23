package transport

import (
	"context"
	"net/http"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
	"github.com/google/uuid"
)

func (h ProfileHandlers) ControlsIntro(w http.ResponseWriter, r *http.Request) {
	var request struct{}
	if DecodeOptionalJSONBody(w, r, 512, &request) != nil {
		fail(w, http.StatusBadRequest, "Некорректное подтверждение справки.")
		return
	}
	token, err := credential(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	service, ok := h.service.(interface {
		AcknowledgeControlsIntro(context.Context, []byte) (time.Time, error)
	})
	if !ok {
		fail(w, http.StatusServiceUnavailable, "Справка временно недоступна.")
		return
	}
	at, err := service.AcknowledgeControlsIntro(r.Context(), token)
	if err != nil {
		(StateHandler{}).stateError(w, err)
		return
	}
	jsonOut(w, http.StatusOK, map[string]any{"controls_intro_ack": at})
}

type ownedResults interface {
	ReadResult(context.Context, []byte, string) (*app.LastResult, error)
}

func (h RoomHandlers) ReleaseQuick(w http.ResponseWriter, r *http.Request) {
	var request struct {
		RoomID    string `json:"room_id"`
		MatchID   string `json:"match_id"`
		ReleaseID string `json:"release_id"`
	}
	if DecodeJSONBody(w, r, 1024, &request) != nil || uuid.Validate(request.RoomID) != nil || uuid.Validate(request.MatchID) != nil || uuid.Validate(request.ReleaseID) != nil {
		fail(w, http.StatusBadRequest, "Некорректный запрос выхода.")
		return
	}
	token, err := credential(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	service, ok := h.service.(interface {
		ReleaseQuick(context.Context, []byte, app.ReleaseQuickCommand) error
	})
	if !ok {
		fail(w, http.StatusServiceUnavailable, "Выход временно недоступен.")
		return
	}
	if err = service.ReleaseQuick(r.Context(), token, app.ReleaseQuickCommand{RoomID: request.RoomID, MatchID: request.MatchID, ReleaseID: request.ReleaseID}); err != nil {
		h.roomError(w, err)
		return
	}
	jsonOut(w, http.StatusOK, map[string]any{"released": true, "match_id": request.MatchID})
}

func newOwnedResultHandler(state app.State) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, err := credential(r)
		if err != nil {
			sessionError(w, err)
			return
		}
		matchID := r.PathValue("match_id")
		parsed, err := uuid.Parse(matchID)
		if err != nil {
			fail(w, http.StatusBadRequest, "Некорректный матч.")
			return
		}
		service, ok := state.(ownedResults)
		if !ok {
			fail(w, http.StatusServiceUnavailable, "Итоги временно недоступны.")
			return
		}
		value, err := service.ReadResult(r.Context(), token, parsed.String())
		if err != nil {
			(StateHandler{}).stateError(w, err)
			return
		}
		if value == nil {
			fail(w, http.StatusNotFound, "Подтверждённый итог матча пока недоступен.")
			return
		}
		jsonOut(w, http.StatusOK, lastResultResponseFromApp(value))
	}
}
