package app

import (
	"context"
	"encoding/json"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	outboxstore "github.com/Stasyamba/BombersOpensource/server/internal/storage/outbox"
	"github.com/google/uuid"
)

const (
	notificationSQLTimeout = 2 * time.Second
	// NotificationJobLimit bounds simultaneous notification reads or acknowledgements.
	NotificationJobLimit = 4
)

var notificationCode = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

type purchasePayload struct {
	Kind string `json:"kind"`
	Code string `json:"code"`
}
type resultPayload struct {
	MatchID string `json:"match_id"`
	State   string `json:"state"`
}

// NotificationService owns notification admission and recipient-scoped read
// projection. It has no room, match, socket, or HTTP dependency.
type NotificationService struct {
	sessions *session.Manager
	outbox   *outboxstore.Store
	jobs     chan struct{}
}

func NewNotificationService(sessions *session.Manager, outbox *outboxstore.Store) *NotificationService {
	return &NotificationService{sessions: sessions, outbox: outbox, jobs: make(chan struct{}, NotificationJobLimit)}
}

func (o *NotificationService) ListNotifications(ctx context.Context, token []byte, request NotificationPageRequest) (NotificationPage, error) {
	identity, err := o.sessions.ResumeActivityIdentity(ctx, token)
	if err != nil {
		return NotificationPage{}, SessionFailure(err)
	}
	view, ok := notificationStoreView(request.View)
	if !ok || request.Limit < 1 || request.Limit > outboxstore.MaxPageSize {
		return NotificationPage{}, ErrNotificationInvalid
	}
	var cursor *outboxstore.Cursor
	if request.After != nil {
		if request.After.ProfileVersion < 1 || request.After.ID == "" {
			return NotificationPage{}, ErrNotificationInvalid
		}
		cursor = &outboxstore.Cursor{ProfileVersion: request.After.ProfileVersion, ID: request.After.ID}
	}
	if !o.acquire() {
		return NotificationPage{}, ErrNotificationBusy
	}
	operationCtx, cancel := context.WithTimeout(ctx, notificationSQLTimeout)
	page, pageErr := o.outbox.Page(operationCtx, outboxstore.PageInput{ProfileID: identity.ProfileID, View: view, After: cursor, Limit: request.Limit})
	var values []Notification
	if pageErr == nil {
		values, pageErr = o.notificationViews(operationCtx, identity.ProfileID, page.Events)
	}
	cancel()
	o.release()
	if pageErr != nil {
		return NotificationPage{}, NotificationFailure(pageErr)
	}
	var next *NotificationCursor
	if page.Next != nil {
		next = &NotificationCursor{ProfileVersion: page.Next.ProfileVersion, ID: page.Next.ID}
	}
	return NotificationPage{Notifications: values, Next: next, HasMore: page.HasMore, HasUnread: page.HasUnread, ProfileVersion: page.ProfileVersion}, nil
}

func (o *NotificationService) AcknowledgeNotifications(ctx context.Context, token []byte, ids []string) (int, error) {
	identity, err := o.sessions.ResumeActivityIdentity(ctx, token)
	if err != nil {
		return 0, SessionFailure(err)
	}
	if !o.acquire() {
		return 0, ErrNotificationBusy
	}
	operationCtx, cancel := context.WithTimeout(ctx, notificationSQLTimeout)
	acked, err := o.outbox.Acknowledge(operationCtx, identity.ProfileID, ids)
	cancel()
	o.release()
	return acked, NotificationFailure(err)
}

// acquireNotificationJob deliberately has no wait queue: a slow database
// cannot retain arbitrary HTTP requests or consume actor-owned resources.
func (o *NotificationService) acquire() bool {
	select {
	case o.jobs <- struct{}{}:
		return true
	default:
		return false
	}
}

func (o *NotificationService) release() { <-o.jobs }

func notificationStoreView(view NotificationView) (outboxstore.View, bool) {
	switch view {
	case NotificationUnread:
		return outboxstore.Unread, true
	case NotificationHistory:
		return outboxstore.History, true
	default:
		return "", false
	}
}

