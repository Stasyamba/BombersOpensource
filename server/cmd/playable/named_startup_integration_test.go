//go:build integration

package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/offline"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func TestIntegrationNamedPoolCompletesBeforeAdmissionWithoutDispatcher(t *testing.T) {
	t.Setenv("BOMBERS_BOTS_URL", "")
	t.Setenv("BOMBERS_BOT_POOL_SIZE", "")
	t.Setenv("BOMBERS_BOT_CATALOG", "")
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	base := os.Getenv("TEST_DATABASE_URL")
	if base == "" {
		t.Fatal("TEST_DATABASE_URL required")
	}
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	name := "bombers_named_start_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err = admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		_, _ = admin.Exec(c, "DROP DATABASE "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
		_ = admin.Close(c)
	})
	parsed, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	parsed.Path = "/" + name
	parsed.RawPath = ""
	dsn := parsed.String()
	goose := os.Getenv("GOOSE_BIN")
	if goose == "" {
		goose = "goose"
	}
	cmd := exec.CommandContext(ctx, goose, "-dir", "../../db/migrations", "postgres", "up")
	cmd.Env = append(os.Environ(), "GOOSE_DBSTRING="+dsn)
	if b, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("migrate: %v %s", e, strings.ReplaceAll(string(b), dsn, "<owned-db>"))
	}
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	snapshot, err := offline.Inspect(ctx, conn)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = offline.Apply(ctx, conn, offline.Request{Interval: 180, ExpectedRevision: 0, Retire: true, ExpectedSlotSHA: snapshot.SlotSHA}); err != nil {
		t.Fatal(err)
	}
	// A fixture-only trigger interrupts actual durable bootstrap after128
	// commits. No application trigger or production fault-injection hook exists.
	if _, err = conn.Exec(ctx, `CREATE FUNCTION named_startup_fault() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.bot_slot=129 THEN RAISE EXCEPTION 'fixture interrupted bootstrap'; END IF; RETURN NEW; END $$;
 CREATE TRIGGER named_startup_fault BEFORE INSERT ON profiles FOR EACH ROW EXECUTE FUNCTION named_startup_fault()`); err != nil {
		t.Fatal(err)
	}
	partial, err := newGeneration(ctx, dsn, "../../..", TelemetryOptions{})
	if err == nil {
		partial.service.Close()
		t.Fatal("admission opened before full reserve")
	}
	var n int
	if err = conn.QueryRow(ctx, "SELECT count(*) FROM profiles WHERE bot_slot IS NOT NULL").Scan(&n); err != nil || n != 128 {
		t.Fatalf("partial count%d %v", n, err)
	}
	if _, err = conn.Exec(ctx, "DROP TRIGGER named_startup_fault ON profiles; DROP FUNCTION named_startup_fault(); UPDATE wallets SET balance=17 WHERE profile_id=(SELECT id FROM profiles WHERE bot_slot=1) AND currency='gold'"); err != nil {
		t.Fatal(err)
	}
	app, err := newGeneration(ctx, dsn, "../../..", TelemetryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer app.service.Close()
	var gold int
	var castle int
	if err = conn.QueryRow(ctx, "SELECT count(*),count(*) FILTER(WHERE level=4) FROM profiles WHERE bot_slot IS NOT NULL").Scan(&n, &castle); err != nil || n != 306 || castle != 6 {
		t.Fatalf("startup reserve%d/%d %v", n, castle, err)
	}
	if err = conn.QueryRow(ctx, "SELECT balance FROM wallets WHERE profile_id=(SELECT id FROM profiles WHERE bot_slot=1) AND currency='gold'").Scan(&gold); err != nil || gold != 17 {
		t.Fatal("partial starter replayed", gold, err)
	}
	health := httptest.NewRecorder()
	app.handler.ServeHTTP(health, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if health.Code != http.StatusOK {
		t.Fatal("supported no-dispatcher mode unavailable", health.Code)
	}
	login := httptest.NewRecorder()
	app.handler.ServeHTTP(login, httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(`{"nickname":"ПУКСРЕНЬК"}`)))
	if login.Code == http.StatusOK {
		t.Fatal("human claimed reserved manifest nickname")
	}
	t.Run("appearances survive startup and stopped-owner activation", func(t *testing.T) {
		slotSHA, err := offline.Inspect(ctx, conn)
		if err != nil {
			t.Fatal(err)
		}
		release, err := catalog.LoadFirstRelease(os.DirFS("../../.."))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := offline.ApplyBotAppearance(ctx, conn, release.Manifest(), slotSHA.SlotSHA); err == nil {
			t.Fatal("appearance activation took a running owner's lock")
		}
		human := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(`{"nickname":"Human Style QA"}`))
		request.Header.Set("Content-Type", "application/json")
		app.handler.ServeHTTP(human, request)
		if human.Code != http.StatusOK {
			t.Fatalf("human login %d: %s", human.Code, human.Body.String())
		}
		var active string
		if err := conn.QueryRow(ctx, `
 SELECT p.selected_character_code||':'||c.color_code FROM profiles p JOIN profile_characters c
 ON (c.profile_id,c.character_code)=(p.id,p.selected_character_code) WHERE p.bot_slot=2`).Scan(&active); err != nil || active != "r2-d3:scarlet" {
			t.Fatalf("durable new slot appearance %q: %v", active, err)
		}
		app.service.Close()
		if _, err := conn.Exec(ctx, `
 UPDATE sessions SET ended_at=now(),end_reason='server_restart' WHERE ended_at IS NULL;
 UPDATE profiles SET selected_character_code='joe' WHERE bot_slot=2;
 UPDATE profile_characters SET color_code='default' WHERE character_code='r2-d3' AND profile_id=(SELECT id FROM profiles WHERE bot_slot=2);
 UPDATE profile_characters SET color_code='scarlet' WHERE character_code='r2-d3' AND profile_id=(SELECT id FROM profiles WHERE bot_slot=4)`); err != nil {
			t.Fatal(err)
		}
		before := preservedAppearanceFixture(t, ctx, conn)
		receipt, err := offline.ApplyBotAppearance(ctx, conn, release.Manifest(), slotSHA.SlotSHA)
		if err != nil || receipt.Updated != 1 || receipt.Preserved != 1 || receipt.Already {
			t.Fatalf("activation %+v: %v", receipt, err)
		}
		if after := preservedAppearanceFixture(t, ctx, conn); after != before {
			t.Fatal("appearance activation rewrote a human profile, ownership, wallet, energy or inventory")
		}
		if _, err := conn.Exec(ctx, `
 UPDATE profile_characters SET color_code='violet' WHERE character_code='r2-d3' AND profile_id=(SELECT id FROM profiles WHERE bot_slot=2)`); err != nil {
			t.Fatal(err)
		}
		receipt, err = offline.ApplyBotAppearance(ctx, conn, release.Manifest(), slotSHA.SlotSHA)
		if err != nil || !receipt.Already {
			t.Fatalf("activation retry %+v: %v", receipt, err)
		}
		restarted, err := newGeneration(ctx, dsn, "../../..", TelemetryOptions{})
		if err != nil {
			t.Fatal(err)
		}
		defer restarted.service.Close()
		var persisted string
		if err := conn.QueryRow(ctx, `
 SELECT p.selected_character_code||':'||c.color_code FROM profiles p JOIN profile_characters c
 ON (c.profile_id,c.character_code)=(p.id,p.selected_character_code) WHERE p.bot_slot=2`).Scan(&persisted); err != nil || persisted != "r2-d3:violet" {
			t.Fatalf("retry or restart rewrote appearance %q: %v", persisted, err)
		}
	})
}

