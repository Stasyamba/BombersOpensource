// Command offline-activate inspects or changes only a stopped game's energy
// policy and, explicitly, retires the previous bot reserve once.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/url"
	"os"
	"time"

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
	flag.Parse()
	if flag.NArg() != 0 {
		return fmt.Errorf("unexpected arguments")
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
