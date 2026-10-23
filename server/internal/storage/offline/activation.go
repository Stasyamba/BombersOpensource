// Package offline implements the two explicit, stopped-owner transitions for
// energy180 and the named reserve. It is never called by a live game actor.
package offline

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/botpool"
	storageowner "github.com/Stasyamba/BombersOpensource/server/internal/storage/ownership"
	storagepool "github.com/Stasyamba/BombersOpensource/server/internal/storage/pool"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var ErrUnknownCommit = errors.New("offline COMMIT outcome unknown; inspect revision/marker or retry the exact request")

type Snapshot struct {
	Interval int    `json:"interval_seconds"`
	Revision int64  `json:"revision"`
	Slots    int    `json:"active_slots"`
	SlotSHA  string `json:"active_slot_sha256"`
	Retired  bool   `json:"named_pool_activated"`
}

type Request struct {
	Interval         int
	ExpectedRevision int64
	Retire           bool
	ExpectedSlotSHA  string
}

type Receipt struct {
	Interval      int   `json:"interval_seconds"`
	Revision      int64 `json:"revision"`
	EnergyChanged bool  `json:"energy_changed"`
	RetiredNow    bool  `json:"retired_now"`
	Noop          bool  `json:"noop"`
}

type slot struct {
	ID   string `json:"id"`
	Slot int    `json:"slot"`
}

func slots(ctx context.Context, tx pgx.Tx) ([]slot, string, error) {
	rows, err := tx.Query(ctx, "SELECT id::text,bot_slot FROM profiles WHERE bot_slot IS NOT NULL ORDER BY bot_slot")
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	list := []slot{}
	digest := sha256.New()
	for rows.Next() {
		var s slot
		if err = rows.Scan(&s.ID, &s.Slot); err != nil {
			return nil, "", err
		}
		list = append(list, s)
		_, _ = fmt.Fprintf(digest, "%d:%s\n", s.Slot, s.ID) // hash.Hash.Write cannot fail.
	}
	return list, fmt.Sprintf("%x", digest.Sum(nil)), rows.Err()
}

