package result

import (
	"context"
	"errors"
	"fmt"
	"time"

	storagepool "github.com/Stasyamba/BombersOpensource/server/internal/storage/pool"
	"github.com/jackc/pgx/v5"
)

type Reader struct{ pool *storagepool.Pool }

func NewReader(pool *storagepool.Pool) *Reader { return &Reader{pool: pool} }

// Snapshot retains the original top-level fields while adding the durable
// match table needed by the results screen. A zero legacy place and empty
// legacy outcome mean that a canceled match has no rank or winner.
type Snapshot struct {
	MatchID               string
	State                 string
	Outcome               string
	PlaceFrom             int
	PlaceTo               int
	XP                    int64
	Gold                  int64
	GoldLoot              int64
	GoldSurvival          int64
	SurvivalCarryUSBefore int64
	SurvivalCarryUSAfter  int64
	GoldTotal             int64
	AliveCombatUS         int64
	MilestoneCrystals     int16
	EntryEnergy           int
	EnergyRefunded        *int64
	EndedAt               string
	ArenaCode             *string
	Participants          []ReadParticipant
	LevelAwards           []ReadLevelAward
}
type ReadParticipant struct {
	BotType               string
	Nickname              string
	CharacterCode         *string
	ColorCode             string
	Own                   bool
	Outcome               *string
	PlaceFrom             *int
	PlaceTo               *int
	XP                    int64
	Gold                  int64
	GoldLoot              int64
	GoldSurvival          int64
	SurvivalCarryUSBefore int64
	SurvivalCarryUSAfter  int64
	GoldTotal             int64
	AliveCombatUS         int64
	MilestoneCrystals     int16
	Resources             []ReadResource
}
type ReadResource struct {
	Kind   string
	Amount int64
}
type ReadLevelAward struct {
	Level         int
	Gold          *int64
	MinimumEnergy *int64
}

// lastResult reads only the authenticated profile's most recent terminal
// participation. It runs in the HTTP request, never in the world owner. The
// whole projection is one read-only repeatable-read snapshot, so a result
// table cannot combine one match with loot or awards from another one.
func (r *Reader) Read(ctx context.Context, profileID string) (*Snapshot, error) {
	return r.ReadMatch(ctx, profileID, "")
}

func (r *Reader) ReadMatch(ctx context.Context, profileID, matchID string) (*Snapshot, error) {
	lease, err := r.pool.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer lease.Release()
	tx, err := lease.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	value, err := readResult(ctx, tx, profileID, matchID)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return value, nil
}

func readLastResult(ctx context.Context, tx pgx.Tx, profileID string) (*Snapshot, error) {
	return readResult(ctx, tx, profileID, "")
}

func readResult(ctx context.Context, tx pgx.Tx, profileID, matchID string) (*Snapshot, error) {
	var result Snapshot
	var endedAt time.Time
	err := tx.QueryRow(ctx, `
SELECT m.id, m.state,
       CASE WHEN m.state='finished' THEN COALESCE(mp.outcome,'') ELSE '' END,
       CASE WHEN m.state='finished' THEN COALESCE(mp.place_from,0) ELSE 0 END,
       CASE WHEN m.state='finished' THEN COALESCE(mp.place_to,0) ELSE 0 END,
       mp.awarded_xp, mp.entry_energy,
       (SELECT ee.units_delta FROM energy_entries AS ee
        WHERE ee.operation_id=m.terminal_operation_id
          AND ee.profile_id=mp.profile_id
          AND ee.reason='energy.refunded'),
       m.ended_at, m.map_code
FROM matches AS m
JOIN match_participants AS mp ON mp.match_id=m.id
WHERE mp.profile_id=$1
  AND ($2::text='' OR m.id::text=$2)
  AND mp.state='done'
  AND m.state IN ('finished','canceled')
ORDER BY m.ended_at DESC, m.id DESC
LIMIT 1`, profileID, matchID).Scan(
		&result.MatchID, &result.State, &result.Outcome, &result.PlaceFrom,
		&result.PlaceTo, &result.XP, &result.EntryEnergy, &result.EnergyRefunded,
		&endedAt, &result.ArenaCode,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read own terminal match: %w", err)
	}
	result.EndedAt = endedAt.UTC().Format(time.RFC3339Nano)

	participants, err := readResultParticipants(ctx, tx, result.MatchID, profileID, result.State)
	if err != nil {
		return nil, err
	}
	result.Participants = participants
	for _, participant := range participants {
		if participant.Own {
			result.Gold = participant.Gold
			result.GoldLoot = participant.GoldLoot
			result.GoldSurvival = participant.GoldSurvival
			result.SurvivalCarryUSBefore = participant.SurvivalCarryUSBefore
			result.SurvivalCarryUSAfter = participant.SurvivalCarryUSAfter
			result.GoldTotal = participant.GoldTotal
			result.AliveCombatUS = participant.AliveCombatUS
			result.MilestoneCrystals = participant.MilestoneCrystals
			break
		}
	}
	awards, err := readMatchLevelAwards(ctx, tx, result.MatchID, profileID)
	if err != nil {
		return nil, err
	}
	result.LevelAwards = awards
	return &result, nil
}

