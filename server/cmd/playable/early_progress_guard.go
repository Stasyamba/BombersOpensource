package main

import (
	"context"
	"errors"
	"fmt"

	storagepool "github.com/Stasyamba/BombersOpensource/server/internal/storage/pool"
)

var errEarlyProgressCutoverRequired = errors.New("content-05 requires the offline early-progress cutover before serving existing profiles")

func requireEarlyProgressCutover(ctx context.Context, pool *storagepool.Pool) error {
	lease, err := pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer lease.Release()
	var applied bool
	if err := lease.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM economy_cutovers WHERE id='content-05')").Scan(&applied); err != nil {
		return fmt.Errorf("read early-progress activation: %w", err)
	}
	if !applied {
		return errEarlyProgressCutoverRequired
	}
	return nil
}
