-- Explicit one-shot OFFLINE content-05 activation after goose migration 00011.
-- Stop app and bots. Run only on the intended database with psql -v ON_ERROR_STOP=1.
-- The final JSON reports legitimate level/gold/energy changes and fingerprints.
-- Do not run this on a fresh DB: migration 00011 already marks it active.
BEGIN;
SET LOCAL lock_timeout = '5s';
SET LOCAL statement_timeout = '60s';

DO $$ DECLARE held boolean; BEGIN
    SELECT pg_try_advisory_xact_lock(614784903) INTO held;
    IF NOT held THEN RAISE EXCEPTION 'early progress cutover requires stopped game owner'; END IF;
END $$;
LOCK TABLE runtime_control IN ACCESS EXCLUSIVE MODE;
DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM economy_cutovers WHERE id='content-05') OR
       EXISTS (SELECT 1 FROM operations WHERE operation_key='economy:activate:content-05') THEN
        RAISE EXCEPTION 'content-05 cutover already applied';
    END IF;
    IF EXISTS (SELECT 1 FROM matches WHERE state='running') OR
       EXISTS (SELECT 1 FROM matches m JOIN match_participants mp ON mp.match_id=m.id
               WHERE m.state='preparing' AND mp.state IN ('waiting','ready','playing','dead')) THEN
        RAISE EXCEPTION 'cutover requires no running match or active preparation';
    END IF;
    IF EXISTS (SELECT 1 FROM profile_energy WHERE reserved_units<>0) OR
       EXISTS (SELECT 1 FROM energy_reservations WHERE state='reserved') THEN
        RAISE EXCEPTION 'cutover requires no reserved energy';
    END IF;
    IF EXISTS (SELECT 1 FROM bot_assignments WHERE status IN ('issued','accepted','admitted','playing','postmatch')) THEN
        RAISE EXCEPTION 'cutover requires no active bot assignment';
    END IF;
    IF EXISTS (SELECT 1 FROM profiles p LEFT JOIN profile_energy e ON e.profile_id=p.id
               LEFT JOIN wallets w ON w.profile_id=p.id AND w.currency='gold'
               WHERE e.profile_id IS NULL OR w.profile_id IS NULL) THEN
        RAISE EXCEPTION 'cutover requires complete profile energy and gold wallet rows';
    END IF;
    IF EXISTS (SELECT 1 FROM level_awards a JOIN profiles p ON p.id=a.profile_id WHERE a.level>p.level) THEN
        RAISE EXCEPTION 'active level award exceeds stored level';
    END IF;
END $$;

CREATE TEMP TABLE early_progress_clock ON COMMIT DROP AS
SELECT clock_timestamp() AS at;

CREATE TEMP TABLE early_progress_plan ON COMMIT DROP AS
WITH base AS (
    SELECT p.id, p.experience, p.level AS old_level, p.version AS old_version,
           w.balance AS old_gold, e.units AS old_units, e.regen_anchor_at AS old_anchor,
           c.at,
           GREATEST(p.level, COALESCE((SELECT max(level_number) FROM (VALUES
               (1,0),(2,30),(3,60),(4,120),(5,500),(6,800),(7,1200),
               (8,1700),(9,2300),(10,3000)) AS levels(level_number,required_xp)
               WHERE p.experience>=required_xp),1)) AS target_level
    FROM profiles p
    JOIN wallets w ON w.profile_id=p.id AND w.currency='gold'
    JOIN profile_energy e ON e.profile_id=p.id
    CROSS JOIN early_progress_clock c
), old_rate AS (
    SELECT b.*,
           CASE WHEN old_units<40 THEN floor(extract(epoch FROM (at-old_anchor))/600)::bigint ELSE 0 END AS earned_old_units,
           CASE WHEN old_units<40 THEN mod(floor(extract(epoch FROM (at-old_anchor))*1000000),600000000) ELSE 0 END AS old_remainder_us
    FROM base b
), materialized AS (
    SELECT old_rate.*,
           CASE WHEN old_units<40 THEN least(40,old_units+earned_old_units) ELSE old_units END AS materialized_units,
           25::bigint*(target_level-old_level) AS award_gold
    FROM old_rate
)
SELECT m.*,
       CASE WHEN target_level>old_level AND materialized_units<40 THEN 40 ELSE materialized_units END AS new_units,
       CASE WHEN target_level>old_level OR materialized_units>=40 THEN NULL::timestamptz
            ELSE at - (floor(old_remainder_us/10)::bigint * interval '1 microsecond') END AS new_anchor,
       old_gold::numeric+award_gold::numeric AS new_gold_numeric
