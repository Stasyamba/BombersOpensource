//go:build integration

package d01_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	migrationDirectory = "db/migrations"
	leafTimeout        = 30 * time.Second
	cleanupTimeout     = 10 * time.Second
)

var migrationFileName = regexp.MustCompile(`^[0-9]+_.+\.sql$`)

func TestIntegrationD01K01MigrationsApplyAndAreIdempotent(t *testing.T) {
	migrations := requireProductionMigrations(t)

	t.Run("empty_database", func(t *testing.T) {
		ctx, cancel := leafContext(t)
		defer cancel()
		database := newTemporaryDatabase(t, ctx)
		applyMigrations(t, ctx, database.url, migrations.directory, "up")
		assertSchemaContract(t, ctx, database.conn)
		before := schemaSnapshot(t, ctx, database.conn)
		applyMigrations(t, ctx, database.url, migrations.directory, "up")
		after := schemaSnapshot(t, ctx, database.conn)
		if before != after {
			t.Fatalf("second goose up changed final schema\nbefore: %s\nafter:  %s", before, after)
		}
	})

	t.Run("previous_database", func(t *testing.T) {
		ctx, cancel := leafContext(t)
		defer cancel()
		database := newTemporaryDatabase(t, ctx)
		applyMigrations(t, ctx, database.url, migrations.directory, "up-by-one")
		var applied int
		if err := database.conn.QueryRow(ctx, "SELECT count(*) FROM goose_db_version WHERE is_applied AND version_id > 0").Scan(&applied); err != nil {
			t.Fatalf("count first applied migration: %v", err)
		}
		if applied != 1 || applied >= len(migrations.files) {
			t.Fatalf("previous version has %d applied migrations out of %d, want exactly one pending earlier version", applied, len(migrations.files))
		}
		previous := schemaSnapshot(t, ctx, database.conn)
		applyMigrations(t, ctx, database.url, migrations.directory, "up")
		assertSchemaContract(t, ctx, database.conn)
		before := schemaSnapshot(t, ctx, database.conn)
		if previous == before {
			t.Fatal("final goose up did not change the genuine previous schema; a pending migration must add the D01 game-storage stage")
		}
		applyMigrations(t, ctx, database.url, migrations.directory, "up")
		after := schemaSnapshot(t, ctx, database.conn)
		if before != after {
			t.Fatalf("repeat goose up changed schema after migration from previous database\nbefore: %s\nafter:  %s", before, after)
		}
	})
}

func TestIntegrationD01K02DatabaseConstraintsRejectInvalidRows(t *testing.T) {
	ctx, cancel := leafContext(t)
	defer cancel()
	database := migratedDatabase(t, ctx)
	seed := seedValidProfile(t, ctx, database.conn, "k02")

	assertSQLState(t, "wallet balance", "23514", func() error {
		_, err := database.conn.Exec(ctx, "INSERT INTO wallets (profile_id, currency, balance) VALUES ($1, $2, $3)", seed.profileID, "gold", -1)
		return err
	})
	assertSQLState(t, "item stock", "23514", func() error {
		_, err := database.conn.Exec(ctx, "INSERT INTO profile_items (profile_id, item_code, owned_uses) VALUES ($1, $2, $3)", seed.profileID, "dynamite", -1)
		return err
	})
	assertSQLState(t, "energy reservation cannot exceed units", "23514", func() error {
		_, err := database.conn.Exec(ctx, "INSERT INTO profile_energy (profile_id, units, reserved_units, regen_anchor_at) VALUES ($1, $2, $3, $4)", seed.profileID, 2, 3, time.Now().UTC())
		return err
	})

	assertSQLState(t, "unknown selected catalog character", "23503", func() error {
		return insertProfile(ctx, database.conn, profileValues("unknown-selected", "not-a-catalog-code"))
	})
	assertDeferredSelectedOwnershipRejected(t, ctx, database.conn)
	assertSessionConstraints(t, ctx, database.conn, seed)
	assertReservationConstraints(t, ctx, database.conn, seed)
	assertProfileEnergyAndRuntimeConstraints(t, ctx, database.conn, seed)
	assertMatchParticipantLootAndJournalConstraints(t, ctx, database.conn, seed)
	assertBinaryNicknameKeys(t, ctx, database.conn, seed)
	assertUsedCatalogCodesCannotBeDeleted(t, ctx, database.conn, seed)
	assertSQLState(t, "operation key", "23505", func() error {
		return insertOperation(ctx, database.conn, operationValues("duplicate-operation", seed.operationKey))
	})
}

func TestIntegrationD01K03DeferredOwnershipCreationAndRollback(t *testing.T) {
	ctx, cancel := leafContext(t)
	defer cancel()
	database := migratedDatabase(t, ctx)
	mustExec(t, ctx, database.conn, "INSERT INTO catalog_entities (code, kind) VALUES ($1, $2)", "joe", "character")
	operation := operationValues("k03-operation", "profile:k03:initial")
	mustInsertOperation(t, ctx, database.conn, operation)

	committed := profileValues("k03-committed", "joe")
	tx, err := database.conn.Begin(ctx)
	if err != nil {
		t.Fatalf("begin deferred ownership transaction: %v", err)
	}
	if err := insertProfile(ctx, tx, committed); err != nil {
		t.Fatalf("insert profile before free ownership: %v; selected ownership FK must be DEFERRABLE INITIALLY DEFERRED", err)
	}
	if err := insertProfileCharacter(ctx, tx, committed.id, "joe", operation.id); err != nil {
		t.Fatalf("insert free ownership after profile: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit profile and free ownership: %v", err)
	}
	assertCount(t, ctx, database.conn, 1, "SELECT count(*) FROM profiles WHERE id = $1", committed.id)
	assertCount(t, ctx, database.conn, 1, "SELECT count(*) FROM profile_characters WHERE profile_id = $1 AND character_code = $2", committed.id, "joe")

	rolledBack := profileValues("k03-rollback", "joe")
	tx, err = database.conn.Begin(ctx)
	if err != nil {
		t.Fatalf("begin rollback transaction: %v", err)
	}
	if err := insertProfile(ctx, tx, rolledBack); err != nil {
		t.Fatalf("insert rollback profile before ownership: %v", err)
	}
	if err := insertProfileCharacter(ctx, tx, rolledBack.id, "joe", operation.id); err != nil {
		t.Fatalf("insert rollback ownership: %v", err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatalf("rollback profile and free ownership: %v", err)
	}
	assertCount(t, ctx, database.conn, 0, "SELECT count(*) FROM profiles WHERE id = $1", rolledBack.id)
	assertCount(t, ctx, database.conn, 0, "SELECT count(*) FROM profile_characters WHERE profile_id = $1", rolledBack.id)
}

func leafContext(t *testing.T) (context.Context, context.CancelFunc) {
	t.Helper()
	return context.WithTimeout(context.Background(), leafTimeout)
}

type temporaryDatabase struct {
	admin *pgx.Conn
	conn  *pgx.Conn
	name  string
	url   string
}

func newTemporaryDatabase(t *testing.T, ctx context.Context) *temporaryDatabase {
	t.Helper()
	baseURL := os.Getenv("TEST_DATABASE_URL")
	if baseURL == "" {
		t.Fatal("TEST_DATABASE_URL is required for D01 PostgreSQL integration tests")
	}
	admin, err := pgx.Connect(ctx, baseURL)
	if err != nil {
		t.Fatalf("connect to TEST_DATABASE_URL: %v", err)
	}
	name := "bombers_d01_" + randomSuffix(t)
	quotedName := pgx.Identifier{name}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+quotedName); err != nil {
		_ = admin.Close(ctx)
		t.Fatalf("create isolated D01 database: %v", err)
	}
	databaseURL := databaseURLWithName(t, baseURL, name)
	conn, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		_, _ = admin.Exec(ctx, "DROP DATABASE "+quotedName)
		_ = admin.Close(ctx)
		t.Fatalf("connect to isolated D01 database: %v", err)
	}
	database := &temporaryDatabase{admin: admin, conn: conn, name: name, url: databaseURL}
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
		defer cancel()
		if err := database.conn.Close(cleanupCtx); err != nil {
			t.Errorf("close isolated D01 database connection: %v", err)
		}
		if _, err := database.admin.Exec(cleanupCtx, "DROP DATABASE "+pgx.Identifier{database.name}.Sanitize()); err != nil {
			t.Errorf("drop isolated D01 database: %v", err)
		}
		if err := database.admin.Close(cleanupCtx); err != nil {
			t.Errorf("close D01 database administrator connection: %v", err)
		}
	})
	return database
}

