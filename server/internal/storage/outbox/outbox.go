// Package outbox reads and acknowledges the recipient-scoped durable event
// rows created by the operation kernel. It never creates an economic effect.
package outbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	storagepool "github.com/Stasyamba/BombersOpensource/server/internal/storage/pool"
)

const (
	DefaultPageSize = 20
	MaxPageSize     = 50
)

var (
	ErrInvalidInput = errors.New("outbox: invalid input")
	ErrNotOwned     = errors.New("outbox: event does not belong to profile")
)

type View string

const (
	Unread  View = "unread"
	History View = "history"
)

// Cursor is ordered by the recipient's monotonically increasing profile
// version and event ID. CreatedAt is intentionally not part of the order.
type Cursor struct {
	ProfileVersion int64
	ID             string
}

type Event struct {
	ID             string
	OperationID    string
	ProfileVersion int64
	Type           string
	Payload        json.RawMessage
	CreatedAt      time.Time
	ReadAt         *time.Time
}

type PageInput struct {
	ProfileID string
	View      View
	After     *Cursor
	Limit     int
}

type Page struct {
	Events         []Event
	Next           *Cursor
	HasMore        bool
	HasUnread      bool
	ProfileVersion int64
}

type Store struct{ pool *storagepool.Pool }

func New(pool *storagepool.Pool) *Store { return &Store{pool: pool} }

func (s *Store) Page(ctx context.Context, input PageInput) (Page, error) {
	if s == nil || s.pool == nil || input.ProfileID == "" || !validView(input.View) || input.Limit < 1 || input.Limit > MaxPageSize || !validCursor(input.After) {
		return Page{}, ErrInvalidInput
	}
	lease, err := s.pool.Acquire(ctx)
	if err != nil {
		return Page{}, err
	}
	defer lease.Release()
	tx, err := lease.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return Page{}, fmt.Errorf("begin notification page: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	query, args := pageQuery(input)
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return Page{}, fmt.Errorf("read notification page: %w", err)
	}
	page := Page{Events: make([]Event, 0, input.Limit)}
	for rows.Next() {
		var event Event
		if err := rows.Scan(&event.ID, &event.OperationID, &event.ProfileVersion, &event.Type, &event.Payload, &event.CreatedAt, &event.ReadAt); err != nil {
			rows.Close()
			return Page{}, fmt.Errorf("scan notification: %w", err)
		}
		if len(page.Events) == input.Limit {
			page.HasMore = true
			break
		}
		event.Payload = append(json.RawMessage(nil), event.Payload...)
		page.Events = append(page.Events, event)
	}
	// A pgx connection cannot issue the profile-version and unread queries
	// until its rows are closed. This is also required on the limit+1 path.
	rows.Close()
	if err := rows.Err(); err != nil {
		return Page{}, fmt.Errorf("iterate notifications: %w", err)
	}
	if len(page.Events) != 0 {
		last := page.Events[len(page.Events)-1]
		page.Next = &Cursor{ProfileVersion: last.ProfileVersion, ID: last.ID}
	}
	if err := tx.QueryRow(ctx, "SELECT version FROM profiles WHERE id=$1", input.ProfileID).Scan(&page.ProfileVersion); err != nil {
		return Page{}, fmt.Errorf("read notification profile version: %w", err)
	}
	if err := tx.QueryRow(ctx, `
SELECT EXISTS (
 SELECT 1 FROM outbox_events
 WHERE profile_id=$1 AND delivered_at IS NULL
   AND `+notificationPredicate("$2")+`
)`, input.ProfileID, notificationTypes()).Scan(&page.HasUnread); err != nil {
		return Page{}, fmt.Errorf("check unread notifications: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return Page{}, fmt.Errorf("commit notification page: %w", err)
	}
	return page, nil
}

func (s *Store) Acknowledge(ctx context.Context, profileID string, ids []string) (int, error) {
	if s == nil || s.pool == nil || profileID == "" || len(ids) == 0 || len(ids) > MaxPageSize {
		return 0, ErrInvalidInput
	}
	ids, valid := normalizedIDs(ids)
	if !valid {
		return 0, ErrInvalidInput
	}
	lease, err := s.pool.Acquire(ctx)
	if err != nil {
		return 0, err
	}
	defer lease.Release()
	command, err := lease.Exec(ctx, `
WITH requested(id) AS (
 SELECT unnest($2::uuid[])
), owned AS (
 SELECT e.id FROM outbox_events AS e
 JOIN requested AS r ON r.id=e.id
 WHERE e.profile_id=$1 AND `+notificationPredicate("$4")+`
), complete AS (
 SELECT count(*)::integer AS count FROM owned
)
UPDATE outbox_events AS e
SET delivered_at=COALESCE(e.delivered_at, clock_timestamp())
FROM requested AS r, complete AS c
WHERE e.id=r.id AND e.profile_id=$1 AND `+notificationPredicate("$4")+` AND c.count=$3
`, profileID, ids, len(ids), notificationTypes())
	if err != nil {
		return 0, fmt.Errorf("acknowledge notifications: %w", err)
	}
	if command.RowsAffected() != int64(len(ids)) {
		return 0, ErrNotOwned
	}
	return len(ids), nil
}

func validView(view View) bool { return view == Unread || view == History }

func validCursor(cursor *Cursor) bool {
	return cursor == nil || (cursor.ProfileVersion >= 1 && cursor.ID != "")
}

// normalizedIDs uses PostgreSQL's canonical UUID spelling before comparing
// input values. Without this, uppercase and compact forms of one UUID would
// pass client-side uniqueness but update only one row after CTE counting.
func normalizedIDs(ids []string) ([]string, bool) {
	seen := make(map[string]struct{}, len(ids))
	normalized := make([]string, len(ids))
	for index, id := range ids {
		parsed, err := uuid.Parse(id)
		if err != nil {
			return nil, false
		}
		canonical := parsed.String()
		if _, exists := seen[canonical]; exists {
			return nil, false
		}
		seen[canonical] = struct{}{}
		normalized[index] = canonical
	}
	return normalized, true
}

func notificationTypes() []string {
	return []string{"profile.purchase.applied", "match.finished", "match.canceled"}
}

// character_selection is a durable audit event for an already-owned hero,
// not an economic notification. Keep its predicate identical for page, unread
// indication and acknowledgement so it can never appear as a phantom alert.
func notificationPredicate(typesParameter string) string {
	return "type=ANY(" + typesParameter + "::text[]) AND (type <> 'profile.purchase.applied' OR payload->>'kind' IS DISTINCT FROM 'character_selection')"
}

func pageQuery(input PageInput) (string, []any) {
	args := []any{input.ProfileID, notificationTypes(), input.Limit + 1}
	filter := ""
	order := "profile_version ASC, id ASC"
	if input.View == Unread {
		filter = " AND delivered_at IS NULL"
	}
	if input.After != nil {
		if input.View == History {
			filter += " AND (profile_version,id) < ($4,$5::uuid)"
			order = "profile_version DESC, id DESC"
		} else {
			filter += " AND (profile_version,id) > ($4,$5::uuid)"
		}
		args = append(args, input.After.ProfileVersion, input.After.ID)
	} else if input.View == History {
		order = "profile_version DESC, id DESC"
	}
	return `SELECT id,operation_id,profile_version,type,payload,created_at,delivered_at
FROM outbox_events
WHERE profile_id=$1 AND ` + notificationPredicate("$2") + filter + `
ORDER BY ` + order + `
LIMIT $3`, args
}
