//go:build integration

package ownership

import (
	"context"

	storageowner "github.com/Stasyamba/BombersOpensource/server/internal/storage/ownership"
	storagepool "github.com/Stasyamba/BombersOpensource/server/internal/storage/pool"
)

// IntegrationHooks are compiled only for S09 integration tests. Acquisition
// hooks run inside storage ownership's real dedicated connection path;
// monitor hooks remain at the manager's ready-state publication boundary.
type IntegrationHooks struct {
	AfterOwnerConnectionOpen func(context.Context, int32) error
	BeforeGenerationAdvance  func(context.Context, int32) error
	AfterAdvisoryLock        func(context.Context, int32) error
	AfterProbeProcessed      func(context.Context, ReadyState, error) error
	AfterMonitorExit         func(context.Context) error
}

func NewForIntegrationTests(pool *storagepool.Pool, config Config, hooks IntegrationHooks) (*Manager, error) {
	if pool == nil {
		return nil, ErrInvalidConfig
	}
	leases := storageowner.NewForIntegrationTests(pool, storageowner.IntegrationHooks{
		AfterOwnerConnectionOpen: hooks.AfterOwnerConnectionOpen,
		BeforeGenerationAdvance:  hooks.BeforeGenerationAdvance,
		AfterAdvisoryLock:        hooks.AfterAdvisoryLock,
	})
	return newManager(leases, config, realClock{}, nil, nil, managerHooks{
		afterProbeProcessed: hooks.AfterProbeProcessed,
		afterMonitorExit:    hooks.AfterMonitorExit,
	})
}
