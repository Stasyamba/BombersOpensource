package profile

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/Stasyamba/BombersOpensource/server/internal/identity"
	domain "github.com/Stasyamba/BombersOpensource/server/internal/profile"
	storagepool "github.com/Stasyamba/BombersOpensource/server/internal/storage/pool"
	"github.com/jackc/pgx/v5"
)

// Reader owns typed durable profile reads used by application scenarios. It
// deliberately begins a read-only REPEATABLE READ transaction for a snapshot
// that may span profile root, wallets, energy and ownership rows.
type Reader struct {
	eligibilityMu sync.Mutex
	eligibility   map[string]shopEligibility
	pool          *storagepool.Pool
	store         *Store
	observer      readerObserver
}

// QuickStarts counts begun matches, irrespective of their later outcome. Old
// explicit quick origins recover missing links; unknown origins stay unknown.
// It is read before room ownership is acquired, under the request deadline.
func (r *Reader) QuickStarts(ctx context.Context, profileID string) (count int, known bool, err error) {
	lease, err := r.pool.Acquire(ctx)
	if err != nil {
		return 0, false, err
	}
	defer lease.Release()
	err = lease.QueryRow(ctx, `WITH starts AS (
 SELECT DISTINCT match_id FROM quick_search_attempts WHERE profile_id=$1 AND playing_at IS NOT NULL AND match_id IS NOT NULL
 UNION
 SELECT m.id FROM matches m JOIN match_participants mp ON mp.match_id=m.id WHERE mp.profile_id=$1 AND m.room_kind='quick' AND m.started_at IS NOT NULL AND mp.entry_energy=3
), evidence AS (
 SELECT COUNT(*)::integer AS n FROM starts
)
SELECT n, NOT EXISTS(SELECT 1 FROM match_participants mp JOIN matches m ON m.id=mp.match_id WHERE mp.profile_id=$1 AND m.started_at IS NOT NULL AND mp.entry_energy=3 AND m.room_kind='unknown')
 AND (n>0 OR (p.experience=0 AND p.level=1 AND p.quick_matches_completed=0 AND NOT p.quick_match_crystal_awarded AND p.selected_character_code IN ('joe','r2-d3')
 AND NOT EXISTS(SELECT 1 FROM profile_characters pc WHERE pc.profile_id=p.id AND pc.character_code NOT IN ('joe','r2-d3'))
 AND NOT EXISTS(SELECT 1 FROM profile_characters cc WHERE cc.profile_id=p.id AND cc.color_code<>'default')
 AND NOT EXISTS(SELECT 1 FROM profile_items i WHERE i.profile_id=p.id AND i.owned_uses>0)
 AND NOT EXISTS(SELECT 1 FROM match_participants mp JOIN matches m ON m.id=mp.match_id WHERE mp.profile_id=p.id AND m.started_at IS NOT NULL AND mp.entry_energy=3)))
FROM profiles p CROSS JOIN evidence WHERE p.id=$1`, profileID).Scan(&count, &known)
	return
}

// CompetitiveRecord is observed match evidence for quick-play suitability.
// It excludes cancellations and technical outcomes; zero games carries high
// uncertainty in the pure policy rather than implying novice skill.
func (r *Reader) CompetitiveRecord(ctx context.Context, profileID string) (played, wins int, err error) {
	lease, err := r.pool.Acquire(ctx)
	if err != nil {
		return 0, 0, err
	}
	defer lease.Release()
	err = lease.QueryRow(ctx, `SELECT COUNT(*)::integer,COUNT(*) FILTER (WHERE mp.place_from=1 AND mp.place_to=1)::integer FROM match_participants mp JOIN matches m ON m.id=mp.match_id WHERE mp.profile_id=$1 AND m.state='finished' AND mp.state='done' AND mp.outcome='ordinary'`, profileID).Scan(&played, &wins)
	return played, wins, err
}

func (r *Reader) ResolveBotSlot(ctx context.Context, slot int) (domain.Snapshot, bool, error) {
	lease, err := r.pool.Acquire(ctx)
	if err != nil {
		return domain.Snapshot{}, false, err
	}
	var id string
	err = lease.QueryRow(ctx, `SELECT id FROM profiles WHERE is_bot AND bot_slot=$1`, slot).Scan(&id)
	lease.Release()
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Snapshot{}, false, nil
	}
	if err != nil {
		return domain.Snapshot{}, false, err
	}
	profile, err := r.Read(ctx, id)
	return profile, err == nil, err
}

// ClaimLegacyBotSlot links only an already trusted bot profile to a stable
// slot. It never changes wallets, energy, progression, or a human profile.
func (r *Reader) ClaimLegacyBotSlot(ctx context.Context, profileID string, slot int) error {
	lease, err := r.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer lease.Release()
	var id string
	err = lease.QueryRow(ctx, `UPDATE profiles SET bot_slot=$2 WHERE id=$1 AND is_bot AND bot_slot IS NULL RETURNING id`, profileID, slot).Scan(&id)
	return err
}

