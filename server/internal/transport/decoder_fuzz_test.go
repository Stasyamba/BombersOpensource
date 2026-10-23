package transport

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
	"github.com/google/uuid"
)

// TestDecoderFuzzSeedContracts gives each non-random corpus boundary a
// concrete contract. Fuzzing then explores new shapes without weakening the
// existing single-value/unknown-field and cursor-view guarantees.
func TestDecoderFuzzSeedContracts(t *testing.T) {
	for _, test := range []struct {
		name string
		body []byte
		want bool
	}{
		{"nickname", []byte(`{"nickname":"pilot"}`), true},
		{"empty-object-is-structurally-valid", []byte(`{}`), true},
		{"unknown-field", []byte(`{"nickname":"pilot","unexpected":true}`), false},
		{"two-values", []byte(`{"nickname":"pilot"} {"nickname":"second"}`), false},
		{"over-limit", []byte(`{"nickname":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/api/login", bytes.NewReader(test.body))
			var value struct{ Nickname string }
			if got := DecodeJSONBody(httptest.NewRecorder(), request, 64, &value) == nil; got != test.want {
				t.Fatalf("accepted=%t want=%t", got, test.want)
			}
		})
	}

	validID := uuid.MustParse("018f0f54-9d2d-7a35-8a5b-0fb01a7dcc31").String()
	for _, test := range []struct {
		name, encoded string
		view          app.NotificationView
		want          bool
	}{
		{"empty", "", app.NotificationUnread, true},
		{"matching-view", encodeNotificationCursor(app.NotificationUnread, app.NotificationCursor{ProfileVersion: 1, ID: validID}), app.NotificationUnread, true},
		{"mismatched-view", encodeNotificationCursor(app.NotificationHistory, app.NotificationCursor{ProfileVersion: 1, ID: validID}), app.NotificationUnread, false},
		{"zero-version", encodeNotificationCursor(app.NotificationUnread, app.NotificationCursor{ProfileVersion: 0, ID: validID}), app.NotificationUnread, false},
		{"over-limit", strings.Repeat("a", maxNotificationCursorLength+1), app.NotificationUnread, false},
	} {
		t.Run("cursor-"+test.name, func(t *testing.T) {
			_, err := decodeNotificationCursor(test.encoded, test.view)
			if got := err == nil; got != test.want {
				t.Fatalf("accepted=%t want=%t", got, test.want)
			}
		})
	}
}

// Seed cases run in ordinary go test. The separate fuzz command only extends
// these pure decoder boundaries; it opens no socket, database, file, or app.
func FuzzHTTPJSONBoundary(f *testing.F) {
	for _, seed := range [][]byte{
		[]byte(`{"nickname":"pilot"}`),
		[]byte(`{"nickname":"pilot","unexpected":true}`),
		[]byte(`{"nickname":"pilot"} {"nickname":"second"}`),
		[]byte(`{"nickname":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`),
		[]byte("{"),
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		const limit = int64(64)
		request := httptest.NewRequest(http.MethodPost, "/api/login", bytes.NewReader(body))
		var value struct{ Nickname string }
		err := DecodeJSONBody(httptest.NewRecorder(), request, limit, &value)
		if len(body) > int(limit) && err == nil {
			t.Fatalf("oversized HTTP body accepted: %d bytes", len(body))
		}
		// Empty nickname is a semantic login refusal owned by the handler.
		// This boundary only establishes bounded, single-value JSON decoding.
		_ = value
	})
}

func FuzzNotificationCursorBoundary(f *testing.F) {
	validID := uuid.MustParse("018f0f54-9d2d-7a35-8a5b-0fb01a7dcc31").String()
	valid := encodeNotificationCursor(app.NotificationUnread, app.NotificationCursor{ProfileVersion: 1, ID: validID})
	for _, seed := range []string{
		"", valid, "%",
		encodeNotificationCursor(app.NotificationHistory, app.NotificationCursor{ProfileVersion: 1, ID: validID}),
		encodeNotificationCursor(app.NotificationUnread, app.NotificationCursor{ProfileVersion: 0, ID: validID}),
		strings.Repeat("a", maxNotificationCursorLength+1),
	} {
		f.Add(seed, true)
	}
	f.Fuzz(func(t *testing.T, encoded string, unread bool) {
		view := app.NotificationHistory
		if unread {
			view = app.NotificationUnread
		}
		cursor, err := decodeNotificationCursor(encoded, view)
		if len(encoded) > maxNotificationCursorLength && err == nil {
			t.Fatalf("oversized cursor accepted: %d bytes", len(encoded))
		}
		if err != nil || cursor == nil {
			return
		}
		if cursor.ProfileVersion < 1 {
			t.Fatalf("accepted nonpositive profile version: %+v", cursor)
		}
		parsed, parseErr := uuid.Parse(cursor.ID)
		if parseErr != nil || parsed.String() != cursor.ID {
			t.Fatalf("accepted noncanonical cursor id=%q err=%v", cursor.ID, parseErr)
		}
	})
}
