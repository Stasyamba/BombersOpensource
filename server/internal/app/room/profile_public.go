package room

import (
	"context"
	"time"
)

func (a *Coordinator) LockLobby(ctx context.Context) bool {
	for {
		if ctx.Err() != nil {
			return false
		}
		if a.mu.TryLock() {
			if a.stopping {
				a.mu.Unlock()
				return false
			}
			if ctx.Err() != nil {
				a.mu.Unlock()
				return false
			}
			return true
		}
		timer := time.NewTimer(5 * time.Millisecond)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				<-timer.C
			}
			return false
		case <-timer.C:
		}
	}
}

func (a *Coordinator) UnlockLobby() { a.mu.Unlock() }
