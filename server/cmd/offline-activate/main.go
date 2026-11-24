// Command offline-activate applies stopped-owner transitions for energy and
// the named bot reserve.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/url"
	"os"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/offline"
	"github.com/jackc/pgx/v5"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run() error {
	inspect := flag.Bool("inspect", false, "read-only aggregate policy and active slot digest")
	interval := flag.Int("interval", 180, "target energy interval60 or180")
	expected := flag.Int64("expected-revision", -1, "required revision from inspect")
	retire := flag.Bool("retire-old-pool", false, "retire previous0 or24 bot slots once")
	digest := flag.String("expected-slot-sha256", "", "required previous slot fingerprint from inspect")
	appearance := flag.Bool("apply-bot-appearance", false, "apply one-time appearance to the existing named bot reserve")
	flag.Parse()
	if flag.NArg() != 0 {
		return fmt.Errorf("unexpected arguments")
	}
	if *appearance {
		var incompatible string
		flag.Visit(func(option *flag.Flag) {
			if option.Name != "apply-bot-appearance" && option.Name != "expected-slot-sha256" {
				incompatible = option.Name
			}
		})
		if incompatible != "" {
			return fmt.Errorf("bot appearance activation is incompatible with --%s", incompatible)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		password := os.Getenv("POSTGRES_PASSWORD")
		if password == "" {
			return fmt.Errorf("DATABASE_URL or managed POSTGRES_PASSWORD is required")
		}
		u := url.URL{Scheme: "postgres", User: url.UserPassword("bombers", password), Host: "db:5432", Path: "/bombers", RawQuery: "sslmode=disable"}
		dsn = u.String()
	}
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return fmt.Errorf("connect activation database: %w", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	if *appearance {
		contentRoot := os.Getenv("BOMBERS_CONTENT_ROOT")
		if contentRoot == "" {
			contentRoot = "."
		}
		release, err := catalog.LoadFirstRelease(os.DirFS(contentRoot))
		if err != nil {
			return fmt.Errorf("load bot appearance catalog: %w", err)
		}
		receipt, err := offline.ApplyBotAppearance(ctx, conn, release.Manifest(), *digest)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(receipt)
	}
	if *inspect {
		s, e := offline.Inspect(ctx, conn)
		if e != nil {
			return e
		}
		return json.NewEncoder(os.Stdout).Encode(s)
	}
	receipt, err := offline.Apply(ctx, conn, offline.Request{Interval: *interval, ExpectedRevision: *expected, Retire: *retire, ExpectedSlotSHA: *digest})
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(receipt)
}
