package catalog

import (
	"context"
	"crypto/sha256"
	"encoding/json"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	storagepool "github.com/Stasyamba/BombersOpensource/server/internal/storage/pool"
)

// Seed stores the loaded release and its entities before ownership is acquired.
// raw is the exact source document whose digest identifies this release.
func Seed(ctx context.Context, pool *storagepool.Pool, release catalog.Release, raw []byte) error {
	sum := sha256.Sum256(raw)
	manifest, err := json.Marshal(release.Manifest())
	if err != nil {
		return err
	}
	if _, err = pool.Exec(ctx, `INSERT INTO content_releases(id,manifest,sha256,created_at) VALUES($1,$2,$3,now()) ON CONFLICT(id) DO NOTHING`, release.ID(), manifest, sum[:]); err != nil {
		return err
	}
	for _, c := range release.Manifest().Characters {
		if _, err = pool.Exec(ctx, `INSERT INTO catalog_entities(code,kind) VALUES($1,'character') ON CONFLICT DO NOTHING`, c.Code); err != nil {
			return err
		}
	}
	for _, i := range release.Manifest().Items {
		if _, err = pool.Exec(ctx, `INSERT INTO catalog_entities(code,kind) VALUES($1,'item') ON CONFLICT DO NOTHING`, i.Code); err != nil {
			return err
		}
	}
	for _, color := range release.Manifest().Colors {
		if _, err = pool.Exec(ctx, `INSERT INTO catalog_entities(code,kind) VALUES($1,'color') ON CONFLICT DO NOTHING`, color.Code); err != nil {
			return err
		}
	}
	for _, offer := range release.Manifest().Offers {
		if _, err = pool.Exec(ctx, `INSERT INTO catalog_entities(code,kind) VALUES($1,'offer') ON CONFLICT DO NOTHING`, offer.Code); err != nil {
			return err
		}
	}
	for _, arena := range release.Maps() {
		if _, err = pool.Exec(ctx, `INSERT INTO catalog_entities(code,kind) VALUES($1,'map') ON CONFLICT DO NOTHING`, arena.Code); err != nil {
			return err
		}
	}
	return nil
}
