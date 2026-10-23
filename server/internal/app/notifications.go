package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	outboxstore "github.com/Stasyamba/BombersOpensource/server/internal/storage/outbox"
)

var (
	ErrNotificationBusy        = errors.New("app: notification queue busy")
	ErrNotificationInvalid     = errors.New("app: notification input invalid")
	ErrNotificationNotFound    = errors.New("app: notification not found")
	ErrNotificationUnavailable = errors.New("app: notification unavailable")
)

// Notifications is the transport-neutral boundary for durable notification
// actions. Transport validates the document and canonicalizes notification IDs.
type Notifications interface {
	ListNotifications(context.Context, []byte, NotificationPageRequest) (NotificationPage, error)
	AcknowledgeNotifications(context.Context, []byte, []string) (int, error)
}

type NotificationView string

const (
	NotificationUnread  NotificationView = "unread"
	NotificationHistory NotificationView = "history"
)

type NotificationPageRequest struct {
	View  NotificationView
	After *NotificationCursor
	Limit int
}

type NotificationCursor struct {
	ProfileVersion int64
	ID             string
}

type NotificationPage struct {
	Notifications  []Notification
	Next           *NotificationCursor
	HasMore        bool
	HasUnread      bool
	ProfileVersion int64
}

type Notification struct {
	ID             string
	ProfileVersion int64
	CreatedAt      time.Time
	ReadAt         *time.Time
	Type           string
	Purchase       *NotificationPurchase
	Result         *NotificationResult
}

type NotificationPurchase struct {
	Kind    string
	Code    string
	Changes []NotificationCurrencyChange
}

type NotificationCurrencyChange struct {
	Currency string
	Delta    int64
}

type NotificationResult struct {
	MatchID               string
	State                 string
	Outcome               string
	PlaceFrom             int
	PlaceTo               int
	XP                    int64
	Gold                  int64
	GoldSurvival          int64
	SurvivalCarryUSBefore int64
	SurvivalCarryUSAfter  int64
	MilestoneCrystals     int16
	EntryEnergy           int
	EnergyRefunded        *int64
	EndedAt               time.Time
	Resources             []NotificationResource
	LevelAwards           []NotificationLevelAward
}

type NotificationResource struct {
	Kind   string
	Amount int64
}

type NotificationLevelAward struct {
	Level         int
	Gold          *int64
	MinimumEnergy *int64
}

func NotificationFailure(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, outboxstore.ErrInvalidInput):
		return fmt.Errorf("%w: %w", ErrNotificationInvalid, err)
	case errors.Is(err, outboxstore.ErrNotOwned):
		return fmt.Errorf("%w: %w", ErrNotificationNotFound, err)
	default:
		return fmt.Errorf("%w: %w", ErrNotificationUnavailable, err)
	}
}
