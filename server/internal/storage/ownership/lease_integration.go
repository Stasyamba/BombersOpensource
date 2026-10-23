//go:build integration

package ownership

import (
	"context"

	storagepool "github.com/Stasyamba/BombersOpensource/server/internal/storage/pool"
)

// IntegrationHooks observe actual lease acquisition steps. They exist only in
// integration builds and run inside Store.Acquire on the dedicated connection.
type IntegrationHooks struct {
	AfterOwnerConnectionOpen func(context.Context, int32) error
	BeforeGenerationAdvance  func(context.Context, int32) error
	AfterAdvisoryLock        func(context.Context, int32) error
}

func NewForIntegrationTests(pool *storagepool.Pool, hooks IntegrationHooks) *Store {
	return &Store{pool: pool, hooks: integrationHooks{hooks: hooks}}
}

type integrationHooks struct{ hooks IntegrationHooks }

func (h integrationHooks) ownerConnectionOpen(ctx context.Context, pid int32) error {
	if h.hooks.AfterOwnerConnectionOpen != nil {
		return h.hooks.AfterOwnerConnectionOpen(ctx, pid)
	}
	return nil
}
func (h integrationHooks) advisoryLockAcquired(ctx context.Context, pid int32) error {
	if h.hooks.AfterAdvisoryLock != nil {
		return h.hooks.AfterAdvisoryLock(ctx, pid)
	}
	return nil
}
func (h integrationHooks) beforeGenerationAdvance(ctx context.Context, pid int32) error {
	if h.hooks.BeforeGenerationAdvance != nil {
		return h.hooks.BeforeGenerationAdvance(ctx, pid)
	}
	return nil
}
