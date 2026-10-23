package registry

import (
	"bytes"
	"context"
	"testing"
)

func TestArgon2ID_RoundTripAndParameters(t *testing.T) {
	engine, err := NewArgon2ID(Argon2IDConfig{
		MaxConcurrent: 1,
		Random:        bytes.NewReader(bytes.Repeat([]byte{7}, argonSaltBytes)),
	})
	if err != nil {
		t.Fatalf("new Argon2id engine: %v", err)
	}
	digest, err := engine.Hash(context.Background(), "Pass word ")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	if digest.Version != 19 || digest.MemoryKiB != 64*1024 || digest.Passes != 3 || digest.Parallelism != 4 || len(digest.Salt) != 16 || len(digest.Sum) != 32 {
		t.Fatalf("digest parameters = %+v, want D-28 Argon2id parameters", digest)
	}
	if ok, err := engine.Verify(context.Background(), "Pass word ", digest); err != nil || !ok {
		t.Fatalf("verify correct password = %v, %v; want true, nil", ok, err)
	}
	if ok, err := engine.Verify(context.Background(), "Pass word", digest); err != nil || ok {
		t.Fatalf("verify incorrect password = %v, %v; want false, nil", ok, err)
	}
}
