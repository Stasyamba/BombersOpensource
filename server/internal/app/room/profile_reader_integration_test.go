//go:build integration

package room

import (
	"context"
	"time"

	domainprofile "github.com/Stasyamba/BombersOpensource/server/internal/profile"
	storagepool "github.com/Stasyamba/BombersOpensource/server/internal/storage/pool"
	profilestore "github.com/Stasyamba/BombersOpensource/server/internal/storage/profile"
)

// Fault gates wrap the production reader instead of duplicating its SQL. Each
// call owns one connection, just as the former direct-connection test adapter did.
func integrationReader(ctx context.Context, url string) (*profilestore.Reader, func(), error) {
	pool, err := storagepool.Open(ctx, storagepool.Config{
		ConnectionString: url, MaxConns: 1, MaxConnIdleTime: time.Minute,
		MaxConnLifetime: time.Hour, AcquireTimeout: time.Minute, SQLTimeout: time.Minute,
	})
	if err != nil {
		return nil, nil, err
	}
	return profilestore.NewReader(pool, profilestore.New()), pool.Close, nil
}

func integrationReadProfile(ctx context.Context, url, profileID string) (domainprofile.Snapshot, error) {
	reader, closeReader, err := integrationReader(ctx, url)
	if err != nil {
		return domainprofile.Snapshot{}, err
	}
	defer closeReader()
	return reader.Read(ctx, profileID)
}

func integrationResolveNickname(ctx context.Context, url, nicknameKey string) (profilestore.NicknameResolution, error) {
	reader, closeReader, err := integrationReader(ctx, url)
	if err != nil {
		return profilestore.NicknameResolution{}, err
	}
	defer closeReader()
	return reader.ResolveNickname(ctx, nicknameKey)
}

func integrationProfileVersion(ctx context.Context, url, profileID string) (int64, error) {
	reader, closeReader, err := integrationReader(ctx, url)
	if err != nil {
		return 0, err
	}
	defer closeReader()
	return reader.Version(ctx, profileID)
}
