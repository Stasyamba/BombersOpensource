package room

import (
	"sync"

	"github.com/Stasyamba/BombersOpensource/server/internal/app/match"
)

// activeActorIndex is the IO-free realtime admission index. Room preparation
// stays under Coordinator.mu; only a committed playing actor is published.
type activeActorIndex struct {
	mu     sync.RWMutex
	byRoom map[string]*match.Owner
}

func newActiveActorIndex() activeActorIndex {
	return activeActorIndex{byRoom: map[string]*match.Owner{}}
}
func (index *activeActorIndex) get(roomID string) *match.Owner {
	index.mu.RLock()
	actor := index.byRoom[roomID]
	index.mu.RUnlock()
	return actor
}
func (index *activeActorIndex) publish(roomID string, actor *match.Owner) {
	index.mu.Lock()
	index.byRoom[roomID] = actor
	index.mu.Unlock()
}
func (index *activeActorIndex) remove(roomID string, actor *match.Owner) {
	index.mu.Lock()
	if index.byRoom[roomID] == actor {
		delete(index.byRoom, roomID)
	}
	index.mu.Unlock()
}
func (index *activeActorIndex) clear() {
	index.mu.Lock()
	index.byRoom = map[string]*match.Owner{}
	index.mu.Unlock()
}
