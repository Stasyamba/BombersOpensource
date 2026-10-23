//go:build integration

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	storagepool "github.com/Stasyamba/BombersOpensource/server/internal/storage/pool"
	"github.com/jackc/pgx/v5"
)

func TestIntegrationEarlyProgressActivationGuardAllowsFreshAndRejectsUnmarked(t *testing.T) {
	base := os.Getenv("TEST_DATABASE_URL")
	if base == "" {
		t.Fatal("TEST_DATABASE_URL is required")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	random := make([]byte, 6)
	if _, err := rand.Read(random); err != nil {
		t.Fatal(err)
	}
	name := "bombers_early_guard_" + hex.EncodeToString(random)
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		_, _ = admin.Exec(cleanup, "DROP DATABASE "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
		_ = admin.Close(cleanup)
	})
	parsed, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	parsed.Path, parsed.RawPath = "/"+name, ""
	dsn := parsed.String()
	goose := os.Getenv("GOOSE_BIN")
	if goose == "" {
		goose = "goose"
	}
	command := exec.CommandContext(ctx, goose, "-dir", filepath.Join("..", "..", "db", "migrations"), "postgres", "up")
	command.Env = append(os.Environ(), "GOOSE_DBSTRING="+dsn)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("migrate: %v: %s", err, strings.ReplaceAll(string(output), dsn, "[OWNED_DB]"))
	}
	pool, err := storagepool.Open(ctx, storagepool.Config{ConnectionString: dsn, MaxConns: 2, MaxConnIdleTime: time.Minute, MaxConnLifetime: time.Hour, AcquireTimeout: time.Second, SQLTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := requireEarlyProgressCutover(ctx, pool); err != nil {
		t.Fatalf("fresh database marker missing: %v", err)
	}
	if _, err := pool.Exec(ctx, "DELETE FROM economy_cutovers WHERE id='content-05'"); err != nil {
		t.Fatal(err)
	}
	if err := requireEarlyProgressCutover(ctx, pool); !errors.Is(err, errEarlyProgressCutoverRequired) {
		t.Fatalf("unactivated database guard=%v", err)
	}
}