func Inspect(ctx context.Context, conn *pgx.Conn) (Snapshot, error) {
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead})
	if err != nil {
		return Snapshot{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var s Snapshot
	if err = tx.QueryRow(ctx, "SELECT interval_seconds,revision,EXISTS(SELECT 1 FROM operations WHERE operation_key=$1) FROM energy_policy WHERE id=1", botpool.ActivationKey).Scan(&s.Interval, &s.Revision, &s.Retired); err != nil {
		return s, err
	}
	list, digest, err := slots(ctx, tx)
	s.Slots = len(list)
	s.SlotSHA = digest
	return s, err
}

// RequireActive runs after owner acquisition, before recovery or provisioning.
func RequireActive(ctx context.Context, pool *storagepool.Pool) error {
	lease, err := pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer lease.Release()
	var interval int
	var activated bool
	if err = lease.QueryRow(ctx, "SELECT interval_seconds,EXISTS(SELECT 1 FROM operations WHERE operation_key=$1 AND encode(request_hash,'hex')=$2) FROM energy_policy WHERE id=1", botpool.ActivationKey, botpool.SHA256).Scan(&interval, &activated); err != nil {
		return err
	}
	if interval != 180 || !activated {
		return errors.New("offline energy180/named-pool activation required before serving")
	}
	return nil
}

func Apply(ctx context.Context, conn *pgx.Conn, r Request) (Receipt, error) {
	if (r.Interval != 60 && r.Interval != 180) || r.ExpectedRevision < 0 || r.Retire && (r.Interval != 180 || len(r.ExpectedSlotSHA) != 64) {
		return Receipt{}, errors.New("invalid offline activation request")
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		return Receipt{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx, "SET LOCAL lock_timeout='5s'; SET LOCAL statement_timeout='60s'"); err != nil {
		return Receipt{}, err
	}
	var held bool
	if err = tx.QueryRow(ctx, "SELECT pg_try_advisory_xact_lock($1)", storageowner.AdvisoryLockKey).Scan(&held); err != nil {
		return Receipt{}, err
	}
	if !held {
		return Receipt{}, errors.New("offline activation requires stopped game owner")
	}
	if _, err = tx.Exec(ctx, "LOCK TABLE runtime_control IN ACCESS EXCLUSIVE MODE"); err != nil {
		return Receipt{}, err
	}
	var old int
	var revision int64
	if err = tx.QueryRow(ctx, "SELECT interval_seconds,revision FROM energy_policy WHERE id=1 FOR UPDATE").Scan(&old, &revision); err != nil {
		return Receipt{}, err
	}
	// Exact request replay after an unknown COMMIT is safe. A stale request
	// after a reverse transition can never advance the policy again.
	if revision != r.ExpectedRevision {
		var exact bool
		hash := energyHash(r.ExpectedRevision, r.Interval)
		if revision == r.ExpectedRevision+1 && old == r.Interval {
			err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM operations WHERE operation_key=$1 AND request_hash=$2)", energyKey(revision), hash[:]).Scan(&exact)
			if err != nil {
				return Receipt{}, err
			}
		}
		if !exact {
			return Receipt{}, errors.New("stale energy policy revision")
		}
	}
	if err = idle(ctx, tx); err != nil {
		return Receipt{}, err
	}
	var at time.Time
	if err = tx.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&at); err != nil {
		return Receipt{}, err
	}
	result := Receipt{Interval: old, Revision: revision}
	if r.Retire {
		var saved []byte
		err = tx.QueryRow(ctx, "SELECT result FROM operations WHERE operation_key=$1 AND encode(request_hash,'hex')=$2", botpool.ActivationKey, botpool.SHA256).Scan(&saved)
		if err == nil {
			var prior struct {
				OldSHA string `json:"old_slot_sha256"`
			}
			if err = json.Unmarshal(saved, &prior); err != nil {
				return Receipt{}, err
			}
			if prior.OldSHA != r.ExpectedSlotSHA {
				return Receipt{}, errors.New("retirement request differs from committed marker")
			}
		} else if errors.Is(err, pgx.ErrNoRows) {
			list, digest, e := slots(ctx, tx)
			if e != nil {
				return Receipt{}, e
			}
			if digest != r.ExpectedSlotSHA || len(list) != 0 && len(list) != 24 {
				return Receipt{}, errors.New("unexpected previous bot reserve")
			}
			for i, s := range list {
				if s.Slot != i+1 {
					return Receipt{}, errors.New("previous bot slots must be exactly1-24")
				}
			}
			// A human collision stops retirement before any profile changes.
			entries, e := botpool.Load()
			if e != nil {
				return Receipt{}, e
			}
			for _, entry := range entries {
				var exists bool
				if e = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM profiles WHERE nickname_key=$1)", canonical(entry.Name)).Scan(&exists); e != nil {
					return Receipt{}, e
				}
				if exists {
					return Receipt{}, fmt.Errorf("manifest nickname collision at slot %d", entry.Slot)
				}
			}
			summary, _ := json.Marshal(map[string]any{"manifest_sha256": botpool.SHA256, "old_slot_sha256": digest, "old_slots": list})
			if _, e = tx.Exec(ctx, "INSERT INTO operations(id,operation_key,kind,request_hash,result,created_at) VALUES($1,$2,'bot_pool.cutover',$3,$4,$5)", uuid.NewString(), botpool.ActivationKey, mustDigest(botpool.SHA256), summary, at); e != nil {
				return Receipt{}, e
			}
			for _, s := range list {
				tag, e := tx.Exec(ctx, "UPDATE profiles SET bot_slot=NULL,version=version+1,updated_at=$3 WHERE id=$1 AND is_bot AND bot_slot=$2", s.ID, s.Slot, at)
				if e != nil {
					return Receipt{}, e
				}
				if tag.RowsAffected() != 1 {
					return Receipt{}, errors.New("retirement profile changed")
				}
			}
			result.RetiredNow = true
		} else {
			return Receipt{}, err
		}
	}
	if r.Interval == 60 {
		// Exact195b must never see a missing early slot and resurrect an
		// archived legacy profile. Reverse is only permitted after full306.
		list, _, e := slots(ctx, tx)
		if e != nil {
			return Receipt{}, e
		}
		entries, e := botpool.Load()
		if e != nil {
			return Receipt{}, e
		}
		if len(list) != len(entries) {
			return Receipt{}, errors.New("rollback requires complete named306 reserve")
		}
		for i, row := range list {
			var key string
			var isBot bool
			if e = tx.QueryRow(ctx, "SELECT nickname_key,is_bot FROM profiles WHERE id=$1", row.ID).Scan(&key, &isBot); e != nil {
				return Receipt{}, e
			}
			if row.Slot != entries[i].Slot || !isBot || key != canonical(entries[i].Name) {
				return Receipt{}, errors.New("rollback named manifest mismatch")
			}
		}
	}
	if old != r.Interval {
		if revision != r.ExpectedRevision {
			return Receipt{}, errors.New("stale energy revision")
		}
		if err = convertEnergy(ctx, tx, at, old, r.Interval, revision+1); err != nil {
			return Receipt{}, err
		}
		result.Interval = r.Interval
		result.Revision = revision + 1
		result.EnergyChanged = true
	}
	result.Noop = !result.EnergyChanged && !result.RetiredNow
	if !result.Noop {
		// Fence a former owner whose advisory connection disappeared while
		// its process still has queued writes. Acquiring the lock alone does
		// not invalidate the previous runtime generation.
		if _, err = tx.Exec(ctx, "UPDATE runtime_control SET generation=generation+1,state='draining' WHERE id=1"); err != nil {
			return Receipt{}, err
		}
		if _, err = tx.Exec(ctx, "UPDATE sessions SET ended_at=$1,end_reason='server_restart' WHERE ended_at IS NULL", at); err != nil {
			return Receipt{}, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return Receipt{}, fmt.Errorf("%w: %v", ErrUnknownCommit, err)
	}
	return result, nil
}

func energyKey(revision int64) string { return fmt.Sprintf("energy-policy:revision:%d", revision) }
func energyHash(expected int64, target int) [32]byte {
	return sha256.Sum256([]byte(fmt.Sprintf("energy-policy/v1|expected=%d|target=%d", expected, target)))
}

func idle(ctx context.Context, tx pgx.Tx) error {
	var busy bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM matches WHERE state='running') OR
 EXISTS(SELECT 1 FROM matches m JOIN match_participants mp ON mp.match_id=m.id WHERE m.state='preparing' AND mp.state IN ('waiting','ready','playing','dead')) OR
 EXISTS(SELECT 1 FROM profile_energy WHERE reserved_units<>0) OR EXISTS(SELECT 1 FROM energy_reservations WHERE state='reserved') OR
 EXISTS(SELECT 1 FROM bot_assignments WHERE status IN ('issued','accepted','admitted','playing','postmatch'))`).Scan(&busy)
	if err != nil {
		return err
	}
	if busy {
		return errors.New("offline activation requires idle matches, reservations and bot assignments")
	}
	return nil
}
