package profile

import (
	"context"
	"errors"

	domain "github.com/Stasyamba/BombersOpensource/server/internal/profile"
)

// QuickCandidates reads the same selection fields and ordinary competitive
// record as Read+CompetitiveRecord, in one bounded statement/snapshot. Caller
// order is preserved, including the existing early-close-match tie policy.
func (r *Reader) QuickCandidates(ctx context.Context, ids []string) ([]domain.QuickCandidate, error) {
	if len(ids) > 512 {
		return nil, errors.New("quick candidate set exceeds limit")
	}
	if len(ids) == 0 {
		return nil, nil
	}
	lease, err := r.pool.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer lease.Release()
	rows, err := lease.Query(ctx, `SELECT p.id,p.is_bot,p.level,p.selected_character_code,
 e.units,e.reserved_units,e.regen_anchor_at,
 ARRAY(SELECT item_code FROM profile_items WHERE profile_id=p.id ORDER BY item_code),
 ARRAY(SELECT owned_uses::bigint FROM profile_items WHERE profile_id=p.id ORDER BY item_code),
 (SELECT COUNT(*)::integer FROM match_participants mp JOIN matches m ON m.id=mp.match_id
  WHERE mp.profile_id=p.id AND m.state='finished' AND mp.state='done' AND mp.outcome='ordinary'),
 (SELECT COUNT(*)::integer FROM match_participants mp JOIN matches m ON m.id=mp.match_id
  WHERE mp.profile_id=p.id AND m.state='finished' AND mp.state='done' AND mp.outcome='ordinary'
    AND mp.place_from=1 AND mp.place_to=1)
 FROM unnest($1::uuid[]) WITH ORDINALITY AS wanted(id,ordinal)
 JOIN profiles p ON p.id=wanted.id JOIN profile_energy e ON e.profile_id=p.id
 ORDER BY wanted.ordinal`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.QuickCandidate, 0, len(ids))
	for rows.Next() {
		var candidate domain.QuickCandidate
		var codes []string
		var uses []int64
		p := &candidate.Profile
		if err := rows.Scan(&p.ID, &p.IsBot, &p.Level, &p.SelectedCharacterCode,
			&p.Energy.Units, &p.Energy.ReservedUses, &p.Energy.RegenAnchorAt,
			&codes, &uses, &candidate.Played, &candidate.Wins); err != nil {
			return nil, err
		}
		if len(codes) != len(uses) {
			return nil, errors.New("quick candidate item projection mismatch")
		}
		for index, code := range codes {
			p.OwnedItems = append(p.OwnedItems, domain.OwnedItem{Code: code, OwnedUses: uses[index]})
		}
		out = append(out, candidate)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) != len(ids) {
		return nil, errors.New("quick candidate profile is missing")
	}
	return out, nil
}