func randomSuffix(t *testing.T) string {
	t.Helper()
	bytes := make([]byte, 8)
	if _, err := rand.Read(bytes); err != nil {
		t.Fatalf("generate isolated database name: %v", err)
	}
	return hex.EncodeToString(bytes)
}

func databaseURLWithName(t *testing.T, baseURL, name string) string {
	t.Helper()
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		t.Fatal("TEST_DATABASE_URL must be a PostgreSQL URL so the test can create a private database without logging the DSN")
	}
	parsed.Path = "/" + name
	parsed.RawPath = ""
	return parsed.String()
}

func migratedDatabase(t *testing.T, ctx context.Context) *temporaryDatabase {
	t.Helper()
	migrations := requireProductionMigrations(t)
	database := newTemporaryDatabase(t, ctx)
	applyMigrations(t, ctx, database.url, migrations.directory, "up")
	return database
}

type productionMigrations struct {
	directory string
	files     []string
}

func requireProductionMigrations(t *testing.T) productionMigrations {
	t.Helper()
	path := filepath.Join(serverRoot(t), migrationDirectory)
	entries, err := os.ReadDir(path)
	if err != nil {
		t.Fatalf("read production D01 migration directory %s: %v; D01 requires versioned SQL migrations here", path, err)
	}
	files := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() && migrationFileName.MatchString(entry.Name()) {
			files = append(files, entry.Name())
		}
	}
	if len(files) < 2 {
		t.Fatalf("production D01 migration directory %s has %d versioned Goose SQL migrations, want at least two distinct logical stages for a genuine previous-version upgrade", path, len(files))
	}
	return productionMigrations{directory: path, files: files}
}

func serverRoot(t *testing.T) string {
	t.Helper()
	workingDirectory, err := os.Getwd()
	if err != nil {
		t.Fatalf("get test working directory: %v", err)
	}
	return filepath.Clean(filepath.Join(workingDirectory, "../../.."))
}

func applyMigrations(t *testing.T, ctx context.Context, databaseURL, migrations, command string) {
	t.Helper()
	gooseBinary := os.Getenv("GOOSE_BIN")
	if gooseBinary == "" {
		gooseBinary = "goose"
	}
	process := exec.CommandContext(ctx, gooseBinary, "-dir", migrations, "postgres", command)
	process.Env = gooseEnvironment(databaseURL)
	output, err := process.CombinedOutput()
	if err != nil {
		t.Fatalf("goose %s failed: %v\n%s", command, err, redactDSN(string(output), databaseURL))
	}
}

func gooseEnvironment(databaseURL string) []string {
	environment := make([]string, 0, len(os.Environ())+1)
	for _, item := range os.Environ() {
		if !strings.HasPrefix(item, "GOOSE_DBSTRING=") {
			environment = append(environment, item)
		}
	}
	return append(environment, "GOOSE_DBSTRING="+databaseURL)
}

func redactDSN(value, databaseURL string) string {
	return strings.ReplaceAll(value, databaseURL, "[TEST_DATABASE_URL]")
}

func assertSchemaContract(t *testing.T, ctx context.Context, conn *pgx.Conn) {
	t.Helper()
	assertColumnTypes(t, ctx, conn)
	assertStructuralKeys(t, ctx, conn)
	assertCatalogDeleteRules(t, ctx, conn)
	assertSelectedOwnershipForeignKey(t, ctx, conn)
	assertLookupIndexes(t, ctx, conn)
}

type expectedColumn struct {
	table, column, typeName string
}

