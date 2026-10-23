package transport

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
	"github.com/google/uuid"
)

const (
	maxNotificationAckIDs       = 50
	defaultNotificationPageSize = 20
	maxNotificationCursorLength = 512
)

type NotificationHandlers struct{ service app.Notifications }

func NewNotificationHandlers(service app.Notifications) NotificationHandlers {
	return NotificationHandlers{service: service}
}

func (h NotificationHandlers) List(w http.ResponseWriter, r *http.Request) {
	request, err := notificationPageRequest(r)
	if err != nil {
		switch notificationQueryErrorKind(err) {
		case notificationQueryLimit:
			fail(w, http.StatusBadRequest, "Некорректный размер страницы уведомлений.")
		case notificationQueryCursor:
			fail(w, http.StatusBadRequest, "Некорректный курсор уведомлений.")
		default:
			fail(w, http.StatusBadRequest, "Некорректные параметры уведомлений.")
		}
		return
	}
	token, err := credential(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	page, err := h.service.ListNotifications(r.Context(), token, request)
	if err != nil {
		h.listError(w, err)
		return
	}
	jsonOut(w, http.StatusOK, notificationPageResponseFromApp(page, request.View))
}

type notificationQueryError string

const (
	notificationQueryView   notificationQueryError = "view"
	notificationQueryLimit  notificationQueryError = "limit"
	notificationQueryCursor notificationQueryError = "cursor"
)

func (e notificationQueryError) Error() string { return string(e) }

func notificationQueryErrorKind(err error) notificationQueryError {
	var queryError notificationQueryError
	if errors.As(err, &queryError) {
		return queryError
	}
	return ""
}

func (h NotificationHandlers) Acknowledge(w http.ResponseWriter, r *http.Request) {
	var request NotificationAckRequest
	if DecodeJSONBody(w, r, 4096, &request) != nil || !canonicalNotificationIDs(request.IDs) {
		fail(w, http.StatusBadRequest, "Некорректные уведомления для подтверждения.")
		return
	}
	token, err := credential(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	acked, err := h.service.AcknowledgeNotifications(r.Context(), token, request.IDs)
	if err != nil {
		h.acknowledgeError(w, err)
		return
	}
	jsonOut(w, http.StatusOK, notificationAckResponse{Acked: acked})
}

func canonicalNotificationIDs(ids []string) bool {
	if len(ids) == 0 || len(ids) > maxNotificationAckIDs {
		return false
	}
	seen := make(map[string]struct{}, len(ids))
	for index, id := range ids {
		parsed, err := uuid.Parse(id)
		if err != nil {
			return false
		}
		canonical := parsed.String()
		if _, duplicate := seen[canonical]; duplicate {
			return false
		}
		seen[canonical] = struct{}{}
		ids[index] = canonical
	}
	return true
}

func (h NotificationHandlers) acknowledgeError(w http.ResponseWriter, err error) {
	switch {
	case isSessionFailure(err):
		sessionError(w, err)
	case errors.Is(err, app.ErrNotificationBusy):
		fail(w, http.StatusServiceUnavailable, "Очередь уведомлений занята, повторите запрос.")
	case errors.Is(err, app.ErrNotificationInvalid):
		fail(w, http.StatusBadRequest, "Некорректные уведомления для подтверждения.")
	case errors.Is(err, app.ErrNotificationNotFound):
		fail(w, http.StatusNotFound, "Уведомление не найдено.")
	default:
		fail(w, http.StatusServiceUnavailable, "Не удалось подтвердить уведомления.")
	}
}

func (h NotificationHandlers) listError(w http.ResponseWriter, err error) {
	switch {
	case isSessionFailure(err):
		sessionError(w, err)
	case errors.Is(err, app.ErrNotificationBusy):
		fail(w, http.StatusServiceUnavailable, "Очередь уведомлений занята, повторите запрос.")
	case errors.Is(err, app.ErrNotificationInvalid):
		fail(w, http.StatusBadRequest, "Некорректные параметры уведомлений.")
	default:
		fail(w, http.StatusServiceUnavailable, "Не удалось прочитать уведомления.")
	}
}

func notificationPageRequest(r *http.Request) (app.NotificationPageRequest, error) {
	view, err := notificationViewFromQuery(r.URL.Query().Get("view"))
	if err != nil {
		return app.NotificationPageRequest{}, err
	}
	limit, err := notificationLimit(r.URL.Query().Get("limit"))
	if err != nil {
		return app.NotificationPageRequest{}, err
	}
	after, err := decodeNotificationCursor(r.URL.Query().Get("after"), view)
	if err != nil {
		return app.NotificationPageRequest{}, err
	}
	return app.NotificationPageRequest{View: view, Limit: limit, After: after}, nil
}

func notificationViewFromQuery(value string) (app.NotificationView, error) {
	switch value {
	case "", string(app.NotificationUnread):
		return app.NotificationUnread, nil
	case string(app.NotificationHistory):
		return app.NotificationHistory, nil
	default:
		return "", notificationQueryView
	}
}

func notificationLimit(value string) (int, error) {
	if value == "" {
		return defaultNotificationPageSize, nil
	}
	limit, err := strconv.Atoi(value)
	if err != nil || limit < 1 || limit > maxNotificationAckIDs {
		return 0, notificationQueryLimit
	}
	return limit, nil
}

type notificationCursor struct {
	View           app.NotificationView `json:"view"`
	ProfileVersion int64                `json:"profile_version"`
	ID             string               `json:"id"`
}

func encodeNotificationCursor(view app.NotificationView, cursor app.NotificationCursor) string {
	encoded, _ := json.Marshal(notificationCursor{View: view, ProfileVersion: cursor.ProfileVersion, ID: cursor.ID})
	return base64.RawURLEncoding.EncodeToString(encoded)
}

func decodeNotificationCursor(value string, view app.NotificationView) (*app.NotificationCursor, error) {
	if value == "" {
		return nil, nil
	}
	if len(value) > maxNotificationCursorLength {
		return nil, notificationQueryCursor
	}
	decoded, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return nil, notificationQueryCursor
	}
	var cursor notificationCursor
	if err := json.Unmarshal(decoded, &cursor); err != nil || cursor.View != view || cursor.ProfileVersion < 1 {
		return nil, notificationQueryCursor
	}
	parsed, err := uuid.Parse(cursor.ID)
	if err != nil {
		return nil, notificationQueryCursor
	}
	return &app.NotificationCursor{ProfileVersion: cursor.ProfileVersion, ID: parsed.String()}, nil
}

type notificationAckResponse struct {
	Acked int `json:"acked"`
}

type notificationPageResponse struct {
	Notifications  []notificationResponse `json:"notifications"`
	NextCursor     *string                `json:"next_cursor"`
	HasMore        bool                   `json:"has_more"`
	HasUnread      bool                   `json:"has_unread"`
	ProfileVersion string                 `json:"profile_version"`
}

type notificationResponse struct {
	ID             string                        `json:"id"`
	ProfileVersion string                        `json:"profile_version"`
	CreatedAt      string                        `json:"created_at"`
	ReadAt         *string                       `json:"read_at,omitempty"`
	Type           string                        `json:"type"`
	Purchase       *notificationPurchaseResponse `json:"purchase,omitempty"`
	Result         *notificationResultResponse   `json:"result,omitempty"`
}

type notificationPurchaseResponse struct {
	Kind    string                       `json:"kind"`
	Code    string                       `json:"code"`
	Changes []notificationCurrencyChange `json:"changes"`
}

type notificationCurrencyChange struct {
	Currency string `json:"currency"`
	Delta    int64  `json:"delta"`
}

type notificationResultResponse struct {
	MatchID               string                   `json:"match_id"`
	State                 string                   `json:"state"`
	Outcome               string                   `json:"outcome,omitempty"`
	PlaceFrom             int                      `json:"place_from,omitempty"`
	PlaceTo               int                      `json:"place_to,omitempty"`
	XP                    int64                    `json:"xp"`
	Gold                  int64                    `json:"gold"`
	GoldSurvival          int64                    `json:"gold_survival"`
	SurvivalCarryUSBefore int64                    `json:"survival_carry_us_before"`
	SurvivalCarryUSAfter  int64                    `json:"survival_carry_us_after"`
	MilestoneCrystals     int16                    `json:"milestone_crystals"`
	EntryEnergy           int                      `json:"entry_energy"`
	EnergyRefunded        *int64                   `json:"energy_refunded,omitempty"`
	EndedAt               string                   `json:"ended_at"`
	Resources             []notificationResource   `json:"resources"`
	LevelAwards           []notificationLevelAward `json:"level_awards"`
}

type notificationResource struct {
	Kind   string `json:"kind"`
	Amount int64  `json:"amount"`
}

type notificationLevelAward struct {
	Level         int    `json:"level"`
	Gold          *int64 `json:"gold,omitempty"`
	MinimumEnergy *int64 `json:"minimum_energy,omitempty"`
}

func notificationPageResponseFromApp(page app.NotificationPage, view app.NotificationView) notificationPageResponse {
	result := notificationPageResponse{Notifications: make([]notificationResponse, 0, len(page.Notifications)), HasMore: page.HasMore, HasUnread: page.HasUnread, ProfileVersion: strconv.FormatInt(page.ProfileVersion, 10)}
	if page.Next != nil {
		next := encodeNotificationCursor(view, *page.Next)
		result.NextCursor = &next
	}
	for _, value := range page.Notifications {
		result.Notifications = append(result.Notifications, notificationResponseFromApp(value))
	}
	return result
}

func notificationResponseFromApp(value app.Notification) notificationResponse {
	result := notificationResponse{ID: value.ID, ProfileVersion: strconv.FormatInt(value.ProfileVersion, 10), CreatedAt: value.CreatedAt.UTC().Format(time.RFC3339Nano), Type: value.Type}
	if value.ReadAt != nil {
		readAt := value.ReadAt.UTC().Format(time.RFC3339Nano)
		result.ReadAt = &readAt
	}
	if value.Purchase != nil {
		var changes []notificationCurrencyChange
		if value.Purchase.Changes != nil {
			changes = make([]notificationCurrencyChange, len(value.Purchase.Changes))
			for index, change := range value.Purchase.Changes {
				changes[index] = notificationCurrencyChange{Currency: change.Currency, Delta: change.Delta}
			}
		}
		result.Purchase = &notificationPurchaseResponse{Kind: value.Purchase.Kind, Code: value.Purchase.Code, Changes: changes}
	}
	if value.Result != nil {
		resources := make([]notificationResource, len(value.Result.Resources))
		for index, resource := range value.Result.Resources {
			resources[index] = notificationResource{Kind: resource.Kind, Amount: resource.Amount}
		}
		awards := make([]notificationLevelAward, len(value.Result.LevelAwards))
		for index, award := range value.Result.LevelAwards {
			awards[index] = notificationLevelAward{Level: award.Level, Gold: award.Gold, MinimumEnergy: award.MinimumEnergy}
		}
		result.Result = &notificationResultResponse{MatchID: value.Result.MatchID, State: value.Result.State, Outcome: value.Result.Outcome, PlaceFrom: value.Result.PlaceFrom, PlaceTo: value.Result.PlaceTo, XP: value.Result.XP, Gold: value.Result.Gold, GoldSurvival: value.Result.GoldSurvival, SurvivalCarryUSBefore: value.Result.SurvivalCarryUSBefore, SurvivalCarryUSAfter: value.Result.SurvivalCarryUSAfter, MilestoneCrystals: value.Result.MilestoneCrystals, EntryEnergy: value.Result.EntryEnergy, EnergyRefunded: value.Result.EnergyRefunded, EndedAt: value.Result.EndedAt.UTC().Format(time.RFC3339Nano), Resources: resources, LevelAwards: awards}
	}
	return result
}
