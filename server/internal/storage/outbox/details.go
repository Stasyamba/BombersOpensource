package outbox

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Details are recipient-scoped durable projections used to assemble
// notification DTOs. They deliberately carry no app or transport types.
type Details struct {
	Changes map[string][]CurrencyChange
	Results map[string]Result
}

type CurrencyChange struct {
	Currency string
	Delta    int64
}

type Result struct {
	MatchID               string
	State                 string
	Outcome               string
	PlaceFrom             int
	PlaceTo               int
	XP                    int64
	Gold                  int64
	GoldSurvival          int64
	SurvivalCarryUSBefore int64
	SurvivalCarryUSAfter  int64
	MilestoneCrystals     int16
	EntryEnergy           int
	EnergyRefunded        *int64
	EndedAt               time.Time
	Resources             []Resource
	LevelAwards           []LevelAward
}

type Resource struct {
	Kind   string
	Amount int64
}

type LevelAward struct {
	Level         int
	Gold          *int64
	MinimumEnergy *int64
}

// Details reads the requested purchase and terminal-match facts from one
// repeatable-read snapshot. The caller has already validated payloads and
// deduplicated identifiers, so this method only owns recipient-scoped SQL.
func (s *Store) Details(ctx context.Context, profileID string, operationIDs, matchIDs []string) (Details, error) {
	value := Details{Changes: map[string][]CurrencyChange{}, Results: map[string]Result{}}
	if s == nil || s.pool == nil || profileID == "" {
		return Details{}, ErrInvalidInput
	}
	if len(operationIDs) == 0 && len(matchIDs) == 0 {
		return value, nil
	}
	lease, err := s.pool.Acquire(ctx)
	if err != nil {
		return Details{}, err
	}
	defer lease.Release()
	tx, err := lease.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return Details{}, fmt.Errorf("begin notification details: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if err := readNotificationChanges(ctx, tx, profileID, operationIDs, value.Changes); err != nil {
		return Details{}, err
	}
	if err := readNotificationResults(ctx, tx, profileID, matchIDs, value.Results); err != nil {
		return Details{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Details{}, fmt.Errorf("commit notification details: %w", err)
	}
	return value, nil
}

func readNotificationChanges(ctx context.Context, tx pgx.Tx, profileID string, operationIDs []string, destination map[string][]CurrencyChange) error {
	if len(operationIDs) == 0 {
		return nil
	}
	rows, err := tx.Query(ctx, `
SELECT operation_id,currency,SUM(delta)
FROM (
 SELECT operation_id,currency,delta
 FROM wallet_entries
 WHERE profile_id=$1 AND operation_id=ANY($2::uuid[])
 UNION ALL
 SELECT operation_id,'energy'::text AS currency,units_delta AS delta
 FROM energy_entries
 WHERE profile_id=$1 AND operation_id=ANY($2::uuid[])
) AS changes
GROUP BY operation_id,currency
ORDER BY operation_id,currency`, profileID, operationIDs)
	if err != nil {
		return fmt.Errorf("read own purchase entries: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var operationID string
		var change CurrencyChange
		if err := rows.Scan(&operationID, &change.Currency, &change.Delta); err != nil {
			return fmt.Errorf("scan own purchase entry: %w", err)
		}
		destination[operationID] = append(destination[operationID], change)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate own purchase entries: %w", err)
	}
	return nil
}

func readNotificationResults(ctx context.Context, tx pgx.Tx, profileID string, matchIDs []string, destination map[string]Result) error {
	if len(matchIDs) == 0 {
		return nil
	}
	rows, err := tx.Query(ctx, `
SELECT m.id,m.state,
       CASE WHEN m.state='finished' THEN COALESCE(mp.outcome,'') ELSE '' END,
       CASE WHEN m.state='finished' THEN COALESCE(mp.place_from,0) ELSE 0 END,
       CASE WHEN m.state='finished' THEN COALESCE(mp.place_to,0) ELSE 0 END,
       mp.awarded_xp,mp.entry_energy,mp.gold_survival,mp.milestone_crystals,
       mp.survival_carry_us_before,mp.survival_carry_us_after,
       (SELECT ee.units_delta FROM energy_entries AS ee
        WHERE ee.operation_id=m.terminal_operation_id AND ee.profile_id=mp.profile_id
          AND ee.reason='energy.refunded'),
       m.ended_at
FROM matches AS m
JOIN match_participants AS mp ON mp.match_id=m.id
WHERE m.id=ANY($1::uuid[]) AND mp.profile_id=$2 AND mp.state='done'
  AND m.state IN ('finished','canceled')
ORDER BY m.id`, matchIDs, profileID)
	if err != nil {
		return fmt.Errorf("read own notification results: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var result Result
		var endedAt time.Time
		if err := rows.Scan(&result.MatchID, &result.State, &result.Outcome, &result.PlaceFrom, &result.PlaceTo, &result.XP, &result.EntryEnergy, &result.GoldSurvival, &result.MilestoneCrystals, &result.SurvivalCarryUSBefore, &result.SurvivalCarryUSAfter, &result.EnergyRefunded, &endedAt); err != nil {
			return fmt.Errorf("scan own notification result: %w", err)
		}
		result.EndedAt, result.Resources, result.LevelAwards = endedAt.UTC(), []Resource{}, []LevelAward{}
		destination[result.MatchID] = result
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate own notification results: %w", err)
	}
	if err := readNotificationResources(ctx, tx, profileID, matchIDs, destination); err != nil {
		return err
	}
	return readNotificationLevelAwards(ctx, tx, profileID, matchIDs, destination)
}

func readNotificationResources(ctx context.Context, tx pgx.Tx, profileID string, matchIDs []string, destination map[string]Result) error {
	rows, err := tx.Query(ctx, `
SELECT match_id,kind,SUM(amount)
FROM loot_claims
WHERE profile_id=$1 AND match_id=ANY($2::uuid[])
GROUP BY match_id,kind
ORDER BY match_id,kind`, profileID, matchIDs)
	if err != nil {
		return fmt.Errorf("read own notification resources: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var matchID string
		var resource Resource
		if err := rows.Scan(&matchID, &resource.Kind, &resource.Amount); err != nil {
			return fmt.Errorf("scan own notification resource: %w", err)
		}
		result, found := destination[matchID]
		if !found {
			continue
		}
		result.Resources = append(result.Resources, resource)
		if resource.Kind == "resource.gold" {
			result.Gold = resource.Amount
		}
		destination[matchID] = result
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate own notification resources: %w", err)
	}
	return nil
}

func readNotificationLevelAwards(ctx context.Context, tx pgx.Tx, profileID string, matchIDs []string, destination map[string]Result) error {
	rows, err := tx.Query(ctx, `
SELECT m.id,la.level,
       (catalog_level.value->>'reward_gold')::bigint,
       (catalog_level.value->>'minimum_energy')::bigint
FROM matches AS m
JOIN (SELECT profile_id,level,operation_id FROM level_awards
      UNION ALL SELECT profile_id,level,operation_id FROM level_awards_before_economy_reset) AS la ON la.operation_id=m.terminal_operation_id AND la.profile_id=$2
LEFT JOIN content_releases AS release ON release.id=m.content_release_id
LEFT JOIN LATERAL jsonb_array_elements(release.manifest->'levels') AS catalog_level(value)
  ON (catalog_level.value->>'number')::integer=la.level
WHERE m.id=ANY($1::uuid[])
ORDER BY m.id,la.level`, matchIDs, profileID)
	if err != nil {
		return fmt.Errorf("read own notification level awards: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var matchID string
		var award LevelAward
		if err := rows.Scan(&matchID, &award.Level, &award.Gold, &award.MinimumEnergy); err != nil {
			return fmt.Errorf("scan own notification level award: %w", err)
		}
		result, found := destination[matchID]
		if !found {
			continue
		}
		result.LevelAwards = append(result.LevelAwards, award)
		destination[matchID] = result
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate own notification level awards: %w", err)
	}
	return nil
}
