package app

import (
	"errors"
	"fmt"

	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/preparation"
)

var (
	ErrPreparationChanged = errors.New("app: preparation changed")
	ErrReadyConflict      = errors.New("app: ready operation conflict")
	ErrReadyRefused       = errors.New("app: ready refused")
)

// ReadyFailure classifies the established preparation outcomes without
// allowing transport to depend on storage implementation errors.
func ReadyFailure(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, preparation.ErrParticipation), errors.Is(err, preparation.ErrStartComposition):
		return fmt.Errorf("%w: %w", ErrPreparationChanged, err)
	case errors.Is(err, operation.ErrConflict):
		return fmt.Errorf("%w: %w", ErrReadyConflict, err)
	default:
		return fmt.Errorf("%w: %w", ErrReadyRefused, err)
	}
}