func assertColumnTypes(t *testing.T, ctx context.Context, conn *pgx.Conn) {
	t.Helper()
	columns := []expectedColumn{
		{"catalog_entities", "code", "text"}, {"catalog_entities", "kind", "text"},
		{"content_releases", "id", "text"}, {"content_releases", "manifest", "jsonb"}, {"content_releases", "sha256", "bytea"}, {"content_releases", "created_at", "timestamp with time zone"},
		{"profiles", "id", "uuid"}, {"profiles", "nickname_display", "text"}, {"profiles", "nickname_key", "text"}, {"profiles", "selected_character_code", "text"}, {"profiles", "experience", "bigint"}, {"profiles", "level", "smallint"}, {"profiles", "version", "bigint"}, {"profiles", "created_at", "timestamp with time zone"}, {"profiles", "updated_at", "timestamp with time zone"},
		{"profile_characters", "profile_id", "uuid"}, {"profile_characters", "character_code", "text"}, {"profile_characters", "acquired_operation_id", "uuid"}, {"profile_characters", "acquired_at", "timestamp with time zone"},
		{"profile_items", "profile_id", "uuid"}, {"profile_items", "item_code", "text"}, {"profile_items", "owned_uses", "integer"},
		{"wallets", "profile_id", "uuid"}, {"wallets", "currency", "text"}, {"wallets", "balance", "bigint"},
		{"level_awards", "profile_id", "uuid"}, {"level_awards", "level", "smallint"}, {"level_awards", "operation_id", "uuid"}, {"level_awards", "awarded_at", "timestamp with time zone"},
		{"profile_energy", "profile_id", "uuid"}, {"profile_energy", "units", "bigint"}, {"profile_energy", "reserved_units", "integer"}, {"profile_energy", "regen_anchor_at", "timestamp with time zone"},
		{"energy_entries", "operation_id", "uuid"}, {"energy_entries", "profile_id", "uuid"}, {"energy_entries", "units_delta", "bigint"}, {"energy_entries", "reserved_delta", "integer"}, {"energy_entries", "units_after", "bigint"}, {"energy_entries", "reserved_after", "integer"}, {"energy_entries", "reason", "text"}, {"energy_entries", "created_at", "timestamp with time zone"},
		{"runtime_control", "id", "smallint"}, {"runtime_control", "generation", "bigint"}, {"runtime_control", "instance_id", "uuid"}, {"runtime_control", "started_at", "timestamp with time zone"}, {"runtime_control", "state", "text"},
		{"sessions", "id", "uuid"}, {"sessions", "profile_id", "uuid"}, {"sessions", "token_hash", "bytea"}, {"sessions", "owner_generation", "bigint"}, {"sessions", "created_at", "timestamp with time zone"}, {"sessions", "ended_at", "timestamp with time zone"}, {"sessions", "end_reason", "text"},
		{"matches", "id", "uuid"}, {"matches", "room_id", "uuid"}, {"matches", "owner_generation", "bigint"}, {"matches", "content_release_id", "text"}, {"matches", "map_code", "text"}, {"matches", "random_seed", "bytea"}, {"matches", "state", "text"}, {"matches", "started_at", "timestamp with time zone"}, {"matches", "ended_at", "timestamp with time zone"}, {"matches", "finish_reason", "text"}, {"matches", "terminal_operation_id", "uuid"},
		{"match_participants", "match_id", "uuid"}, {"match_participants", "profile_id", "uuid"}, {"match_participants", "slot", "smallint"}, {"match_participants", "state", "text"}, {"match_participants", "ready_revision", "integer"}, {"match_participants", "character_code", "text"}, {"match_participants", "loadout_snapshot", "jsonb"}, {"match_participants", "entry_energy", "smallint"}, {"match_participants", "eliminated_at_ms", "bigint"}, {"match_participants", "elimination_group", "integer"}, {"match_participants", "death_reason", "text"}, {"match_participants", "outcome", "text"}, {"match_participants", "place_from", "smallint"}, {"match_participants", "place_to", "smallint"}, {"match_participants", "awarded_xp", "bigint"},
		{"energy_reservations", "id", "uuid"}, {"energy_reservations", "match_id", "uuid"}, {"energy_reservations", "profile_id", "uuid"}, {"energy_reservations", "ready_revision", "integer"}, {"energy_reservations", "units", "smallint"}, {"energy_reservations", "state", "text"}, {"energy_reservations", "created_at", "timestamp with time zone"}, {"energy_reservations", "closed_at", "timestamp with time zone"},
		{"loot_claims", "match_id", "uuid"}, {"loot_claims", "entity_id", "bigint"}, {"loot_claims", "profile_id", "uuid"}, {"loot_claims", "kind", "text"}, {"loot_claims", "amount", "bigint"}, {"loot_claims", "operation_id", "uuid"}, {"loot_claims", "claimed_at_ms", "bigint"},
		{"operations", "id", "uuid"}, {"operations", "operation_key", "text"}, {"operations", "kind", "text"}, {"operations", "request_profile_id", "uuid"}, {"operations", "request_hash", "bytea"}, {"operations", "result", "jsonb"}, {"operations", "created_at", "timestamp with time zone"},
		{"wallet_entries", "operation_id", "uuid"}, {"wallet_entries", "profile_id", "uuid"}, {"wallet_entries", "currency", "text"}, {"wallet_entries", "delta", "bigint"}, {"wallet_entries", "balance_after", "bigint"}, {"wallet_entries", "reason", "text"}, {"wallet_entries", "created_at", "timestamp with time zone"},
		{"outbox_events", "id", "uuid"}, {"outbox_events", "operation_id", "uuid"}, {"outbox_events", "profile_id", "uuid"}, {"outbox_events", "profile_version", "bigint"}, {"outbox_events", "type", "text"}, {"outbox_events", "payload", "jsonb"}, {"outbox_events", "created_at", "timestamp with time zone"}, {"outbox_events", "delivered_at", "timestamp with time zone"}, {"outbox_events", "attempts", "integer"},
	}
	for _, column := range columns {
		var actual string
		var notNull bool
		err := conn.QueryRow(ctx, `
			SELECT format_type(attribute.atttypid, attribute.atttypmod), attribute.attnotnull
			FROM pg_attribute AS attribute
			JOIN pg_class AS relation ON relation.oid = attribute.attrelid
			JOIN pg_namespace AS namespace ON namespace.oid = relation.relnamespace
			WHERE namespace.nspname = 'public' AND relation.relname = $1
			  AND attribute.attname = $2 AND attribute.attnum > 0 AND NOT attribute.attisdropped`, column.table, column.column).Scan(&actual, &notNull)
		if err != nil {
			t.Errorf("read type for %s.%s: %v", column.table, column.column, err)
			continue
		}
		if actual != column.typeName {
			t.Errorf("type %s.%s = %q, want %q", column.table, column.column, actual, column.typeName)
		}
		wantNullable := acceptedNullableColumns[column.table+"."+column.column]
		if gotNullable := !notNull; gotNullable != wantNullable {
			t.Errorf("nullability %s.%s = %t, want %t", column.table, column.column, gotNullable, wantNullable)
		}
	}
}

var acceptedNullableColumns = map[string]bool{
	"profile_energy.regen_anchor_at":       true,
	"energy_reservations.closed_at":        true,
	"sessions.ended_at":                    true,
	"sessions.end_reason":                  true,
	"matches.map_code":                     true,
	"matches.started_at":                   true,
	"matches.ended_at":                     true,
	"matches.finish_reason":                true,
	"matches.terminal_operation_id":        true,
	"match_participants.slot":              true,
	"match_participants.character_code":    true,
	"match_participants.loadout_snapshot":  true,
	"match_participants.eliminated_at_ms":  true,
	"match_participants.elimination_group": true,
	"match_participants.death_reason":      true,
	"match_participants.outcome":           true,
	"match_participants.place_from":        true,
	"match_participants.place_to":          true,
	"operations.request_profile_id":        true,
	"outbox_events.delivered_at":           true,
}

type constraintExpectation struct {
	table, kind, columns, referencedTable, referencedColumns string
}

