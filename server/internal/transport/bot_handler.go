package transport

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"github.com/Stasyamba/BombersOpensource/server/internal/botcontrol"
	"net/http"
	"strings"
)

type BotAdmission interface {
	AdmitBot(context.Context, string, string) ([]byte, error)
	CompleteBot(context.Context, string, string) error
}

type botAdmitRequest struct {
	Catalog      *botcontrol.CatalogBinding `json:"catalog,omitempty"`
	AssignmentID string                     `json:"assignment_id"`
	Ticket       string                     `json:"ticket"`
}

func NewBotCompleteHandler(service BotAdmission, gameToken string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		bearer := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if gameToken == "" || bearer == r.Header.Get("Authorization") || subtle.ConstantTimeCompare([]byte(bearer), []byte(gameToken)) != 1 {
			fail(w, http.StatusForbidden, "Доступ запрещён.")
			return
		}
		var input botAdmitRequest
		if DecodeJSONBody(w, r, 2048, &input) != nil || input.AssignmentID == "" || input.Ticket == "" {
			fail(w, http.StatusBadRequest, "Некорректное назначение.")
			return
		}
		if err := service.CompleteBot(r.Context(), input.AssignmentID, input.Ticket); err != nil {
			fail(w, http.StatusConflict, "Назначение недоступно.")
			return
		}
		jsonOut(w, http.StatusOK, map[string]bool{"ok": true})
	}
}

func NewBotAdmitHandler(service BotAdmission, gameToken string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		bearer := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if gameToken == "" || bearer == r.Header.Get("Authorization") || subtle.ConstantTimeCompare([]byte(bearer), []byte(gameToken)) != 1 {
			fail(w, http.StatusForbidden, "Доступ запрещён.")
			return
		}
		var input botAdmitRequest
		if DecodeJSONBody(w, r, 2048, &input) != nil || input.AssignmentID == "" || input.Ticket == "" {
			fail(w, http.StatusBadRequest, "Некорректное назначение.")
			return
		}
		var token []byte
		var err error
		if modern, ok := service.(interface {
			AdmitBotCatalog(context.Context, string, string, *botcontrol.CatalogBinding) ([]byte, error)
		}); ok {
			token, err = modern.AdmitBotCatalog(r.Context(), input.AssignmentID, input.Ticket, input.Catalog)
		} else if input.Catalog != nil {
			fail(w, http.StatusConflict, "Назначение недоступно.")
			return
		} else {
			token, err = service.AdmitBot(r.Context(), input.AssignmentID, input.Ticket)
		}
		if err != nil {
			fail(w, http.StatusConflict, "Назначение недоступно.")
			return
		}
		// This cookie is issued only after service-token and assignment-ticket
		// validation. Its Secure flag follows the internal hop, while public
		// browser cookies retain BOMBERS_COOKIE_SECURE behind HTTPS proxies.
		http.SetCookie(w, &http.Cookie{Name: cookieName, Value: base64.RawURLEncoding.EncodeToString(token), Path: "/", HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteLaxMode, MaxAge: 86400})
		jsonOut(w, http.StatusOK, map[string]bool{"ok": true})
	}
}
