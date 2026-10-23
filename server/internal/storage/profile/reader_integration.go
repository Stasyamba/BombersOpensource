//go:build integration

package profile

import (
	"context"

	storagepool "github.com/Stasyamba/BombersOpensource/server/internal/storage/pool"
	"github.com/jackc/pgx/v5"
)

// IntegrationReadObserver observes the actual repeatable-read transaction
// opened by Reader. It exists only for integration assertions and exposes no
// application callback or SQL execution surface.
type IntegrationReadObserver interface {
	Transaction(isolation, readOnly string)
	SnapshotRead()
}

// NewReaderForIntegrationTests uses the normal Reader implementation while
// reporting transaction facts after PostgreSQL accepted the transaction.
func NewReaderForIntegrationTests(pool *storagepool.Pool, store *Store, observer IntegrationReadObserver) *Reader {
	reader := NewReader(pool, store)
	if observer != nil {
		reader.observer = integrationReadObserver{observer: observer}
	}
	return reader
}

type integrationReadObserver struct{ observer IntegrationReadObserver }

func (observer integrationReadObserver) started(ctx context.Context, tx pgx.Tx) error {
	var isolation, readOnly string
	if err := tx.QueryRow(ctx, "SHOW transaction_isolation").Scan(&isolation); err != nil {
		return err
	}
	if err := tx.QueryRow(ctx, "SHOW transaction_read_only").Scan(&readOnly); err != nil {
		return err
	}
	observer.observer.Transaction(isolation, readOnly)
	return nil
}

func (observer integrationReadObserver) snapshotRead() { observer.observer.SnapshotRead() }
