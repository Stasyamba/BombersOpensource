package transport

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/Stasyamba/BombersOpensource/server/internal/app"
	domain "github.com/Stasyamba/BombersOpensource/server/internal/profile"
	purchasestore "github.com/Stasyamba/BombersOpensource/server/internal/storage/purchase"
	"net/http"
)

func (h ProfileHandlers) ItemSelection(w http.ResponseWriter, r *http.Request) {
	var request struct {
		OperationID string          `json:"operation_id"`
		ItemCode    json.RawMessage `json:"item_code"`
	}
	if DecodeJSONBody(w, r, 1024, &request) != nil || !validOperationID(request.OperationID) || len(request.ItemCode) == 0 {
		fail(w, 400, "Некорректный выбор предмета.")
		return
	}
	code := ""
	if string(request.ItemCode) != "null" {
		if json.Unmarshal(request.ItemCode, &code) != nil || code == "" {
			fail(w, 400, "Некорректный предмет.")
			return
		}
	}
	token, err := credential(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	service, ok := h.service.(interface {
		SelectItemProfile(context.Context, []byte, app.ItemSelectionCommand) (app.ProfileResult, error)
	})
	if !ok {
		fail(w, 503, "Выбор пока недоступен.")
		return
	}
	out, err := service.SelectItemProfile(r.Context(), token, app.ItemSelectionCommand{OperationID: request.OperationID, Code: code})
	if err != nil {
		if isSessionFailure(err) {
			sessionError(w, err)
		} else if errors.Is(err, purchasestore.ErrSelectionLocked) {
			fail(w, 409, "Предмет можно сменить между матчами.")
		} else if errors.Is(err, purchasestore.ErrNotOwned) {
			fail(w, 409, "Сначала купи применение этого предмета.")
		} else {
			h.purchaseError(w, err)
		}
		return
	}
	jsonOut(w, 200, profileFromSnapshotAt(out.Snapshot, out.Levels, out.At))
}
func (h ProfileHandlers) ShopOnboarding(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Phase string           `json:"phase"`
		State domain.ShopStage `json:"state"`
	}
	if DecodeJSONBody(w, r, 512, &request) != nil || (request.Phase != "intro" && request.Phase != "offer") || (request.State != domain.ShopShown && request.State != domain.ShopDismissed) {
		fail(w, 400, "Некорректное подтверждение подсказки.")
		return
	}
	token, err := credential(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	service, ok := h.service.(interface {
		AdvanceShop(context.Context, []byte, string, domain.ShopStage) (domain.ShopStage, error)
	})
	if !ok {
		fail(w, 503, "Подсказка пока недоступна.")
		return
	}
	saved, err := service.AdvanceShop(r.Context(), token, request.Phase, request.State)
	if err != nil {
		(StateHandler{}).stateError(w, err)
		return
	}
	jsonOut(w, 200, map[string]any{"phase": request.Phase, "state": saved})
}