// readerObserver is unset in production. The integration constructor supplies
// it only to prove properties of the actual reader transaction.
type readerObserver interface {
	started(context.Context, pgx.Tx) error
	snapshotRead()
}

type observedReaderTx struct {
	pgx.Tx
	observer readerObserver
}

func (tx observedReaderTx) D05SnapshotReadBoundaryForTesting() {
	tx.observer.snapshotRead()
}

func NewReader(pool *storagepool.Pool, store *Store) *Reader {
	return &Reader{pool: pool, store: store}
}

func (r *Reader) Read(ctx context.Context, profileID string) (domain.Snapshot, error) {
	lease, err := r.pool.Acquire(ctx)
	if err != nil {
		return domain.Snapshot{}, err
	}
	defer lease.Release()
	tx, err := lease.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return domain.Snapshot{}, err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	readTx, err := r.observe(ctx, tx)
	if err != nil {
		return domain.Snapshot{}, err
	}
	snapshot, err := r.store.Read(ctx, readTx, profileID)
	if err != nil {
		return domain.Snapshot{}, err
	}
	if err = r.readShopEligibility(ctx, readTx, &snapshot); err != nil {
		return domain.Snapshot{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Snapshot{}, err
	}
	return snapshot, nil
}

// NicknameResolution is the consistent durable answer required before a
// known-profile login. Active is observed beside the exact profile snapshot.
type NicknameResolution struct {
	Profile      domain.Snapshot
	Found        bool
	Active       bool
	ExternalOnly bool
}

func (r *Reader) ResolveNickname(ctx context.Context, nicknameKey string) (NicknameResolution, error) {
	return r.resolveLoginProfile(ctx, "SELECT id FROM profiles WHERE nickname_key=$1", nicknameKey)
}

func (r *Reader) ResolveExternal(ctx context.Context, key identity.External) (NicknameResolution, error) {
	return r.resolveLoginProfile(ctx, "SELECT profile_id FROM external_identities WHERE provider=$1 AND subject=$2", key.Provider, key.Subject)
}

func (r *Reader) resolveLoginProfile(ctx context.Context, lookup string, args ...any) (NicknameResolution, error) {
	lease, err := r.pool.Acquire(ctx)
	if err != nil {
		return NicknameResolution{}, err
	}
	defer lease.Release()
	tx, err := lease.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return NicknameResolution{}, err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	readTx, err := r.observe(ctx, tx)
	if err != nil {
		return NicknameResolution{}, err
	}
	var profileID string
	if err := readTx.QueryRow(ctx, lookup, args...).Scan(&profileID); errors.Is(err, pgx.ErrNoRows) {
		if err := tx.Commit(ctx); err != nil {
			return NicknameResolution{}, err
		}
		return NicknameResolution{}, nil
	} else if err != nil {
		return NicknameResolution{}, fmt.Errorf("resolve login profile: %w", err)
	}
	profile, err := r.store.Read(ctx, readTx, profileID)
	if err != nil {
		return NicknameResolution{}, fmt.Errorf("read resolved profile: %w", err)
	}
	if err = r.readShopEligibility(ctx, readTx, &profile); err != nil {
		return NicknameResolution{}, err
	}
	var active, externalOnly bool
	if err := readTx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM sessions WHERE profile_id=$1 AND ended_at IS NULL),
		login_kind='external' FROM profiles WHERE id=$1`, profile.ID).Scan(&active, &externalOnly); err != nil {
		return NicknameResolution{}, fmt.Errorf("resolve login admission: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return NicknameResolution{}, err
	}
	return NicknameResolution{Profile: profile, Found: true, Active: active, ExternalOnly: externalOnly}, nil
}

func (r *Reader) observe(ctx context.Context, tx pgx.Tx) (pgx.Tx, error) {
	if r.observer == nil {
		return tx, nil
	}
	if err := r.observer.started(ctx, tx); err != nil {
		return nil, err
	}
	return observedReaderTx{Tx: tx, observer: r.observer}, nil
}

// Version is the narrow profile-version lookup used to construct existing
// profile expectations for durable effects. It does not renew a session or
// open a transaction callback to application code.
func (r *Reader) Version(ctx context.Context, profileID string) (int64, error) {
	lease, err := r.pool.Acquire(ctx)
	if err != nil {
		return 0, err
	}
	defer lease.Release()
	var version int64
	err = lease.QueryRow(ctx, "SELECT version FROM profiles WHERE id=$1", profileID).Scan(&version)
	return version, err
}
