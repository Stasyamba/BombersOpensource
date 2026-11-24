package offline

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/Stasyamba/BombersOpensource/server/internal/botpool"
	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	storageowner "github.com/Stasyamba/BombersOpensource/server/internal/storage/ownership"
	"github.com/jackc/pgx/v5"
)

const appearanceKey = "bot-pool:appearance:v1:" + botpool.SHA256

type AppearanceReceipt struct {
	Updated   int  `json:"updated_profiles"`
	Preserved int  `json:"preserved_profiles"`
	Already   bool `json:"already_applied"`
}

// ApplyBotAppearance outfits the existing named reserve once. The owner lock
// keeps it outside a generation that could hold cached profile snapshots.
func ApplyBotAppearance(ctx context.Context, conn *pgx.Conn, manifest catalog.Manifest, expectedSlotSHA string) (AppearanceReceipt, error) {
	var receipt AppearanceReceipt
	if digest, err := hex.DecodeString(expectedSlotSHA); err != nil || len(digest) != sha256.Size {
		return receipt, errors.New("expected a valid named slot fingerprint")
	}
	if err := botpool.ValidateAppearanceCatalog(manifest); err != nil {
		return receipt, err
	}
	entries, err := botpool.Load()
	if err != nil {
		return receipt, err
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		return receipt, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockAppearanceDatabase(ctx, tx); err != nil {
		return receipt, err
	}
	list, fingerprint, err := slots(ctx, tx)
	if err != nil {
		return receipt, err
	}
	if fingerprint != expectedSlotSHA || len(list) != len(entries) {
		return receipt, errors.New("named reserve differs from expected slots")
	}
	hash := sha256.Sum256([]byte(appearanceKey + ":" + fingerprint))
	var priorHash []byte
	var priorReceipt []byte
	err = tx.QueryRow(ctx, "SELECT request_hash, result FROM operations WHERE operation_key=$1", appearanceKey).
		Scan(&priorHash, &priorReceipt)
	if err == nil {
		if !bytes.Equal(priorHash, hash[:]) {
			return receipt, errors.New("committed appearance activation has a different slot fingerprint")
		}
		if err := json.Unmarshal(priorReceipt, &receipt); err != nil {
			return AppearanceReceipt{}, fmt.Errorf("load committed appearance activation: %w", err)
		}
		receipt.Already = true
		return receipt, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return receipt, err
	}
	for i, entry := range entries {
		if list[i].Slot != entry.Slot {
			return AppearanceReceipt{}, errors.New("named reserve has a missing manifest slot")
		}
		changed, preserved, err := applyBotAppearance(ctx, tx, entry, list[i].ID)
		if err != nil {
			return AppearanceReceipt{}, fmt.Errorf("set bot appearance at slot %d: %w", entry.Slot, err)
		}
		if changed {
			receipt.Updated++
		}
		if preserved {
			receipt.Preserved++
		}
	}
	if receipt.Updated > 0 {
		// Fence queued writes from an owner whose lock session was lost.
		if _, err := tx.Exec(ctx, "UPDATE runtime_control SET generation=generation+1,state='draining' WHERE id=1"); err != nil {
			return AppearanceReceipt{}, err
		}
	}
	saved, err := json.Marshal(receipt)
	if err != nil {
		return AppearanceReceipt{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO operations(id,operation_key,kind,request_hash,result,created_at)
 VALUES(gen_random_uuid(),$1,'bot_pool.appearance',$2,$3,clock_timestamp())`, appearanceKey, hash[:], saved)
	if err != nil {
		return AppearanceReceipt{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return AppearanceReceipt{}, fmt.Errorf("%w: %v", ErrUnknownCommit, err)
	}
	return receipt, nil
}

func lockAppearanceDatabase(ctx context.Context, tx pgx.Tx) error {
	if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout='5s'; SET LOCAL statement_timeout='60s'"); err != nil {
		return err
	}
	var held bool
	if err := tx.QueryRow(ctx, "SELECT pg_try_advisory_xact_lock($1)", storageowner.AdvisoryLockKey).Scan(&held); err != nil {
		return err
	}
	if !held {
		return errors.New("bot appearance activation requires a stopped game owner")
	}
	if _, err := tx.Exec(ctx, "LOCK TABLE runtime_control IN ACCESS EXCLUSIVE MODE"); err != nil {
		return err
	}
	if err := idle(ctx, tx); err != nil {
		return err
	}
	var busy bool
	err := tx.QueryRow(ctx, `SELECT
 EXISTS(SELECT 1 FROM matches WHERE state='preparing') OR
 EXISTS(SELECT 1 FROM quick_search_attempts WHERE status='active') OR
 EXISTS(SELECT 1 FROM sessions s JOIN profiles p ON p.id=s.profile_id
        WHERE s.ended_at IS NULL AND NOT p.is_bot AND s.owner_generation=(SELECT generation FROM runtime_control WHERE id=1))`).
		Scan(&busy)
	if err != nil {
		return err
	}
	if busy {
		return errors.New("bot appearance activation requires idle rooms, quick searches and players")
	}
	return nil
}

func applyBotAppearance(ctx context.Context, tx pgx.Tx, entry botpool.Entry, id string) (changed, preserved bool, err error) {
	wantHero, wantColor := entry.Appearance()
	var selected, selectedColor string
	var targetColor *string
	err = tx.QueryRow(ctx, `SELECT p.selected_character_code, selected.color_code, target.color_code
 FROM profiles p JOIN profile_characters selected ON selected.profile_id=p.id AND selected.character_code=p.selected_character_code
 LEFT JOIN profile_characters target ON target.profile_id=p.id AND target.character_code=$4
 WHERE p.id=$1 AND p.is_bot AND p.bot_slot=$2 AND p.nickname_display=$3 FOR UPDATE OF p, selected`,
		id, entry.Slot, entry.Name, wantHero).Scan(&selected, &selectedColor, &targetColor)
	if err != nil {
		return false, false, err
	}
	if selected == wantHero && selectedColor == wantColor {
		return false, false, nil
	}
	// Preserve loadouts with different combat stats, a preexisting color,
	// or missing ownership of the scheduled starter hero.
	if (selected != "joe" && selected != "r2-d3") || selectedColor != "default" || targetColor == nil || *targetColor != "default" {
		return false, true, nil
	}
	if wantColor != "default" {
		color, err := tx.Exec(ctx, `UPDATE profile_characters SET color_code=$3
 WHERE profile_id=$1 AND character_code=$2 AND color_code='default'`, id, wantHero, wantColor)
		if err != nil {
			return false, false, err
		}
		if color.RowsAffected() != 1 {
			return false, false, errors.New("owned character color changed during appearance activation")
		}
	}
	profile, err := tx.Exec(ctx, `UPDATE profiles SET selected_character_code=$2, version=version+1,
 updated_at=clock_timestamp() WHERE id=$1`, id, wantHero)
	if err != nil {
		return false, false, err
	}
	if profile.RowsAffected() != 1 {
		return false, false, errors.New("appearance profile changed during activation")
	}
	return true, false, nil
}