func assertStructuralKeys(t *testing.T, ctx context.Context, conn *pgx.Conn) {
	t.Helper()
	expectations := []constraintExpectation{
		{"catalog_entities", "p", "code", "", ""},
		{"content_releases", "p", "id", "", ""}, {"content_releases", "u", "sha256", "", ""},
		{"profiles", "p", "id", "", ""}, {"profiles", "u", "nickname_key", "", ""},
		{"profile_characters", "p", "profile_id,character_code", "", ""},
		{"profile_items", "p", "profile_id,item_code", "", ""},
		{"wallets", "p", "profile_id,currency", "", ""},
		{"level_awards", "p", "profile_id,level", "", ""},
		{"profile_energy", "p", "profile_id", "", ""},
		{"energy_reservations", "p", "id", "", ""},
		{"energy_entries", "p", "operation_id,profile_id", "", ""},
		{"runtime_control", "p", "id", "", ""},
		{"sessions", "p", "id", "", ""}, {"sessions", "u", "token_hash", "", ""},
		{"matches", "p", "id", "", ""},
		{"match_participants", "p", "match_id,profile_id", "", ""},
		{"loot_claims", "p", "match_id,entity_id", "", ""},
		{"operations", "p", "id", "", ""}, {"operations", "u", "operation_key", "", ""},
		{"wallet_entries", "p", "operation_id,profile_id,currency,reason", "", ""},
		{"outbox_events", "p", "id", "", ""}, {"outbox_events", "u", "operation_id,profile_id,type", "", ""},
		{"profiles", "f", "selected_character_code", "catalog_entities", "code"},
		{"profile_characters", "f", "profile_id", "profiles", "id"},
		{"profile_characters", "f", "character_code", "catalog_entities", "code"},
		{"profile_characters", "f", "acquired_operation_id", "operations", "id"},
		{"profile_items", "f", "profile_id", "profiles", "id"},
		{"profile_items", "f", "item_code", "catalog_entities", "code"},
		{"wallets", "f", "profile_id", "profiles", "id"},
		{"level_awards", "f", "profile_id", "profiles", "id"},
		{"level_awards", "f", "operation_id", "operations", "id"},
		{"profile_energy", "f", "profile_id", "profiles", "id"},
		{"energy_reservations", "f", "match_id,profile_id", "match_participants", "match_id,profile_id"},
		{"energy_entries", "f", "operation_id", "operations", "id"},
		{"energy_entries", "f", "profile_id", "profiles", "id"},
		{"sessions", "f", "profile_id", "profiles", "id"},
		{"matches", "f", "content_release_id", "content_releases", "id"},
		{"matches", "f", "map_code", "catalog_entities", "code"},
		{"matches", "f", "terminal_operation_id", "operations", "id"},
		{"match_participants", "f", "match_id", "matches", "id"},
		{"match_participants", "f", "profile_id", "profiles", "id"},
		{"match_participants", "f", "character_code", "catalog_entities", "code"},
		{"loot_claims", "f", "match_id,profile_id", "match_participants", "match_id,profile_id"},
		{"loot_claims", "f", "operation_id", "operations", "id"},
		{"operations", "f", "request_profile_id", "profiles", "id"},
		{"wallet_entries", "f", "operation_id", "operations", "id"},
		{"wallet_entries", "f", "profile_id", "profiles", "id"},
		{"wallet_entries", "f", "profile_id,currency", "wallets", "profile_id,currency"},
		{"outbox_events", "f", "operation_id", "operations", "id"},
		{"outbox_events", "f", "profile_id", "profiles", "id"},
		{"profiles", "f", "id,selected_character_code", "profile_characters", "profile_id,character_code"},
	}
	for _, expected := range expectations {
		var exists bool
		err := conn.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1
				FROM pg_constraint AS constraint_row
				JOIN pg_class AS relation ON relation.oid = constraint_row.conrelid
				LEFT JOIN pg_class AS referenced_relation ON referenced_relation.oid = constraint_row.confrelid
				CROSS JOIN LATERAL (
					SELECT string_agg(attribute.attname, ',' ORDER BY key_column.ordinality) AS columns
					FROM unnest(constraint_row.conkey) WITH ORDINALITY AS key_column(attnum, ordinality)
					JOIN pg_attribute AS attribute ON attribute.attrelid = constraint_row.conrelid AND attribute.attnum = key_column.attnum
				) AS local_key
				LEFT JOIN LATERAL (
					SELECT string_agg(attribute.attname, ',' ORDER BY key_column.ordinality) AS columns
					FROM unnest(constraint_row.confkey) WITH ORDINALITY AS key_column(attnum, ordinality)
					JOIN pg_attribute AS attribute ON attribute.attrelid = constraint_row.confrelid AND attribute.attnum = key_column.attnum
				) AS foreign_key ON constraint_row.contype = 'f'
				WHERE relation.relnamespace = 'public'::regnamespace
				  AND relation.relname = $1 AND constraint_row.contype = $2
				  AND local_key.columns = $3
				  AND coalesce(referenced_relation.relname, '') = $4
				  AND coalesce(foreign_key.columns, '') = $5
			)`, expected.table, expected.kind, expected.columns, expected.referencedTable, expected.referencedColumns).Scan(&exists)
		if err != nil {
			t.Errorf("inspect %s key on %s(%s): %v", expected.kind, expected.table, expected.columns, err)
			continue
		}
		if !exists {
			t.Errorf("missing %s key %s(%s) -> %s(%s)", expected.kind, expected.table, expected.columns, expected.referencedTable, expected.referencedColumns)
		}
	}
}

func assertCatalogDeleteRules(t *testing.T, ctx context.Context, conn *pgx.Conn) {
	t.Helper()
	for _, expected := range []struct {
		table, column string
	}{
		{"profiles", "selected_character_code"},
		{"profile_characters", "character_code"},
		{"profile_items", "item_code"},
		{"matches", "map_code"},
		{"match_participants", "character_code"},
	} {
		var action string
		err := conn.QueryRow(ctx, `
			SELECT constraint_row.confdeltype::text
			FROM pg_constraint AS constraint_row
			JOIN pg_class AS relation ON relation.oid = constraint_row.conrelid
			CROSS JOIN LATERAL (
				SELECT string_agg(attribute.attname, ',' ORDER BY key_column.ordinality) AS columns
				FROM unnest(constraint_row.conkey) WITH ORDINALITY AS key_column(attnum, ordinality)
				JOIN pg_attribute AS attribute ON attribute.attrelid = constraint_row.conrelid AND attribute.attnum = key_column.attnum
			) AS local_key
			WHERE constraint_row.contype = 'f'
			  AND relation.relnamespace = 'public'::regnamespace
			  AND relation.relname = $1
			  AND constraint_row.confrelid = 'catalog_entities'::regclass
			  AND local_key.columns = $2`, expected.table, expected.column).Scan(&action)
		if err != nil {
			t.Errorf("read delete action for %s.%s catalog FK: %v", expected.table, expected.column, err)
			continue
		}
		if action != "a" && action != "r" {
			t.Errorf("catalog FK %s.%s delete action = %q, want NO ACTION or RESTRICT", expected.table, expected.column, action)
		}
	}
}

func assertSelectedOwnershipForeignKey(t *testing.T, ctx context.Context, conn *pgx.Conn) {
	t.Helper()
	var deferrable, initiallyDeferred bool
	err := conn.QueryRow(ctx, `
		SELECT constraint_row.condeferrable, constraint_row.condeferred
		FROM pg_constraint AS constraint_row
		WHERE constraint_row.contype = 'f'
		  AND constraint_row.conrelid = 'profiles'::regclass
		  AND constraint_row.confrelid = 'profile_characters'::regclass
		  AND pg_get_constraintdef(constraint_row.oid) LIKE 'FOREIGN KEY (id, selected_character_code)%'`).Scan(&deferrable, &initiallyDeferred)
	if err != nil {
		t.Fatalf("find selected-character ownership FK: %v", err)
	}
	if !deferrable || !initiallyDeferred {
		t.Fatalf("selected-character ownership FK deferrable=%t initially_deferred=%t, want true/true", deferrable, initiallyDeferred)
	}
}

func assertLookupIndexes(t *testing.T, ctx context.Context, conn *pgx.Conn) {
	t.Helper()
	for _, expected := range []struct {
		table, columns, predicate string
	}{
		{"matches", "owner_generation,state", ""},
		{"match_participants", "profile_id,match_id", ""},
		{"energy_reservations", "state,match_id", ""},
		{"wallet_entries", "profile_id,created_at", ""},
		{"energy_entries", "profile_id,created_at", ""},
		{"outbox_events", "created_at", "delivered_at IS NULL"},
		{"outbox_events", "profile_id,created_at", "delivered_at IS NULL"},
		{"sessions", "owner_generation", "ended_at IS NULL"},
	} {
		var exists bool
		err := conn.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1
				FROM pg_index AS index_row
				CROSS JOIN LATERAL (
					SELECT string_agg(attribute.attname, ',' ORDER BY key_column.ordinality) AS columns
					FROM unnest(index_row.indkey) WITH ORDINALITY AS key_column(attnum, ordinality)
					JOIN pg_attribute AS attribute ON attribute.attrelid = index_row.indrelid AND attribute.attnum = key_column.attnum
				) AS keys
				WHERE index_row.indrelid = $1::regclass
				  AND keys.columns = $2
				  AND ($3 = '' OR pg_get_expr(index_row.indpred, index_row.indrelid) LIKE '%' || $3 || '%')
			)`, expected.table, expected.columns, expected.predicate).Scan(&exists)
		if err != nil {
			t.Errorf("look up index %s(%s): %v", expected.table, expected.columns, err)
			continue
		}
		if !exists {
			t.Errorf("missing required lookup index on %s(%s) with predicate %q", expected.table, expected.columns, expected.predicate)
		}
	}
}

