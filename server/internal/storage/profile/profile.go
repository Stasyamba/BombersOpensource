// Package profile reads and creates durable profiles.
package profile

import (
	"context"
	"fmt"
	"slices"

	domain "github.com/Stasyamba/BombersOpensource/server/internal/profile"
	"github.com/jackc/pgx/v5"
)

// Store creates and reads durable profiles. The caller owns tx: D05 never
// begins, commits, or rolls it back, so S01 can add its session writes to the
// same successful transaction.
type Store struct{}

// New constructs the D05 profile storage boundary.
func New() *Store { return &Store{} }

// SnapshotReadBoundaryForTesting notifies a semantic observation hook carried
// by a test transaction. CreateOrLoad calls it after consuming its first
// logical read of an existing profile state: after the complete Scan for a
// one-statement snapshot, or after consuming the profile root (and acquiring
// any root lock) for a multi-statement snapshot. Ordinary pgx transactions do
// not implement the hook, so this function has no production effect and does
// not constrain SQL spelling or statement shape.
func SnapshotReadBoundaryForTesting(tx pgx.Tx) {
	if observer, ok := tx.(interface{ D05SnapshotReadBoundaryForTesting() }); ok {
		observer.D05SnapshotReadBoundaryForTesting()
	}
}

// CreateOrLoad creates the full starter profile or returns the existing
// profile addressed by input.Nickname.Key. operationID is the durable D03
// operation already inserted by the caller's transaction and records starter
// character acquisition. created distinguishes the initial creation from a
// replay or a concurrent nickname collision. Even in the D03 default READ
// COMMITTED transaction, its Snapshot must describe one complete committed
// profile state; it must not mix root, wallet, energy, or ownership rows from
// different commits. Store may lock the profile root while assembling the
// state or use a single statement snapshot, but it never changes isolation or
// owns the transaction lifecycle.
func (s *Store) CreateOrLoad(ctx context.Context, tx pgx.Tx, input domain.CreateInput, operationID string) (snapshot domain.Snapshot, created bool, err error) {
	if !slices.Contains(input.Starter.OwnedCharacterCodes, input.Starter.SelectedCharacter) {
		return domain.Snapshot{}, false, fmt.Errorf("starter selected character %q is not owned", input.Starter.SelectedCharacter)
	}
	if input.BotStarterColor != "" && (!input.IsBot || input.BotSlot < 1) {
		return domain.Snapshot{}, false, fmt.Errorf("starter color requires a named bot slot")
	}

	// ON CONFLICT keeps a concurrent canonical-nickname collision from
	// aborting the caller's transaction. PostgreSQL waits for the competing
	// transaction as needed; a following statement then sees its committed row.
	var insertedID string
	err = tx.QueryRow(ctx, `INSERT INTO profiles (
		id, nickname_display, nickname_key, selected_character_code,
		experience, level, version, created_at, updated_at, is_bot, bot_slot
	) VALUES ($1,$2,$3,$4,$5,$6,1,$7,$7,$8,NULLIF($9,0))
	ON CONFLICT (nickname_key) DO NOTHING
	RETURNING id`,
		input.ProfileID, input.Nickname.Display, input.Nickname.Key,
		input.Starter.SelectedCharacter, input.Starter.Experience,
		input.Starter.Level, input.Now, input.IsBot, input.BotSlot,
	).Scan(&insertedID)
	if err != nil && err != pgx.ErrNoRows {
		return domain.Snapshot{}, false, fmt.Errorf("insert profile: %w", err)
	}
	if err == nil {
		created = true
		if err := insertStarter(ctx, tx, input, operationID); err != nil {
			return domain.Snapshot{}, false, err
		}
	}

	// This is deliberately a one-statement materialization. In particular it
	// gives the existing-profile path one committed state under READ COMMITTED.
	snapshot, err = s.readSnapshot(ctx, tx, input.Nickname.Key, true)
	if err != nil {
		return domain.Snapshot{}, false, err
	}
	return snapshot, created, nil
}

// Read returns the durable profile state using the caller's transaction. A
// caller that needs one cross-table snapshot while writers may commit must use
// a REPEATABLE READ (or stronger) transaction; Store never changes isolation
// or owns the transaction lifecycle. A missing profile returns pgx.ErrNoRows.
func (s *Store) Read(ctx context.Context, tx pgx.Tx, profileID string) (domain.Snapshot, error) {
	return s.readSnapshot(ctx, tx, profileID, false)
}

