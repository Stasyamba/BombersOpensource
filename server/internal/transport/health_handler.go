package transport

import (
	"net/http"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
)

func NewHealthHandler(service app.Health) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		if service.Health() != nil {
			jsonOut(w, http.StatusServiceUnavailable, map[string]string{"error": "Сервер восстанавливает соединение с игрой."})
			return
		}
		jsonOut(w, http.StatusOK, map[string]string{"status": "ok"})
	}
}