func preservedAppearanceFixture(t *testing.T, ctx context.Context, conn *pgx.Conn) string {
	t.Helper()
	var result string
	err := conn.QueryRow(ctx, `SELECT jsonb_build_array(
 (SELECT jsonb_agg(to_jsonb(p) ORDER BY p.id) FROM profiles p WHERE NOT p.is_bot),
 (SELECT jsonb_agg(to_jsonb(p) - 'selected_character_code' - 'version' - 'updated_at' ORDER BY p.id) FROM profiles p WHERE p.is_bot),
 (SELECT jsonb_agg(to_jsonb(c) - 'color_code' ORDER BY c.profile_id,c.character_code) FROM profile_characters c),
 (SELECT jsonb_agg(to_jsonb(c) ORDER BY c.profile_id,c.character_code) FROM profile_characters c JOIN profiles p ON p.id=c.profile_id WHERE NOT p.is_bot),
 (SELECT jsonb_agg(to_jsonb(w) ORDER BY w.profile_id,w.currency) FROM wallets w),
 (SELECT jsonb_agg(to_jsonb(e) ORDER BY e.profile_id) FROM profile_energy e),
 (SELECT jsonb_agg(to_jsonb(i) ORDER BY i.profile_id,i.item_code) FROM profile_items i))::text`).Scan(&result)
	if err != nil {
		t.Fatal(err)
	}
	return result
}