func schemaSnapshot(t *testing.T, ctx context.Context, conn *pgx.Conn) string {
	t.Helper()
	var snapshot string
	err := conn.QueryRow(ctx, `
		SELECT coalesce(string_agg(entry, E'\n' ORDER BY entry), '')
		FROM (
			SELECT 'relation:' || class.relkind::text || ':' || class.relname AS entry
			FROM pg_class AS class JOIN pg_namespace AS namespace ON namespace.oid = class.relnamespace
			WHERE namespace.nspname = 'public' AND class.relkind IN ('r', 'S')
			UNION ALL
			SELECT 'constraint:' || relation.relname || ':' || pg_get_constraintdef(constraint_row.oid)
			FROM pg_constraint AS constraint_row JOIN pg_class AS relation ON relation.oid = constraint_row.conrelid
			JOIN pg_namespace AS namespace ON namespace.oid = relation.relnamespace WHERE namespace.nspname = 'public'
			UNION ALL
			SELECT 'index:' || relation.relname || ':' || pg_get_indexdef(index_row.indexrelid)
			FROM pg_index AS index_row JOIN pg_class AS relation ON relation.oid = index_row.indrelid
			JOIN pg_namespace AS namespace ON namespace.oid = relation.relnamespace WHERE namespace.nspname = 'public'
		) AS snapshot_rows`).Scan(&snapshot)
	if err != nil {
		t.Fatalf("snapshot migrated schema: %v", err)
	}
	return snapshot
}

type profileValue struct {
	id, nicknameDisplay, nicknameKey, selectedCharacter string
}

type operationValue struct {
	id, operationKey string
}

type sqlExecutor interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

func profileValues(suffix, selectedCharacter string) profileValue {
	return profileValue{
		id:                stableUUID("profile-" + suffix),
		nicknameDisplay:   "D01 " + suffix,
		nicknameKey:       "d01-" + suffix,
		selectedCharacter: selectedCharacter,
	}
}

func operationValues(suffix, key string) operationValue {
	return operationValue{id: stableUUID("operation-" + suffix), operationKey: key}
}

func stableUUID(value string) string {
	bytes := make([]byte, 16)
	for index, character := range []byte(value) {
		bytes[index%len(bytes)] ^= character
	}
	return fmt.Sprintf("%s-%s-%s-%s-%s", hex.EncodeToString(bytes[0:4]), hex.EncodeToString(bytes[4:6]), hex.EncodeToString(bytes[6:8]), hex.EncodeToString(bytes[8:10]), hex.EncodeToString(bytes[10:16]))
}

func insertProfile(ctx context.Context, executor sqlExecutor, value profileValue) error {
	_, err := executor.Exec(ctx, `
		INSERT INTO profiles (
			id, nickname_display, nickname_key, selected_character_code,
			experience, level, version, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $8)`,
		value.id, value.nicknameDisplay, value.nicknameKey, value.selectedCharacter, int64(0), int16(1), int64(1), time.Now().UTC())
	return err
}

func insertOperation(ctx context.Context, executor sqlExecutor, value operationValue) error {
	_, err := executor.Exec(ctx, `
		INSERT INTO operations (id, operation_key, kind, request_profile_id, request_hash, result, created_at)
		VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7)`,
		value.id, value.operationKey, "profile_initial", nil, bytes32(1), `{"status":"ok"}`, time.Now().UTC())
	return err
}

func insertProfileCharacter(ctx context.Context, executor sqlExecutor, profileID, characterCode, operationID string) error {
	_, err := executor.Exec(ctx, `
		INSERT INTO profile_characters (profile_id, character_code, acquired_operation_id, acquired_at)
		VALUES ($1, $2, $3, $4)`, profileID, characterCode, operationID, time.Now().UTC())
	return err
}

type seededProfile struct {
	profileID, operationID, operationKey string
}

func seedValidProfile(t *testing.T, ctx context.Context, conn *pgx.Conn, suffix string) seededProfile {
	t.Helper()
	mustExec(t, ctx, conn, "INSERT INTO catalog_entities (code, kind) VALUES ($1, $2), ($3, $4) ON CONFLICT (code) DO NOTHING", "joe", "character", "dynamite", "item")
	operation := operationValues(suffix+"-operation", "profile:"+suffix+":initial")
	mustInsertOperation(t, ctx, conn, operation)
	profile := profileValues(suffix, "joe")
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatalf("begin seed profile transaction: %v", err)
	}
	if err := insertProfile(ctx, tx, profile); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("insert seed profile: %v", err)
	}
	if err := insertProfileCharacter(ctx, tx, profile.id, "joe", operation.id); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("insert seed ownership: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit seed profile: %v", err)
	}
	return seededProfile{profileID: profile.id, operationID: operation.id, operationKey: operation.operationKey}
}

func mustInsertOperation(t *testing.T, ctx context.Context, conn *pgx.Conn, value operationValue) {
	t.Helper()
	if err := insertOperation(ctx, conn, value); err != nil {
		t.Fatalf("insert operation %q: %v", value.operationKey, err)
	}
}

func mustExec(t *testing.T, ctx context.Context, executor sqlExecutor, sql string, arguments ...any) {
	t.Helper()
	if _, err := executor.Exec(ctx, sql, arguments...); err != nil {
		t.Fatalf("execute SQL: %v", err)
	}
}

func bytes32(seed byte) []byte {
	value := make([]byte, 32)
	for index := range value {
		value[index] = seed
	}
	return value
}

func assertDeferredSelectedOwnershipRejected(t *testing.T, ctx context.Context, conn *pgx.Conn) {
	t.Helper()
	mustExec(t, ctx, conn, "INSERT INTO catalog_entities (code, kind) VALUES ($1, $2)", "unowned-joe", "character")
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatalf("begin unowned-selection transaction: %v", err)
	}
	if err := insertProfile(ctx, tx, profileValues("unowned", "unowned-joe")); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("insert unowned selected profile before commit: %v", err)
	}
	err = tx.Commit(ctx)
	assertSQLState(t, "selected character ownership at commit", "23503", func() error { return err })
}

func assertSessionConstraints(t *testing.T, ctx context.Context, conn *pgx.Conn, seed seededProfile) {
	t.Helper()
	activeID := stableUUID("session-active")
	mustExec(t, ctx, conn, `INSERT INTO sessions (id, profile_id, token_hash, owner_generation, created_at, ended_at, end_reason)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`, activeID, seed.profileID, bytes32(2), int64(1), time.Now().UTC(), nil, nil)
	assertSQLState(t, "second active session", "23505", func() error {
		_, err := conn.Exec(ctx, `INSERT INTO sessions (id, profile_id, token_hash, owner_generation, created_at, ended_at, end_reason)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`, stableUUID("session-second-active"), seed.profileID, bytes32(3), int64(1), time.Now().UTC(), nil, nil)
		return err
	})
	assertSQLState(t, "active session end fields", "23514", func() error {
		_, err := conn.Exec(ctx, `INSERT INTO sessions (id, profile_id, token_hash, owner_generation, created_at, ended_at, end_reason)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`, stableUUID("session-bad-active"), seed.profileID, bytes32(4), int64(1), time.Now().UTC(), time.Now().UTC(), nil)
		return err
	})
	assertSQLState(t, "closed session end reason", "23514", func() error {
		_, err := conn.Exec(ctx, `INSERT INTO sessions (id, profile_id, token_hash, owner_generation, created_at, ended_at, end_reason)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`, stableUUID("session-no-reason"), seed.profileID, bytes32(7), int64(1), time.Now().UTC(), time.Now().UTC(), nil)
		return err
	})
	assertSQLState(t, "inactive session end timestamp", "23514", func() error {
		_, err := conn.Exec(ctx, `INSERT INTO sessions (id, profile_id, token_hash, owner_generation, created_at, ended_at, end_reason)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`, stableUUID("session-no-ended-at"), seed.profileID, bytes32(8), int64(1), time.Now().UTC(), nil, "logout")
		return err
	})
	assertSQLState(t, "session end reason", "23514", func() error {
		_, err := conn.Exec(ctx, `INSERT INTO sessions (id, profile_id, token_hash, owner_generation, created_at, ended_at, end_reason)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`, stableUUID("session-bad-reason"), seed.profileID, bytes32(9), int64(1), time.Now().UTC(), time.Now().UTC(), "defeated")
		return err
	})
	assertSQLState(t, "session token length", "23514", func() error {
		_, err := conn.Exec(ctx, `INSERT INTO sessions (id, profile_id, token_hash, owner_generation, created_at, ended_at, end_reason)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`, stableUUID("session-short-token"), seed.profileID, []byte{1}, int64(1), time.Now().UTC(), time.Now().UTC(), "logout")
		return err
	})
	assertSQLState(t, "session token unique", "23505", func() error {
		_, err := conn.Exec(ctx, `INSERT INTO sessions (id, profile_id, token_hash, owner_generation, created_at, ended_at, end_reason)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`, stableUUID("session-duplicate-token"), seed.profileID, bytes32(2), int64(1), time.Now().UTC(), time.Now().UTC(), "logout")
		return err
	})
}