FROM materialized m;

DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM early_progress_plan WHERE old_anchor>at OR earned_old_units<0 OR
               new_gold_numeric>9223372036854775807 OR new_units<0 OR target_level<old_level) THEN
        RAISE EXCEPTION 'cutover arithmetic or stored anchor is invalid';
    END IF;
    IF EXISTS (SELECT 1 FROM early_progress_plan p JOIN level_awards a ON a.profile_id=p.id
               WHERE a.level>p.old_level AND a.level<=p.target_level) THEN
        RAISE EXCEPTION 'newly crossed level already has an active award';
    END IF;
END $$;

CREATE TEMP TABLE early_progress_before ON COMMIT DROP AS
SELECT count(*) AS profiles,
       count(*) FILTER (WHERE target_level>old_level) AS promoted_profiles,
       coalesce(sum(target_level-old_level),0) AS new_level_awards,
       coalesce(sum(award_gold),0) AS awarded_gold,
       coalesce(sum(new_units-old_units),0) AS energy_delta,
       md5(coalesce(string_agg(format('%s|%s|%s|%s|%s|%s',id,experience,old_level,old_gold,old_units,
           coalesce(extract(epoch FROM old_anchor)::text,'null')), E'\n' ORDER BY id),'')) AS fingerprint
FROM early_progress_plan;

UPDATE runtime_control SET generation=generation+1,state='draining' WHERE id=1;
UPDATE sessions SET ended_at=(SELECT at FROM early_progress_clock),end_reason='server_restart' WHERE ended_at IS NULL;

INSERT INTO operations(id,operation_key,kind,request_hash,result,created_at)
SELECT gen_random_uuid(),'economy:activate:content-05','economy.cutover',
       -- SHA256 of the exact accepted cutover policy string:
       -- content-05|xp=0,30,60,120,500,800,1200,1700,2300,3000|old-energy=600|new-energy=60|level-gold=25|floor=40|cutover-v1
       decode('545b40fbf3242af374d250c6dccbeeace694cebb128a1b49fdb13d3d2387bc79','hex'),
       '{}'::jsonb,at FROM early_progress_clock;

INSERT INTO level_awards(profile_id,level,operation_id,awarded_at)
SELECT p.id,levels.level_number,o.id,p.at
FROM early_progress_plan p
JOIN (VALUES (2),(3),(4),(5),(6),(7),(8),(9),(10)) AS levels(level_number)
  ON levels.level_number>p.old_level AND levels.level_number<=p.target_level
CROSS JOIN operations o
WHERE o.operation_key='economy:activate:content-05';

UPDATE profiles p SET level=plan.target_level,version=p.version+1,updated_at=plan.at
FROM early_progress_plan plan WHERE p.id=plan.id;

UPDATE wallets w SET balance=plan.new_gold_numeric::bigint
FROM early_progress_plan plan WHERE w.profile_id=plan.id AND w.currency='gold' AND plan.award_gold>0;
INSERT INTO wallet_entries(operation_id,profile_id,currency,delta,balance_after,reason,created_at)
SELECT o.id,p.id,'gold',p.award_gold,p.new_gold_numeric::bigint,'progression.level_award.cutover',p.at
FROM early_progress_plan p CROSS JOIN operations o
WHERE o.operation_key='economy:activate:content-05' AND p.award_gold>0;

