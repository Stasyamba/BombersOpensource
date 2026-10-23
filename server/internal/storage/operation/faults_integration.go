//go:build integration

package operation

import (
	"context"

	storagepool "github.com/Stasyamba/BombersOpensource/server/internal/storage/pool"
	"github.com/jackc/pgx/v5"
)

// IntegrationFaults is available only to integration-tagged test consumers.
// Each hook observes a real D03 transaction: AfterBegin follows BeginTx,
// AfterFence follows the runtime_control FOR SHARE fence, BeforeCommit follows
// all staged writes, and AfterCommit follows successful Commit. It is excluded
// from the ordinary production build and must never decide economic outcomes.
type IntegrationFaults struct {
	AfterBegin   func(context.Context, pgx.Tx, int) error
	AfterFence   func(context.Context, pgx.Tx, int64, int) error
	BeforeCommit func(context.Context, pgx.Tx, int) error
	AfterCommit  func(context.Context, int) error
}

// NewForIntegrationTests supplies observation/fault hooks only in the
// integration build. Production consumers use New and cannot install them.
func NewForIntegrationTests(pool *storagepool.Pool, faults IntegrationFaults) *Store {
	return &Store{pool: pool, faults: integrationFaults(faults)}
}
