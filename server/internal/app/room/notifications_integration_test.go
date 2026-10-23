//go:build integration

package room

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/transport"
	"github.com/google/uuid"
)

type notificationHTTPPage struct {
	Notifications  []notificationHTTPView `json:"notifications"`
	HasMore        bool                   `json:"has_more"`
	ProfileVersion string                 `json:"profile_version"`
	HasUnread      bool                   `json:"has_unread"`
}

type notificationHTTPView struct {
	ID             string                    `json:"id"`
	ProfileVersion string                    `json:"profile_version"`
	ReadAt         *string                   `json:"read_at"`
	Type           string                    `json:"type"`
	Purchase       *notificationHTTPPurchase `json:"purchase"`
	Result         *notificationHTTPResult   `json:"result"`
}

type notificationHTTPPurchase struct {
	Code    string                           `json:"code"`
	Changes []notificationHTTPCurrencyChange `json:"changes"`
}

type notificationHTTPCurrencyChange struct {
	Currency string `json:"currency"`
	Delta    int64  `json:"delta"`
}

type notificationHTTPResult struct {
	MatchID               string `json:"match_id"`
	Gold                  int64  `json:"gold"`
	GoldSurvival          int64  `json:"gold_survival"`
	SurvivalCarryUSBefore int64  `json:"survival_carry_us_before"`
	SurvivalCarryUSAfter  int64  `json:"survival_carry_us_after"`
	MilestoneCrystals     int16  `json:"milestone_crystals"`
	LevelAwards           []struct {
		Level int    `json:"level"`
		Gold  *int64 `json:"gold"`
	} `json:"level_awards"`
}

func TestIntegrationNotifications_PaginationEnergyAndAtomicAcknowledgement(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	app, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	primary := notificationLogin(t, app, "Notifications primary")
	profileID := notificationProfileID(t, app, primary)
	if _, err := db.conn.Exec(ctx, "UPDATE wallets SET balance=22 WHERE profile_id=$1 AND currency='crystal'", profileID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.conn.Exec(ctx, "UPDATE profile_energy SET units=20, regen_anchor_at=clock_timestamp() WHERE profile_id=$1", profileID); err != nil {
		t.Fatal(err)
	}
	notificationSelectCharacter(t, app, primary, "r2-d3")
	if page := notificationPage(t, app, primary, 1); len(page.Notifications) != 0 || page.HasMore {
		t.Fatalf("character selection produced notification page=%+v", page)
	}
	// One energy offer proves notification details use the recipient's energy
	// ledger, and 20 ordinary offers exercise the limit+1 cursor close path.
	for index := 0; index < 21; index++ {
		code := "small-gold"
		if index == 0 {
			code = "small-energy"
		}
		notificationPurchase(t, app, primary, code)
	}
	page := notificationPage(t, app, primary, 20)
	if len(page.Notifications) != 20 || !page.HasMore || page.ProfileVersion == "" {
		t.Fatalf("page=%+v", page)
	}
	var energy *notificationHTTPView
	for index := range page.Notifications {
		if purchase := page.Notifications[index].Purchase; purchase != nil && purchase.Code == "small-energy" {
			energy = &page.Notifications[index]
			break
		}
	}
	energyChange := false
	if energy != nil {
		for _, change := range energy.Purchase.Changes {
			energyChange = energyChange || (change.Currency == "energy" && change.Delta == 10)
		}
	}
	if !energyChange {
		t.Fatalf("energy notification=%+v", energy)
	}

	first, second := page.Notifications[0].ID, page.Notifications[1].ID
	if got := notificationAck(t, app, primary, []string{first}); got != 1 {
		t.Fatalf("first ack=%d", got)
	}
	if got := notificationAck(t, app, primary, []string{first}); got != 1 {
		t.Fatalf("repeated ack=%d", got)
	}
	duplicate := httptest.NewRecorder()
	duplicateRequest := httptest.NewRequest(http.MethodPost, "/api/notifications/ack", strings.NewReader(fmt.Sprintf(`{"ids":[%q,%q]}`, second, strings.ToUpper(second))))
	duplicateRequest.Header.Set("Content-Type", "application/json")
	duplicateRequest.AddCookie(primary)
	app.Handler().ServeHTTP(duplicate, duplicateRequest)
	if duplicate.Code != http.StatusBadRequest {
		t.Fatalf("canonical duplicate status=%d body=%s", duplicate.Code, duplicate.Body.String())
	}
	foreign := notificationLogin(t, app, "Notifications foreign")
	if _, err := db.conn.Exec(ctx, "UPDATE wallets SET balance=1 WHERE profile_id=$1 AND currency='crystal'", notificationProfileID(t, app, foreign)); err != nil {
		t.Fatal(err)
	}
	notificationPurchase(t, app, foreign, "small-gold")
	foreignPage := notificationPage(t, app, foreign, 1)
	if len(foreignPage.Notifications) != 1 {
		t.Fatalf("foreign page=%+v", foreignPage)
	}
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/notifications/ack", strings.NewReader(fmt.Sprintf(`{"ids":[%q,%q]}`, second, foreignPage.Notifications[0].ID)))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(primary)
	app.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusNotFound {
		t.Fatalf("foreign batch status=%d body=%s", response.Code, response.Body.String())
	}
	remaining := notificationPage(t, app, primary, 50)
	for _, event := range remaining.Notifications {
		if event.ID == second {
			return
		}
	}
	t.Fatalf("foreign ACK partially delivered primary event %s", second)
}

func notificationLogin(t *testing.T, app *runtimeFixture, nickname string) *http.Cookie {
	t.Helper()
	response := httptest.NewRecorder()
	app.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(fmt.Sprintf(`{"nickname":%q}`, nickname))))
	if response.Code != http.StatusOK {
		t.Fatalf("login=%d body=%s", response.Code, response.Body.String())
	}
	return response.Result().Cookies()[0]
}

