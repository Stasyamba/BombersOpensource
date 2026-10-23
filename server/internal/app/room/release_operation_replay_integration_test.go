//go:build integration

package room

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestIntegrationMapOnlyReleaseReplaysOldProfileOperations(t *testing.T) {
	for _, tc := range []struct {
		name, path, body, changed, keyPrefix string
	}{
		{"item", "/api/purchase", `{"kind":"item","code":"small-medkit","expected_price_gold":80}`, `{"kind":"item","code":"small-medkit","expected_price_gold":400}`, "playable:purchase:"},
		{"hero", "/api/purchase", `{"kind":"character","code":"zombie","expected_price_gold":300}`, `{"kind":"character","code":"zombie","expected_price_gold":301}`, "playable:purchase:"},
		{"offer", "/api/purchase", `{"kind":"offer","code":"small-gold","expected_price_crystal":1}`, `{"kind":"offer","code":"large-gold","expected_price_crystal":5}`, "playable:purchase:"},
		{"color", "/api/purchase", `{"kind":"color","code":"joe","color_code":"scarlet","expected_price_crystal":1}`, `{"kind":"color","code":"joe","color_code":"azure","expected_price_crystal":1}`, "playable:purchase:"},
		{"selection", "/api/character", `{"character_code":"r2-d3"}`, `{"character_code":"joe"}`, "playable:character:"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			db := newGearDatabase(t, ctx)
			oldRoot := oldContent02AtActivePath(t)
			old, err := newRuntimeFixture(ctx, db.url, oldRoot)
			if err != nil {
				t.Fatal(err)
			}
			defer old.Close()
			if old.release.ID() != "content-02" {
				t.Fatalf("old release=%s", old.release.ID())
			}
			nick := "Replay " + tc.name
			oldCookie := notificationLogin(t, old, nick)
			profileID := notificationProfileID(t, old, oldCookie)
			if _, err := db.conn.Exec(ctx, "UPDATE profiles SET level=3,experience=150 WHERE id=$1", profileID); err != nil {
				t.Fatal(err)
			}
			if _, err := db.conn.Exec(ctx, "UPDATE wallets SET balance=CASE currency WHEN 'gold' THEN 2000 WHEN 'crystal' THEN 10 ELSE balance END WHERE profile_id=$1", profileID); err != nil {
				t.Fatal(err)
			}
			opID := uuid.NewString()
			call := func(app *runtimeFixture, cookie *http.Cookie, body string) *httptest.ResponseRecorder {
				var document map[string]any
				if err := json.Unmarshal([]byte(body), &document); err != nil {
					t.Fatal(err)
				}
				document["operation_id"] = opID
				encoded, err := json.Marshal(document)
				if err != nil {
					t.Fatal(err)
				}
				response := httptest.NewRecorder()
				request := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(string(encoded)))
				request.Header.Set("Content-Type", "application/json")
				request.AddCookie(cookie)
				app.Handler().ServeHTTP(response, request)
				return response
			}
			if first := call(old, oldCookie, tc.body); first.Code != http.StatusOK {
				t.Fatalf("old commit=%d %s", first.Code, first.Body.String())
			}
			key := tc.keyPrefix + profileID + ":" + opID
			before, err := old.readProfile(ctx, profileID)
			if err != nil {
				t.Fatal(err)
			}
			var operationID string
			var events, entries int64
			if err := db.conn.QueryRow(ctx, "SELECT id FROM operations WHERE operation_key=$1", key).Scan(&operationID); err != nil {
				t.Fatal(err)
			}
			if err := db.conn.QueryRow(ctx, "SELECT count(*) FROM outbox_events WHERE operation_id=$1", operationID).Scan(&events); err != nil {
				t.Fatal(err)
			}
			if err := db.conn.QueryRow(ctx, "SELECT count(*) FROM wallet_entries WHERE operation_id=$1", operationID).Scan(&entries); err != nil {
				t.Fatal(err)
			}
			old.Close()
			current, err := newRuntimeFixture(ctx, db.url, "../../../..")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(current.Close)
			if current.release.ID() != "content-05" || current.release.OperationContractID() != "content-02" {
				t.Fatalf("new release/contract=%s/%s", current.release.ID(), current.release.OperationContractID())
			}
			newCookie := notificationLogin(t, current, nick)
			if got := notificationProfileID(t, current, newCookie); got != profileID {
				t.Fatalf("profile id changed %s to %s", profileID, got)
			}
			if replay := call(current, newCookie, tc.body); replay.Code != http.StatusOK {
				t.Fatalf("same intent replay=%d %s", replay.Code, replay.Body.String())
			}
			if conflict := call(current, newCookie, tc.changed); conflict.Code != http.StatusConflict {
				t.Fatalf("different intent=%d %s", conflict.Code, conflict.Body.String())
			}
			after, err := current.readProfile(ctx, profileID)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(before, after) {
				t.Fatalf("replay changed profile before=%+v after=%+v", before, after)
			}
			var operationCount, afterEvents, afterEntries int64
			if err := db.conn.QueryRow(ctx, "SELECT count(*) FROM operations WHERE operation_key=$1", key).Scan(&operationCount); err != nil {
				t.Fatal(err)
			}
			if err := db.conn.QueryRow(ctx, "SELECT count(*) FROM outbox_events WHERE operation_id=$1", operationID).Scan(&afterEvents); err != nil {
				t.Fatal(err)
			}
			if err := db.conn.QueryRow(ctx, "SELECT count(*) FROM wallet_entries WHERE operation_id=$1", operationID).Scan(&afterEntries); err != nil {
				t.Fatal(err)
			}
			if operationCount != 1 || afterEvents != events || afterEntries != entries {
				t.Fatalf("operation/events/entries=%d/%d->%d/%d->%d", operationCount, events, afterEvents, entries, afterEntries)
			}
		})
	}
}

func oldContent02AtActivePath(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("../../../..", "content", "releases", "content-02.json"))
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	directory := filepath.Join(root, "content", "releases")
	if err := os.MkdirAll(directory, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "content-05.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	return root
}
