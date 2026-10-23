package registry

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"

	"golang.org/x/crypto/argon2"
)

const (
	argonVersion     = 19
	argonMemoryKiB   = 64 * 1024
	argonPasses      = 3
	argonParallelism = 4
	argonSaltBytes   = 16
	argonHashBytes   = 32
)

var ErrInvalidPasswordConfig = errors.New("room password configuration is invalid")

// Argon2IDConfig requires the embedding application to choose a bounded
// concurrency limit. S04 deliberately does not choose an operational number.
type Argon2IDConfig struct {
	MaxConcurrent int
	Random        io.Reader
}

// Argon2ID is the D-28 password engine. Its semaphore bounds callers without
// spawning goroutines; both Hash and Verify execute before registry mutation.
type Argon2ID struct {
	random io.Reader
	slots  chan struct{}
}

var _ PasswordEngine = (*Argon2ID)(nil)

func NewArgon2ID(config Argon2IDConfig) (*Argon2ID, error) {
	if config.MaxConcurrent < 1 {
		return nil, ErrInvalidPasswordConfig
	}
	if config.Random == nil {
		config.Random = rand.Reader
	}
	return &Argon2ID{random: config.Random, slots: make(chan struct{}, config.MaxConcurrent)}, nil
}

func (engine *Argon2ID) Hash(ctx context.Context, password string) (PasswordDigest, error) {
	if err := engine.acquire(ctx); err != nil {
		return PasswordDigest{}, err
	}
	defer engine.release()
	salt := make([]byte, argonSaltBytes)
	if _, err := io.ReadFull(engine.random, salt); err != nil {
		return PasswordDigest{}, fmt.Errorf("read room password salt: %w", err)
	}
	sum := argon2.IDKey([]byte(password), salt, argonPasses, argonMemoryKiB, argonParallelism, argonHashBytes)
	return PasswordDigest{Version: argon2.Version, MemoryKiB: argonMemoryKiB, Passes: argonPasses, Parallelism: argonParallelism, Salt: salt, Sum: sum}, nil
}

func (engine *Argon2ID) Verify(ctx context.Context, password string, digest PasswordDigest) (bool, error) {
	if !validArgonDigest(digest) {
		return false, errors.New("invalid room password digest")
	}
	if err := engine.acquire(ctx); err != nil {
		return false, err
	}
	defer engine.release()
	sum := argon2.IDKey([]byte(password), digest.Salt, digest.Passes, digest.MemoryKiB, digest.Parallelism, uint32(len(digest.Sum)))
	return subtle.ConstantTimeCompare(sum, digest.Sum) == 1, nil
}

func (engine *Argon2ID) acquire(ctx context.Context) error {
	select {
	case engine.slots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (engine *Argon2ID) release() { <-engine.slots }

func validArgonDigest(digest PasswordDigest) bool {
	return digest.Version == argonVersion && digest.MemoryKiB == argonMemoryKiB && digest.Passes == argonPasses &&
		digest.Parallelism == argonParallelism && len(digest.Salt) == argonSaltBytes && len(digest.Sum) == argonHashBytes
}
