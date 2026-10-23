//go:build integration

package readiness_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestIntegrationF07PublishedTCPReady(t *testing.T) {
	connectionString := os.Getenv("TEST_DATABASE_URL")
	if connectionString == "" {
		t.Fatal("TEST_DATABASE_URL is required for the run-owned PostgreSQL consumer")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, connectionString)
	if err != nil {
		// The connection string contains the generated run credential.
		t.Fatal("published TCP endpoint is unavailable before final PostgreSQL startup")
	}
	defer conn.Close(ctx)
	var marker int
	if err := conn.QueryRow(ctx, "SELECT value FROM f07_readiness_marker").Scan(&marker); err != nil {
		t.Fatal("the controlled SQL initialization did not finish before the consumer")
	}
	if marker != 1 {
		t.Fatalf("controlled initialization marker = %d, want 1", marker)
	}
}
