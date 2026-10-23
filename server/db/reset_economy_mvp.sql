-- Explicit, one-shot OFFLINE cutover after migration 00009. Stop the playable
-- server and bot process first. Do not put this file in goose migrations.
-- The transaction takes the same ownership advisory key as the server. A
-- still-live owner makes the reset fail before it changes any profile.
BEGIN;
DO $$ DECLARE held boolean; BEGIN
    SELECT pg_try_advisory_xact_lock(614784903) INTO held;
    IF NOT held THEN RAISE EXCEPTION 'economy reset requires stopped game owner'; END IF;
END $$;
LOCK TABLE runtime_control IN ACCESS EXCLUSIVE MODE;
DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM matches WHERE state IN ('preparing','running')) THEN
        RAISE EXCEPTION 'economy reset requires no open matches';
    END IF;
    IF EXISTS (SELECT 1 FROM energy_reservations WHERE state='reserved') THEN
        RAISE EXCEPTION 'economy reset requires no reserved energy';
    END IF;
    IF EXISTS (SELECT 1 FROM economy_resets WHERE id='mvp-2026-09-24') THEN
        RAISE EXCEPTION 'economy reset already applied';
    END IF;
END $$;

-- Fence any stale in-flight request from the stopped generation and permit
-- the same nickname to log in again after the next server generation starts.
UPDATE runtime_control SET generation=generation+1,state='draining' WHERE id=1;
UPDATE sessions SET ended_at=now(),end_reason='server_restart' WHERE ended_at IS NULL;

INSERT INTO economy_resets(id,applied_at) VALUES ('mvp-2026-09-24', now());
INSERT INTO operations(id,operation_key,kind,request_hash,result,created_at)
VALUES (gen_random_uuid(),'economy:reset:mvp-2026-09-24','economy.reset',
        decode(repeat('00',32),'hex'),'{}'::jsonb,now());
INSERT INTO level_awards_before_economy_reset
    (profile_id,level,operation_id,awarded_at,archived_at)
SELECT profile_id,level,operation_id,awarded_at,now() FROM level_awards;
DELETE FROM level_awards;

UPDATE profiles SET experience=0,level=1,selected_character_code='joe',
    quick_matches_completed=0,quick_match_crystal_awarded=false,
    version=version+1,updated_at=now();
DELETE FROM profile_items;
DELETE FROM profile_characters WHERE character_code NOT IN ('joe','r2-d3');
INSERT INTO profile_characters(profile_id,character_code,acquired_operation_id,acquired_at)
SELECT p.id,c.code,o.id,now()
FROM profiles AS p
CROSS JOIN (VALUES ('joe'),('r2-d3')) AS c(code)
CROSS JOIN operations AS o
WHERE o.operation_key='economy:reset:mvp-2026-09-24'
ON CONFLICT(profile_id,character_code) DO NOTHING;
UPDATE profile_characters SET color_code='default';
UPDATE wallets SET balance=0 WHERE currency IN ('gold','crystal','premium');
INSERT INTO wallets(profile_id,currency,balance)
SELECT p.id,c.currency,0 FROM profiles AS p CROSS JOIN (VALUES ('gold'),('crystal')) AS c(currency)
ON CONFLICT(profile_id,currency) DO NOTHING;
UPDATE profile_energy SET units=40,reserved_units=0,regen_anchor_at=NULL;
UPDATE outbox_events SET delivered_at=now() WHERE delivered_at IS NULL;
COMMIT;