func readResultParticipants(ctx context.Context, tx pgx.Tx, matchID, ownProfileID, matchState string) ([]ReadParticipant, error) {
	rows, err := tx.Query(ctx, `
SELECT mp.profile_id, p.nickname_display, CASE WHEN p.is_bot AND mp.loadout_snapshot->>'bot_type' IN ('basic','a','b') THEN mp.loadout_snapshot->>'bot_type' ELSE '' END,mp.character_code,
	       COALESCE(mp.loadout_snapshot->'character'->>'color_code','default'),
	       CASE WHEN $2='finished' THEN mp.outcome ELSE NULL END,
	       CASE WHEN $2='finished' THEN mp.place_from ELSE NULL END,
	       CASE WHEN $2='finished' THEN mp.place_to ELSE NULL END,
       mp.awarded_xp,mp.gold_survival,mp.alive_combat_us,mp.milestone_crystals,
       mp.survival_carry_us_before,mp.survival_carry_us_after
FROM match_participants AS mp
JOIN profiles AS p ON p.id=mp.profile_id
WHERE mp.match_id=$1 AND mp.state='done'
ORDER BY COALESCE(mp.place_from,32767), COALESCE(mp.place_to,32767), p.nickname_display COLLATE "C", mp.profile_id`, matchID, matchState)
	if err != nil {
		return nil, fmt.Errorf("read terminal participants: %w", err)
	}
	defer rows.Close()
	participants := make([]ReadParticipant, 0, 4)
	byProfile := make(map[string]int, 4)
	for rows.Next() {
		var profileID string
		var participant ReadParticipant
		if err := rows.Scan(&profileID, &participant.Nickname, &participant.BotType, &participant.CharacterCode, &participant.ColorCode, &participant.Outcome, &participant.PlaceFrom, &participant.PlaceTo, &participant.XP, &participant.GoldSurvival, &participant.AliveCombatUS, &participant.MilestoneCrystals, &participant.SurvivalCarryUSBefore, &participant.SurvivalCarryUSAfter); err != nil {
			return nil, fmt.Errorf("scan terminal participant: %w", err)
		}
		participant.Own = profileID == ownProfileID
		participant.Resources = []ReadResource{}
		byProfile[profileID] = len(participants)
		participants = append(participants, participant)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate terminal participants: %w", err)
	}

	resources, err := tx.Query(ctx, `
SELECT profile_id, kind, SUM(amount)
FROM loot_claims
WHERE match_id=$1
GROUP BY profile_id, kind
ORDER BY profile_id, kind`, matchID)
	if err != nil {
		return nil, fmt.Errorf("read terminal resources: %w", err)
	}
	defer resources.Close()
	for resources.Next() {
		var profileID string
		var resource ReadResource
		if err := resources.Scan(&profileID, &resource.Kind, &resource.Amount); err != nil {
			return nil, fmt.Errorf("scan terminal resource: %w", err)
		}
		index, present := byProfile[profileID]
		if !present {
			continue
		}
		participants[index].Resources = append(participants[index].Resources, resource)
		if resource.Kind == "resource.gold" {
			participants[index].Gold = resource.Amount
			participants[index].GoldLoot = resource.Amount
		}
	}
	if err := resources.Err(); err != nil {
		return nil, fmt.Errorf("iterate terminal resources: %w", err)
	}
	for index := range participants {
		participants[index].GoldTotal = participants[index].GoldLoot + participants[index].GoldSurvival
	}
	return participants, nil
}

func readMatchLevelAwards(ctx context.Context, tx pgx.Tx, matchID, profileID string) ([]ReadLevelAward, error) {
	rows, err := tx.Query(ctx, `
SELECT la.level,
       (catalog_level.value->>'reward_gold')::bigint,
       (catalog_level.value->>'minimum_energy')::bigint
FROM matches AS m
JOIN (SELECT profile_id,level,operation_id FROM level_awards
      UNION ALL SELECT profile_id,level,operation_id FROM level_awards_before_economy_reset) AS la
  ON la.operation_id=m.terminal_operation_id AND la.profile_id=$2
LEFT JOIN content_releases AS release ON release.id=m.content_release_id
LEFT JOIN LATERAL jsonb_array_elements(release.manifest->'levels') AS catalog_level(value)
  ON (catalog_level.value->>'number')::integer=la.level
WHERE m.id=$1
ORDER BY la.level`, matchID, profileID)
	if err != nil {
		return nil, fmt.Errorf("read terminal level awards: %w", err)
	}
	defer rows.Close()
	awards := make([]ReadLevelAward, 0)
	for rows.Next() {
		var award ReadLevelAward
		if err := rows.Scan(&award.Level, &award.Gold, &award.MinimumEnergy); err != nil {
			return nil, fmt.Errorf("scan terminal level award: %w", err)
		}
		awards = append(awards, award)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate terminal level awards: %w", err)
	}
	return awards, nil
}
