package transport

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
	"github.com/google/uuid"
)

func TestNotificationCursor_BindsOrderingView(t *testing.T) {
	id := uuid.NewString()
	uppercaseID := strings.ToUpper(id)
	encoded := encodeNotificationCursor(app.NotificationUnread, app.NotificationCursor{ProfileVersion: 42, ID: uppercaseID})
	cursor, err := decodeNotificationCursor(encoded, app.NotificationUnread)
	if err != nil || cursor == nil || cursor.ProfileVersion != 42 || cursor.ID != id {
		t.Fatalf("cursor=%+v err=%v", cursor, err)
	}
	if _, err := decodeNotificationCursor(encoded, app.NotificationHistory); err == nil {
		t.Fatal("history accepted unread ordering cursor")
	}
}

func TestNotificationCursor_RejectsOversizedInput(t *testing.T) {
	if _, err := decodeNotificationCursor(string(make([]byte, maxNotificationCursorLength+1)), app.NotificationUnread); err == nil {
		t.Fatal("oversized cursor was accepted")
	}
}

func TestNotificationHandlersListPreservesQueryErrorsBeforeAuthentication(t *testing.T) {
	handler := NotificationHandlers{}
	for _, test := range []struct {
		name, query, want string
	}{
		{name: "view_first", query: "?view=other&limit=0&after=%25", want: `{"error":"Некорректные параметры уведомлений."}` + "\n"},
		{name: "limit_second", query: "?limit=0&after=%25", want: `{"error":"Некорректный размер страницы уведомлений."}` + "\n"},
		{name: "cursor_third", query: "?after=%25", want: `{"error":"Некорректный курсор уведомлений."}` + "\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.List(response, httptest.NewRequest(http.MethodGet, "/api/notifications"+test.query, nil))
			if response.Code != http.StatusBadRequest || response.Body.String() != test.want {
				t.Fatalf("status=%d body=%q want=%q", response.Code, response.Body.String(), test.want)
			}
		})
	}
}

func TestNotificationResponseFromAppPreservesNilChangesJSON(t *testing.T) {
	response := notificationResponseFromApp(app.Notification{Purchase: &app.NotificationPurchase{Kind: "item", Code: "small-gold"}})
	encoded, err := json.Marshal(struct {
		Purchase *notificationPurchaseResponse `json:"purchase"`
	}{Purchase: response.Purchase})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(encoded), `{"purchase":{"kind":"item","code":"small-gold","changes":null}}`; got != want {
		t.Fatalf("json=%s want=%s", got, want)
	}
}