UPDATE profile_energy e SET units=p.new_units,reserved_units=0,regen_anchor_at=p.new_anchor
FROM early_progress_plan p WHERE e.profile_id=p.id;
INSERT INTO energy_entries(operation_id,profile_id,units_delta,reserved_delta,units_after,reserved_after,reason,created_at)
SELECT o.id,p.id,p.new_units-p.old_units,0,p.new_units,0,'energy.early_progress_cutover',p.at
FROM early_progress_plan p CROSS JOIN operations o
WHERE o.operation_key='economy:activate:content-05';

CREATE TEMP TABLE early_progress_after ON COMMIT DROP AS
SELECT md5(coalesce(string_agg(format('%s|%s|%s|%s|%s|%s',p.id,p.experience,p.level,w.balance,e.units,
           coalesce(extract(epoch FROM e.regen_anchor_at)::text,'null')), E'\n' ORDER BY p.id),'')) AS fingerprint
FROM profiles p JOIN wallets w ON w.profile_id=p.id AND w.currency='gold'
JOIN profile_energy e ON e.profile_id=p.id;

DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM early_progress_plan plan
               JOIN profiles p ON p.id=plan.id
               JOIN wallets w ON w.profile_id=plan.id AND w.currency='gold'
               JOIN profile_energy e ON e.profile_id=plan.id
               WHERE p.level<>plan.target_level OR p.experience<>plan.experience OR
                     p.version<>plan.old_version+1 OR w.balance<>plan.new_gold_numeric::bigint OR
                     e.units<>plan.new_units OR e.reserved_units<>0 OR
                     e.regen_anchor_at IS DISTINCT FROM plan.new_anchor) THEN
        RAISE EXCEPTION 'cutover actual profile state differs from planned state';
    END IF;
END $$;

CREATE TEMP TABLE early_progress_proofs ON COMMIT DROP AS
SELECT coalesce(jsonb_agg(jsonb_build_object(
    'profile_id',plan.id,'experience',plan.experience,
    'old_level',plan.old_level,'new_level',p.level,
    'old_gold',plan.old_gold,'new_gold',w.balance,
    'old_energy',plan.old_units,'new_energy',e.units,
    'old_anchor',plan.old_anchor,'new_anchor',e.regen_anchor_at,
    'old_version',plan.old_version,'new_version',p.version,
    'gold_delta',plan.award_gold,'energy_delta',e.units-plan.old_units
) ORDER BY plan.id),'[]'::jsonb) AS rows
FROM early_progress_plan plan JOIN profiles p ON p.id=plan.id
JOIN wallets w ON w.profile_id=plan.id AND w.currency='gold'
JOIN profile_energy e ON e.profile_id=plan.id;

INSERT INTO economy_cutovers(id,applied_at,summary)
SELECT 'content-05',c.at,jsonb_build_object(
    'fresh',false,'profile_count',b.profiles,'promoted_profiles',b.promoted_profiles,
    'new_level_awards',b.new_level_awards,'gold_delta',b.awarded_gold,
    'energy_delta',b.energy_delta,'profile_proofs',proof.rows,
    'policy_sha256','545b40fbf3242af374d250c6dccbeeace694cebb128a1b49fdb13d3d2387bc79',
    'before_fingerprint',b.fingerprint,
    'after_fingerprint',a.fingerprint,'old_regen_seconds',600,'new_regen_seconds',60)
FROM early_progress_clock c CROSS JOIN early_progress_before b CROSS JOIN early_progress_after a
CROSS JOIN early_progress_proofs proof;
UPDATE operations SET result=(SELECT summary FROM economy_cutovers WHERE id='content-05')
WHERE operation_key='economy:activate:content-05';

COMMIT;
SELECT summary FROM economy_cutovers WHERE id='content-05';
