//go:build integration

package purchase_test

import (
	"context"
	"errors"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	storagepool "github.com/Stasyamba/BombersOpensource/server/internal/storage/pool"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/purchase"
	"testing"
	"time"
)

func TestIntegrationItemSelectionUnknownCommitResolvesOnce(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db := newDatabase(t, ctx)
	id := profileID(9)
	seedProfile(t, ctx, db.conn, id, 1, 0, 0)
	if _, err := db.conn.Exec(ctx, `INSERT INTO profile_items(profile_id,item_code,owned_uses) VALUES($1,'dynamite',5)`, id); err != nil {
		t.Fatal(err)
	}
	pool, err := storagepool.Open(ctx, storagepool.Config{ConnectionString: db.url, MaxConns: 4, MaxConnIdleTime: time.Minute, MaxConnLifetime: time.Hour, MaxConnLifetimeJitter: time.Minute, AcquireTimeout: time.Second, SQLTimeout: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	lost := purchase.New(operation.NewForIntegrationTests(pool, operation.IntegrationFaults{AfterCommit: func(context.Context, int) error { return operation.ErrCommitResponseLost }}))
	ordinary := purchase.New(operation.New(pool))
	for i, code := range []string{"dynamite", ""} {
		input := purchase.SelectItemInput{Operation: effectInput(id, "selection-unknown-"+code, byte(90+i), "profile.item.select"), ProfileID: id, Code: code, RequiredLevel: 1}
		if _, err := lost.SelectItem(ctx, input); !errors.Is(err, operation.ErrOutcomeUnknown) {
			t.Fatalf("lost response=%v", err)
		}
		receipt, err := ordinary.SelectItem(ctx, input)
		if err != nil || !receipt.Operation.Replay {
			t.Fatalf("replay=%+v error=%v", receipt, err)
		}
		var saved *string
		var version int64
		if err := db.conn.QueryRow(ctx, `SELECT selected_item_code,version FROM profiles WHERE id=$1`, id).Scan(&saved, &version); err != nil {
			t.Fatal(err)
		}
		if version != int64(i+2) || (code == "" && saved != nil) || (code != "" && (saved == nil || *saved != code)) {
			t.Fatalf("selected=%v version=%d", saved, version)
		}
		if itemCount(t, ctx, db.conn, id, "dynamite") != 5 || wallet(t, ctx, db.conn, id, "gold") != 0 {
			t.Fatal("selection spent persistent capacity/currency")
		}
		changed := input
		changed.Operation.RequestHash = hash(99)
		if _, err := ordinary.SelectItem(ctx, changed); !errors.Is(err, operation.ErrConflict) {
			t.Fatalf("changed intent=%v", err)
		}
	}
}
