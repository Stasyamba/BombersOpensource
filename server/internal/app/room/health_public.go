package room

import (
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
)

var _ app.Health = (*Coordinator)(nil)

func (a *Coordinator) Health() error {
	if !a.owner.Snapshot().ValidAt(time.Now()) {
		return app.ErrUnavailable
	}
	return nil
}