func (o *NotificationService) notificationViews(ctx context.Context, profileID string, events []outboxstore.Event) ([]Notification, error) {
	details, err := o.notificationDetails(ctx, profileID, events)
	if err != nil {
		return nil, err
	}
	values := make([]Notification, 0, len(events))
	for _, event := range events {
		value := Notification{ID: event.ID, ProfileVersion: event.ProfileVersion, CreatedAt: event.CreatedAt.UTC(), Type: "unavailable"}
		if event.ReadAt != nil {
			readAt := event.ReadAt.UTC()
			value.ReadAt = &readAt
		}
		switch event.Type {
		case "profile.purchase.applied":
			var payload purchasePayload
			if json.Unmarshal(event.Payload, &payload) == nil && safePurchase(payload) {
				value.Type = "purchase"
				value.Purchase = &NotificationPurchase{Kind: payload.Kind, Code: payload.Code, Changes: notificationChanges(details.Changes[event.OperationID])}
			}
		case "match.finished", "match.canceled":
			var payload resultPayload
			if json.Unmarshal(event.Payload, &payload) == nil {
				payload, valid := normalizedResultPayload(payload, event.Type)
				if !valid {
					break
				}
				if stored, found := details.Results[payload.MatchID]; found {
					result := notificationResult(stored)
					value.Type, value.Result = strings.ReplaceAll(event.Type, ".", "_"), &result
				}
			}
		}
		values = append(values, value)
	}
	return values, nil
}

func (o *NotificationService) notificationDetails(ctx context.Context, profileID string, events []outboxstore.Event) (outboxstore.Details, error) {
	operations := make([]string, 0, len(events))
	matches := make([]string, 0, len(events))
	for _, event := range events {
		switch event.Type {
		case "profile.purchase.applied":
			var payload purchasePayload
			if json.Unmarshal(event.Payload, &payload) == nil && safePurchase(payload) {
				operations = append(operations, event.OperationID)
			}
		case "match.finished", "match.canceled":
			var payload resultPayload
			if json.Unmarshal(event.Payload, &payload) == nil {
				payload, valid := normalizedResultPayload(payload, event.Type)
				if valid {
					matches = append(matches, payload.MatchID)
				}
			}
		}
	}
	operations, matches = uniqueStrings(operations), uniqueStrings(matches)
	if len(operations) == 0 && len(matches) == 0 {
		return outboxstore.Details{Changes: map[string][]outboxstore.CurrencyChange{}, Results: map[string]outboxstore.Result{}}, nil
	}
	return o.outbox.Details(ctx, profileID, operations, matches)
}

func notificationChanges(values []outboxstore.CurrencyChange) []NotificationCurrencyChange {
	if values == nil {
		return nil
	}
	changes := make([]NotificationCurrencyChange, len(values))
	for index, value := range values {
		changes[index] = NotificationCurrencyChange{Currency: value.Currency, Delta: value.Delta}
	}
	return changes
}

func notificationResult(value outboxstore.Result) NotificationResult {
	result := NotificationResult{MatchID: value.MatchID, State: value.State, Outcome: value.Outcome, PlaceFrom: value.PlaceFrom, PlaceTo: value.PlaceTo, XP: value.XP, Gold: value.Gold, GoldSurvival: value.GoldSurvival, SurvivalCarryUSBefore: value.SurvivalCarryUSBefore, SurvivalCarryUSAfter: value.SurvivalCarryUSAfter, MilestoneCrystals: value.MilestoneCrystals, EntryEnergy: value.EntryEnergy, EnergyRefunded: value.EnergyRefunded, EndedAt: value.EndedAt, Resources: make([]NotificationResource, len(value.Resources)), LevelAwards: make([]NotificationLevelAward, len(value.LevelAwards))}
	for index, resource := range value.Resources {
		result.Resources[index] = NotificationResource{Kind: resource.Kind, Amount: resource.Amount}
	}
	for index, award := range value.LevelAwards {
		result.LevelAwards[index] = NotificationLevelAward{Level: award.Level, Gold: award.Gold, MinimumEnergy: award.MinimumEnergy}
	}
	return result
}

func safePurchase(payload purchasePayload) bool {
	switch payload.Kind {
	case "item", "character", "offer", "color":
		return notificationCode.MatchString(payload.Code)
	default:
		return false
	}
}

func safeResult(payload resultPayload, eventType string) bool {
	_, valid := normalizedResultPayload(payload, eventType)
	return valid
}

// normalizedResultPayload validates the event contract and uses the same UUID
// spelling PostgreSQL accepts for uuid[] parameters in both projection phases.
func normalizedResultPayload(payload resultPayload, eventType string) (resultPayload, bool) {
	parsed, err := uuid.Parse(payload.MatchID)
	if err != nil {
		return resultPayload{}, false
	}
	if (eventType != "match.finished" || payload.State != "finished") && (eventType != "match.canceled" || payload.State != "canceled") {
		return resultPayload{}, false
	}
	payload.MatchID = parsed.String()
	return payload, true
}

func uniqueStrings(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		if _, exists := seen[value]; value == "" || exists {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}

var _ Notifications = (*NotificationService)(nil)
