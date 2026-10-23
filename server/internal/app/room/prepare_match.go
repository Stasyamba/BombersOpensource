package room

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"os"

	"github.com/Stasyamba/BombersOpensource/server/internal/storage/preparation"
	"github.com/google/uuid"
)

func (a *Coordinator) createPreparingFor(ctx context.Context, roomID string) (string, uint64, error) {
	id := uuid.NewString()
	seed := make([]byte, 32)
	if _, err := rand.Read(seed); err != nil {
		return "", 0, err
	}
	// Only the isolated regression runner sets this fixture seed. Persist the
	// same bytes that construct the world so replays retain their provenance.
	if os.Getenv("BOMBERS_TEST_WORLD_SEED") == "1" {
		binary.LittleEndian.PutUint64(seed[:8], 1)
	}
	generation := a.owner.Snapshot().Generation
	roomKind := "unknown"
	if view, ok := a.rooms.Room(roomID); ok {
		roomKind = view.Kind
	}
	err := a.preparation.Create(ctx, preparation.CreateInput{
		OperationKey: "playable:match:" + id, RequestHash: requestHash("match", id), Kind: "match.prepare",
		ExpectedGeneration: generation, MatchID: id, RoomID: roomID, OwnerGeneration: generation,
		ReleaseID: a.release.ID(), Seed: seed, RoomKind: roomKind,
	})
	if err != nil {
		return "", 0, err
	}
	return id, binary.LittleEndian.Uint64(seed[:8]), nil
}
func requestHash(values ...string) []byte {
	h := sha256.New()
	for _, v := range values {
		_, _ = h.Write([]byte(v))
		_, _ = h.Write([]byte{0})
	}
	return h.Sum(nil)
}