func assertReservationConstraints(t *testing.T, ctx context.Context, conn *pgx.Conn, seed seededProfile) {
	t.Helper()
	mustExec(t, ctx, conn, `INSERT INTO content_releases (id, manifest, sha256, created_at) VALUES ($1, $2::jsonb, $3, $4)`, "content-01", `{}`, bytes32(5), time.Now().UTC())
	mustExec(t, ctx, conn, "INSERT INTO catalog_entities (code, kind) VALUES ($1, $2)", "arena-fields", "map")
	matchID := insertPreparingMatch(t, ctx, conn, "first", "content-01", "arena-fields")
	insertParticipant(t, ctx, conn, matchID, seed.profileID, "joe", 1)
	reservationID := stableUUID("reservation-first")
	mustExec(t, ctx, conn, `INSERT INTO energy_reservations (id, match_id, profile_id, ready_revision, units, state, created_at, closed_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, reservationID, matchID, seed.profileID, 1, int16(3), "reserved", time.Now().UTC(), nil)
	assertSQLState(t, "duplicate reservation revision", "23505", func() error {
		_, err := conn.Exec(ctx, `INSERT INTO energy_reservations (id, match_id, profile_id, ready_revision, units, state, created_at, closed_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, stableUUID("reservation-duplicate"), matchID, seed.profileID, 1, int16(3), "released", time.Now().UTC(), time.Now().UTC())
		return err
	})
	assertSQLState(t, "reservation units", "23514", func() error {
		_, err := conn.Exec(ctx, `INSERT INTO energy_reservations (id, match_id, profile_id, ready_revision, units, state, created_at, closed_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, stableUUID("reservation-units"), matchID, seed.profileID, 2, int16(2), "released", time.Now().UTC(), time.Now().UTC())
		return err
	})
	assertSQLState(t, "reservation state", "23514", func() error {
		_, err := conn.Exec(ctx, `INSERT INTO energy_reservations (id, match_id, profile_id, ready_revision, units, state, created_at, closed_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, stableUUID("reservation-state"), matchID, seed.profileID, 3, int16(3), "invalid", time.Now().UTC(), nil)
		return err
	})
	assertSQLState(t, "reserved close timestamp", "23514", func() error {
		_, err := conn.Exec(ctx, "UPDATE energy_reservations SET closed_at = $1 WHERE id = $2", time.Now().UTC(), reservationID)
		return err
	})
	assertSQLState(t, "released reservation close timestamp", "23514", func() error {
		_, err := conn.Exec(ctx, `INSERT INTO energy_reservations (id, match_id, profile_id, ready_revision, units, state, created_at, closed_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, stableUUID("reservation-released-open"), matchID, seed.profileID, 4, int16(3), "released", time.Now().UTC(), nil)
		return err
	})
	secondMatchID := insertPreparingMatch(t, ctx, conn, "second", "content-01", "arena-fields")
	insertParticipant(t, ctx, conn, secondMatchID, seed.profileID, "joe", 1)
	assertSQLState(t, "second active reservation", "23505", func() error {
		_, err := conn.Exec(ctx, `INSERT INTO energy_reservations (id, match_id, profile_id, ready_revision, units, state, created_at, closed_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, stableUUID("reservation-second-active"), secondMatchID, seed.profileID, 1, int16(3), "reserved", time.Now().UTC(), nil)
		return err
	})
}

func insertPreparingMatch(t *testing.T, ctx context.Context, conn *pgx.Conn, suffix, releaseID, mapCode string) string {
	t.Helper()
	id := stableUUID("match-" + suffix)
	mustExec(t, ctx, conn, `INSERT INTO matches (
		id, room_id, owner_generation, content_release_id, map_code, random_seed, state,
		started_at, ended_at, finish_reason, terminal_operation_id
	) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
		id, stableUUID("room-"+suffix), int64(1), releaseID, mapCode, []byte{1}, "preparing", nil, nil, nil, nil)
	return id
}

func insertParticipant(t *testing.T, ctx context.Context, conn *pgx.Conn, matchID, profileID, characterCode string, revision int) {
	t.Helper()
	mustExec(t, ctx, conn, `INSERT INTO match_participants (
		match_id, profile_id, slot, state, ready_revision, character_code, loadout_snapshot,
		entry_energy, eliminated_at_ms, elimination_group, death_reason, outcome,
		place_from, place_to, awarded_xp
	) VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb, $8, $9, $10, $11, $12, $13, $14, $15)`,
		matchID, profileID, int16(0), "ready", revision, characterCode, `{}`, int16(0), nil, nil, nil, nil, nil, nil, int64(0))
}

func assertProfileEnergyAndRuntimeConstraints(t *testing.T, ctx context.Context, conn *pgx.Conn, seed seededProfile) {
	t.Helper()
	assertSQLState(t, "catalog kind", "23514", func() error {
		_, err := conn.Exec(ctx, "INSERT INTO catalog_entities (code, kind) VALUES ($1, $2)", "invalid-kind", "skin")
		return err
	})
	assertSQLState(t, "profile experience", "23514", func() error {
		_, err := conn.Exec(ctx, "UPDATE profiles SET experience = -1 WHERE id = $1", seed.profileID)
		return err
	})
	assertSQLState(t, "profile level", "23514", func() error {
		_, err := conn.Exec(ctx, "UPDATE profiles SET level = 11 WHERE id = $1", seed.profileID)
		return err
	})
	assertSQLState(t, "profile version", "23514", func() error {
		_, err := conn.Exec(ctx, "UPDATE profiles SET version = 0 WHERE id = $1", seed.profileID)
		return err
	})
	assertSQLState(t, "profile nickname key", "23505", func() error {
		duplicate := profileValues("duplicate-nickname", "joe")
		duplicate.nicknameKey = "d01-k02"
		_, err := conn.Exec(ctx, `INSERT INTO profiles (id, nickname_display, nickname_key, selected_character_code, experience, level, version, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $8)`, duplicate.id, duplicate.nicknameDisplay, duplicate.nicknameKey, duplicate.selectedCharacter, int64(0), int16(1), int64(1), time.Now().UTC())
		return err
	})
	assertSQLState(t, "wallet currency", "23514", func() error {
		_, err := conn.Exec(ctx, "INSERT INTO wallets (profile_id, currency, balance) VALUES ($1, $2, $3)", seed.profileID, "adamant", int64(0))
		return err
	})
	mustExec(t, ctx, conn, "INSERT INTO wallets (profile_id, currency, balance) VALUES ($1, $2, $3)", seed.profileID, "gold", int64(0))
	assertSQLState(t, "level award range", "23514", func() error {
		_, err := conn.Exec(ctx, "INSERT INTO level_awards (profile_id, level, operation_id, awarded_at) VALUES ($1, $2, $3, $4)", seed.profileID, int16(1), seed.operationID, time.Now().UTC())
		return err
	})
	mustExec(t, ctx, conn, "INSERT INTO level_awards (profile_id, level, operation_id, awarded_at) VALUES ($1, $2, $3, $4)", seed.profileID, int16(2), seed.operationID, time.Now().UTC())
	assertSQLState(t, "level award once", "23505", func() error {
		_, err := conn.Exec(ctx, "INSERT INTO level_awards (profile_id, level, operation_id, awarded_at) VALUES ($1, $2, $3, $4)", seed.profileID, int16(2), seed.operationID, time.Now().UTC())
		return err
	})
	mustExec(t, ctx, conn, "INSERT INTO profile_energy (profile_id, units, reserved_units, regen_anchor_at) VALUES ($1, $2, $3, $4)", seed.profileID, int64(40), 0, nil)
	assertSQLState(t, "energy reserve value", "23514", func() error {
		_, err := conn.Exec(ctx, "UPDATE profile_energy SET reserved_units = 1 WHERE profile_id = $1", seed.profileID)
		return err
	})
	assertSQLState(t, "full energy anchor", "23514", func() error {
		_, err := conn.Exec(ctx, "UPDATE profile_energy SET regen_anchor_at = $1 WHERE profile_id = $2", time.Now().UTC(), seed.profileID)
		return err
	})
	assertSQLState(t, "below-cap energy anchor", "23514", func() error {
		_, err := conn.Exec(ctx, "UPDATE profile_energy SET units = 39 WHERE profile_id = $1", seed.profileID)
		return err
	})
	mustExec(t, ctx, conn, "INSERT INTO runtime_control (id, generation, instance_id, started_at, state) VALUES ($1, $2, $3, $4, $5)", int16(1), int64(1), stableUUID("runtime-instance"), time.Now().UTC(), "serving")
	assertSQLState(t, "runtime singleton id", "23514", func() error {
		_, err := conn.Exec(ctx, "UPDATE runtime_control SET id = 2 WHERE id = 1")
		return err
	})
	assertSQLState(t, "runtime state", "23514", func() error {
		_, err := conn.Exec(ctx, "UPDATE runtime_control SET state = 'paused' WHERE id = 1")
		return err
	})
}

func assertMatchParticipantLootAndJournalConstraints(t *testing.T, ctx context.Context, conn *pgx.Conn, seed seededProfile) {
	t.Helper()
	mustExec(t, ctx, conn, "INSERT INTO catalog_entities (code, kind) VALUES ($1, $2)", "arena-boundaries", "map")
	mustExec(t, ctx, conn, `INSERT INTO content_releases (id, manifest, sha256, created_at) VALUES ($1, $2::jsonb, $3, $4)`, "content-boundaries", `{}`, bytes32(17), time.Now().UTC())
	assertSQLState(t, "content release sha256 unique", "23505", func() error {
		_, err := conn.Exec(ctx, `INSERT INTO content_releases (id, manifest, sha256, created_at) VALUES ($1, $2::jsonb, $3, $4)`, "content-duplicate", `{}`, bytes32(17), time.Now().UTC())
		return err
	})
	assertSQLState(t, "running match map", "23514", func() error {
		_, err := conn.Exec(ctx, `INSERT INTO matches (id, room_id, owner_generation, content_release_id, map_code, random_seed, state, started_at, ended_at, finish_reason, terminal_operation_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
			stableUUID("running-no-map"), stableUUID("room-running-no-map"), int64(1), "content-boundaries", nil, []byte{1}, "running", time.Now().UTC(), nil, nil, nil)
		return err
	})
	assertSQLState(t, "match state", "23514", func() error {
		_, err := conn.Exec(ctx, `INSERT INTO matches (id, room_id, owner_generation, content_release_id, map_code, random_seed, state, started_at, ended_at, finish_reason, terminal_operation_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
			stableUUID("unknown-match-state"), stableUUID("room-unknown-match-state"), int64(1), "content-boundaries", nil, []byte{1}, "paused", nil, nil, nil, nil)
		return err
	})
	assertSQLState(t, "running match start", "23514", func() error {
		_, err := conn.Exec(ctx, `INSERT INTO matches (id, room_id, owner_generation, content_release_id, map_code, random_seed, state, started_at, ended_at, finish_reason, terminal_operation_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
			stableUUID("running-no-start"), stableUUID("room-running-no-start"), int64(1), "content-boundaries", "arena-boundaries", []byte{1}, "running", nil, nil, nil, nil)
		return err
	})
	assertSQLState(t, "terminal match end", "23514", func() error {
		_, err := conn.Exec(ctx, `INSERT INTO matches (id, room_id, owner_generation, content_release_id, map_code, random_seed, state, started_at, ended_at, finish_reason, terminal_operation_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
			stableUUID("finished-no-end"), stableUUID("room-finished-no-end"), int64(1), "content-boundaries", "arena-boundaries", []byte{1}, "finished", time.Now().UTC(), nil, "completed", nil)
		return err
	})
	assertSQLState(t, "finished match map", "23514", func() error {
		_, err := conn.Exec(ctx, `INSERT INTO matches (id, room_id, owner_generation, content_release_id, map_code, random_seed, state, started_at, ended_at, finish_reason, terminal_operation_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
			stableUUID("finished-no-map"), stableUUID("room-finished-no-map"), int64(1), "content-boundaries", nil, []byte{1}, "finished", time.Now().UTC(), time.Now().UTC(), "completed", nil)
		return err
	})
	assertSQLState(t, "finished match start", "23514", func() error {
		_, err := conn.Exec(ctx, `INSERT INTO matches (id, room_id, owner_generation, content_release_id, map_code, random_seed, state, started_at, ended_at, finish_reason, terminal_operation_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
			stableUUID("finished-no-start"), stableUUID("room-finished-no-start"), int64(1), "content-boundaries", "arena-boundaries", []byte{1}, "finished", nil, time.Now().UTC(), "completed", nil)
		return err
	})
	assertSQLState(t, "canceled match end", "23514", func() error {
		_, err := conn.Exec(ctx, `INSERT INTO matches (id, room_id, owner_generation, content_release_id, map_code, random_seed, state, started_at, ended_at, finish_reason, terminal_operation_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
			stableUUID("canceled-no-end"), stableUUID("room-canceled-no-end"), int64(1), "content-boundaries", nil, []byte{1}, "canceled", nil, nil, "server_failure", nil)
		return err
	})
	matchID := insertPreparingMatch(t, ctx, conn, "constraints", "content-boundaries", "arena-boundaries")
	insertParticipant(t, ctx, conn, matchID, seed.profileID, "joe", 1)
	secondProfile := seedValidProfile(t, ctx, conn, "k02-slot")
	assertSQLState(t, "participant slot unique", "23505", func() error {
		_, err := conn.Exec(ctx, `INSERT INTO match_participants (match_id, profile_id, slot, state, ready_revision, character_code, loadout_snapshot, entry_energy, eliminated_at_ms, elimination_group, death_reason, outcome, place_from, place_to, awarded_xp)
			VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb, $8, $9, $10, $11, $12, $13, $14, $15)`, matchID, secondProfile.profileID, int16(0), "ready", 1, "joe", `{}`, int16(0), nil, nil, nil, nil, nil, nil, int64(0))
		return err
	})
	assertSQLState(t, "participant slot", "23514", func() error {
		_, err := conn.Exec(ctx, "UPDATE match_participants SET slot = 4 WHERE match_id = $1 AND profile_id = $2", matchID, seed.profileID)
		return err
	})
	assertSQLState(t, "participant state", "23514", func() error {
		_, err := conn.Exec(ctx, "UPDATE match_participants SET state = 'spectating' WHERE match_id = $1 AND profile_id = $2", matchID, seed.profileID)
		return err
	})
	assertSQLState(t, "participant entry energy", "23514", func() error {
		_, err := conn.Exec(ctx, "UPDATE match_participants SET entry_energy = 2 WHERE match_id = $1 AND profile_id = $2", matchID, seed.profileID)
		return err
	})
	assertSQLState(t, "participant awarded xp", "23514", func() error {
		_, err := conn.Exec(ctx, "UPDATE match_participants SET awarded_xp = -1 WHERE match_id = $1 AND profile_id = $2", matchID, seed.profileID)
		return err
	})
	assertSQLState(t, "loot participant FK", "23503", func() error {
		_, err := conn.Exec(ctx, `INSERT INTO loot_claims (match_id, entity_id, profile_id, kind, amount, operation_id, claimed_at_ms)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`, matchID, int64(1), stableUUID("not-participant"), "gold", int64(1), seed.operationID, int64(0))
		return err
	})
	assertSQLState(t, "loot amount", "23514", func() error {
		_, err := conn.Exec(ctx, `INSERT INTO loot_claims (match_id, entity_id, profile_id, kind, amount, operation_id, claimed_at_ms)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`, matchID, int64(1), seed.profileID, "gold", int64(0), seed.operationID, int64(0))
		return err
	})
	assertSQLState(t, "wallet entry balance", "23514", func() error {
		_, err := conn.Exec(ctx, `INSERT INTO wallet_entries (operation_id, profile_id, currency, delta, balance_after, reason, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`, seed.operationID, seed.profileID, "gold", int64(-1), int64(-1), "test", time.Now().UTC())
		return err
	})
	assertSQLState(t, "wallet entry composite FK", "23503", func() error {
		_, err := conn.Exec(ctx, `INSERT INTO wallet_entries (operation_id, profile_id, currency, delta, balance_after, reason, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`, seed.operationID, seed.profileID, "crystal", int64(0), int64(0), "test", time.Now().UTC())
		return err
	})
	mustExec(t, ctx, conn, `INSERT INTO wallet_entries (operation_id, profile_id, currency, delta, balance_after, reason, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`, seed.operationID, seed.profileID, "gold", int64(0), int64(0), "test", time.Now().UTC())
	assertSQLState(t, "wallet entry primary key", "23505", func() error {
		_, err := conn.Exec(ctx, `INSERT INTO wallet_entries (operation_id, profile_id, currency, delta, balance_after, reason, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`, seed.operationID, seed.profileID, "gold", int64(0), int64(0), "test", time.Now().UTC())
		return err
	})
	assertSQLState(t, "energy entry operation FK", "23503", func() error {
		_, err := conn.Exec(ctx, `INSERT INTO energy_entries (operation_id, profile_id, units_delta, reserved_delta, units_after, reserved_after, reason, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, stableUUID("unknown-energy-operation"), seed.profileID, int64(0), 0, int64(40), 0, "test", time.Now().UTC())
		return err
	})
	mustExec(t, ctx, conn, `INSERT INTO energy_entries (operation_id, profile_id, units_delta, reserved_delta, units_after, reserved_after, reason, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, seed.operationID, seed.profileID, int64(0), 0, int64(40), 0, "test", time.Now().UTC())
	assertSQLState(t, "energy entry primary key", "23505", func() error {
		_, err := conn.Exec(ctx, `INSERT INTO energy_entries (operation_id, profile_id, units_delta, reserved_delta, units_after, reserved_after, reason, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, seed.operationID, seed.profileID, int64(0), 0, int64(40), 0, "test", time.Now().UTC())
		return err
	})
	mustExec(t, ctx, conn, `INSERT INTO outbox_events (id, operation_id, profile_id, profile_version, type, payload, created_at, delivered_at, attempts)
		VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7, $8, $9)`, stableUUID("outbox-first"), seed.operationID, seed.profileID, int64(1), "profile.created", `{}`, time.Now().UTC(), nil, 0)
	assertSQLState(t, "outbox operation/profile/type unique", "23505", func() error {
		_, err := conn.Exec(ctx, `INSERT INTO outbox_events (id, operation_id, profile_id, profile_version, type, payload, created_at, delivered_at, attempts)
			VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7, $8, $9)`, stableUUID("outbox-duplicate"), seed.operationID, seed.profileID, int64(1), "profile.created", `{}`, time.Now().UTC(), nil, 0)
		return err
	})
}

func assertBinaryNicknameKeys(t *testing.T, ctx context.Context, conn *pgx.Conn, seed seededProfile) {
	t.Helper()
	insertOwnedProfile(t, ctx, conn, "binary-upper", "D01-Binary-Key", seed.operationID)
	insertOwnedProfile(t, ctx, conn, "binary-lower", "d01-binary-key", seed.operationID)
}

func insertOwnedProfile(t *testing.T, ctx context.Context, conn *pgx.Conn, suffix, nicknameKey, operationID string) {
	t.Helper()
	profile := profileValues(suffix, "joe")
	profile.nicknameKey = nicknameKey
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatalf("begin owned profile %s: %v", suffix, err)
	}
	if err := insertProfile(ctx, tx, profile); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("insert owned profile %s: %v", suffix, err)
	}
	if err := insertProfileCharacter(ctx, tx, profile.id, "joe", operationID); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("insert ownership for profile %s: %v", suffix, err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit owned profile %s: %v", suffix, err)
	}
}

func assertUsedCatalogCodesCannotBeDeleted(t *testing.T, ctx context.Context, conn *pgx.Conn, seed seededProfile) {
	t.Helper()
	mustExec(t, ctx, conn, "INSERT INTO profile_items (profile_id, item_code, owned_uses) VALUES ($1, $2, $3)", seed.profileID, "dynamite", 0)
	for _, deletion := range []struct {
		name, code string
	}{
		{"used item code", "dynamite"},
		{"used map code", "arena-fields"},
		{"used character code", "joe"},
	} {
		assertSQLState(t, deletion.name, "23503", func() error {
			_, err := conn.Exec(ctx, "DELETE FROM catalog_entities WHERE code = $1", deletion.code)
			return err
		})
	}
}

func assertSQLState(t *testing.T, name, want string, operation func() error) {
	t.Helper()
	err := operation()
	if err == nil {
		t.Fatalf("%s accepted invalid row, want SQLSTATE %s", name, want)
	}
	var databaseError *pgconn.PgError
	if !errors.As(err, &databaseError) {
		t.Fatalf("%s error = %T %v, want PostgreSQL SQLSTATE %s", name, err, err, want)
	}
	if databaseError.Code != want {
		t.Fatalf("%s SQLSTATE = %s, want %s: %v", name, databaseError.Code, want, databaseError.Message)
	}
}

func assertCount(t *testing.T, ctx context.Context, conn *pgx.Conn, want int, query string, arguments ...any) {
	t.Helper()
	var count int
	if err := conn.QueryRow(ctx, query, arguments...).Scan(&count); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	if count != want {
		t.Fatalf("count rows = %d, want %d", count, want)
	}
}