func insertStarter(ctx context.Context, tx pgx.Tx, input domain.CreateInput, operationID string) error {
	for _, code := range input.Starter.OwnedCharacterCodes {
		color := "default"
		if code == input.Starter.SelectedCharacter && input.BotStarterColor != "" {
			color = input.BotStarterColor
		}
		if _, err := tx.Exec(ctx, `INSERT INTO profile_characters
			(profile_id, character_code, acquired_operation_id, acquired_at, color_code)
			VALUES ($1,$2,$3,$4,$5)`, input.ProfileID, code, operationID, input.Now, color); err != nil {
			return fmt.Errorf("insert starter character %q: %w", code, err)
		}
	}
	for _, wallet := range []struct {
		currency string
		balance  int
	}{
		{currency: "gold", balance: input.Starter.Gold},
		{currency: "crystal", balance: input.Starter.Crystals},
	} {
		if _, err := tx.Exec(ctx, `INSERT INTO wallets (profile_id, currency, balance)
			VALUES ($1,$2,$3)`, input.ProfileID, wallet.currency, wallet.balance); err != nil {
			return fmt.Errorf("insert starter %s wallet: %w", wallet.currency, err)
		}
	}
	if input.Starter.Premium > 0 {
		if _, err := tx.Exec(ctx, `INSERT INTO wallets(profile_id,currency,balance) VALUES($1,'premium',$2)`, input.ProfileID, input.Starter.Premium); err != nil {
			return fmt.Errorf("insert legacy premium wallet: %w", err)
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO profile_energy
		(profile_id, units, reserved_units, regen_anchor_at) VALUES ($1,$2,0,NULL)`,
		input.ProfileID, input.Starter.Energy); err != nil {
		return fmt.Errorf("insert starter energy: %w", err)
	}
	return nil
}

func (s *Store) readSnapshot(ctx context.Context, tx pgx.Tx, value string, byNickname bool) (domain.Snapshot, error) {
	var snapshot domain.Snapshot
	var itemCodes []string
	var itemUses []int64
	var colorCodes []string
	where := "p.id=$1"
	if byNickname {
		where = "p.nickname_key=$1"
	}
	err := tx.QueryRow(ctx, `SELECT
		p.id, p.nickname_display, p.nickname_key, p.selected_character_code,
		p.experience, p.level, p.version, p.created_at, p.updated_at, p.is_bot, p.bot_slot,
		p.quick_matches_completed,p.quick_match_crystal_awarded,p.controls_intro_ack,
 COALESCE(p.selected_item_code,''),p.shop_intro_state,p.shop_offer_state,
		(SELECT balance FROM wallets WHERE profile_id=p.id AND currency='gold'),
		(SELECT balance FROM wallets WHERE profile_id=p.id AND currency='crystal'),
		COALESCE((SELECT balance FROM wallets WHERE profile_id=p.id AND currency='premium'),0),
		e.units, e.reserved_units, e.regen_anchor_at,
		ARRAY(SELECT character_code FROM profile_characters WHERE profile_id=p.id ORDER BY character_code),
		ARRAY(SELECT color_code FROM profile_characters WHERE profile_id=p.id ORDER BY character_code),
		ARRAY(SELECT item_code FROM profile_items WHERE profile_id=p.id ORDER BY item_code),
		ARRAY(SELECT owned_uses::bigint FROM profile_items WHERE profile_id=p.id ORDER BY item_code)
		FROM profiles AS p
		JOIN profile_energy AS e ON e.profile_id=p.id
		WHERE `+where, value).Scan(
		&snapshot.ID, &snapshot.Nickname.Display, &snapshot.Nickname.Key,
		&snapshot.SelectedCharacterCode, &snapshot.Experience, &snapshot.Level,
		&snapshot.Version, &snapshot.CreatedAt, &snapshot.UpdatedAt, &snapshot.IsBot, &snapshot.BotSlot,
		&snapshot.QuickMatchesCompleted, &snapshot.QuickMatchCrystalAwarded, &snapshot.ControlsIntroAck,
		&snapshot.SelectedItemCode, &snapshot.ShopIntroState, &snapshot.ShopOfferState,
		&snapshot.Wallets.Gold, &snapshot.Wallets.Crystal, &snapshot.Wallets.Premium,
		&snapshot.Energy.Units, &snapshot.Energy.ReservedUses, &snapshot.Energy.RegenAnchorAt,
		&snapshot.OwnedCharacters, &colorCodes, &itemCodes, &itemUses,
	)
	if err != nil {
		return domain.Snapshot{}, err
	}
	if len(itemCodes) != len(itemUses) {
		return domain.Snapshot{}, fmt.Errorf("profile item codes and uses have different lengths")
	}
	if len(snapshot.OwnedCharacters) != len(colorCodes) {
		return domain.Snapshot{}, fmt.Errorf("profile character codes and colors have different lengths")
	}
	snapshot.CharacterColors = make([]domain.CharacterColor, len(colorCodes))
	for index := range colorCodes {
		snapshot.CharacterColors[index] = domain.CharacterColor{CharacterCode: snapshot.OwnedCharacters[index], ColorCode: colorCodes[index]}
	}
	snapshot.OwnedItems = make([]domain.OwnedItem, len(itemCodes))
	for index := range itemCodes {
		snapshot.OwnedItems[index] = domain.OwnedItem{Code: itemCodes[index], OwnedUses: itemUses[index]}
	}
	SnapshotReadBoundaryForTesting(tx)
	return snapshot, nil
}