func notificationProfileID(t *testing.T, app *runtimeFixture, cookie *http.Cookie) string {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	request.AddCookie(cookie)
	login, err := app.resume(request)
	if err != nil {
		t.Fatal(err)
	}
	return login.Profile.ID
}

func notificationSelectCharacter(t *testing.T, app *runtimeFixture, cookie *http.Cookie, code string) {
	t.Helper()
	response := httptest.NewRecorder()
	body := fmt.Sprintf(`{"operation_id":%q,"character_code":%q}`, uuid.NewString(), code)
	request := httptest.NewRequest(http.MethodPost, "/api/character", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(cookie)
	app.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("select character=%d body=%s", response.Code, response.Body.String())
	}
}

func notificationPurchase(t *testing.T, app *runtimeFixture, cookie *http.Cookie, code string) {
	t.Helper()
	if _, err := app.pool.Exec(t.Context(), "UPDATE wallets SET balance=balance+1 WHERE profile_id=$1 AND currency='crystal'", notificationProfileID(t, app, cookie)); err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	body := fmt.Sprintf(`{"operation_id":%q,"kind":"offer","code":%q,"expected_price_crystal":1}`, uuid.NewString(), code)
	request := httptest.NewRequest(http.MethodPost, "/api/purchase", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(cookie)
	app.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("purchase %s=%d body=%s", code, response.Code, response.Body.String())
	}
}

func notificationPage(t *testing.T, app *runtimeFixture, cookie *http.Cookie, limit int) notificationHTTPPage {
	t.Helper()
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/notifications?limit=%d", limit), nil)
	request.AddCookie(cookie)
	app.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("page=%d body=%s", response.Code, response.Body.String())
	}
	var page notificationHTTPPage
	if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	return page
}

func notificationAck(t *testing.T, app *runtimeFixture, cookie *http.Cookie, ids []string) int {
	t.Helper()
	body, err := json.Marshal(transport.NotificationAckRequest{IDs: ids})
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/notifications/ack", strings.NewReader(string(body)))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(cookie)
	app.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("ack=%d body=%s", response.Code, response.Body.String())
	}
	var result struct {
		Acked int `json:"acked"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	return result.Acked
}
