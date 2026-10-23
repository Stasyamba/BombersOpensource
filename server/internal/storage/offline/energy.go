package offline

import (
	"context"
	"encoding/hex"
	"errors"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/identity/nickname"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func canonical(name string) string   { n, _ := nickname.Normalize(name); return n.Key }
func mustDigest(value string) []byte { b, _ := hex.DecodeString(value); return b }

func convertEnergy(ctx context.Context, tx pgx.Tx, at time.Time, old, next int, revision int64) error {
	var invalid bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM profile_energy WHERE regen_anchor_at>$1)", at).Scan(&invalid); err != nil {
		return err
	}
	if invalid {
		return errors.New("future energy anchor")
	}
	id := uuid.NewString()
	hash := energyHash(revision-1, next)
	if _, err := tx.Exec(ctx, `INSERT INTO operations(id,operation_key,kind,request_hash,result,created_at)
 VALUES($1,$2,'energy.policy_cutover',$3,jsonb_build_object('interval_seconds',$4::int,'revision',$5::bigint),$6)`, id, energyKey(revision), hash[:], next, revision, at); err != nil {
		return err
	}
	// Numeric microseconds avoid float and duration overflow. The residual is
	// strictly below old*1e6, so its final bigint cast is bounded by180*1e6.
	if _, err := tx.Exec(ctx, `CREATE TEMP TABLE energy_policy_plan ON COMMIT DROP AS
 WITH elapsed AS (
 SELECT profile_id,units,regen_anchor_at,
 floor(extract(epoch FROM ($1::timestamptz-regen_anchor_at))*1000000) AS us
 FROM profile_energy), planned AS (
 SELECT *,CASE WHEN units>=40 THEN units ELSE least(40::numeric,units+floor(us/($2::bigint*1000000)))::bigint END AS new_units FROM elapsed)
 SELECT profile_id,units AS old_units,new_units,
 CASE WHEN new_units>=40 THEN NULL ELSE $1::timestamptz-
 (floor(mod(us,$2::bigint*1000000)*$3::bigint/$2::bigint)::bigint*interval '1 microsecond') END AS new_anchor
 FROM planned`, at, old, next); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE profile_energy e SET units=p.new_units,regen_anchor_at=p.new_anchor FROM energy_policy_plan p WHERE e.profile_id=p.profile_id`); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE profiles p SET version=version+1,updated_at=$1 FROM energy_policy_plan e WHERE p.id=e.profile_id`, at); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO energy_entries(operation_id,profile_id,units_delta,reserved_delta,units_after,reserved_after,reason,created_at)
 SELECT $1,profile_id,new_units-old_units,0,new_units,0,'energy.policy_cutover',$2 FROM energy_policy_plan`, id, at); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO outbox_events(id,operation_id,profile_id,profile_version,type,payload,created_at,attempts)
 SELECT gen_random_uuid(),$1,p.id,p.version,'energy.policy_cutover',jsonb_build_object('interval_seconds',$2::int),$3,0 FROM profiles p JOIN energy_policy_plan e ON e.profile_id=p.id`, id, next, at); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "UPDATE energy_policy SET interval_seconds=$1,revision=$2,changed_at=$3 WHERE id=1", next, revision, at); err != nil {
		return err
	}
	return nil
}
