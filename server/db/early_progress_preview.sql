-- Read-only estimate before activate_early_progress.sql. Run against the same
-- stopped database; energy delta can advance if a 600-second boundary passes
-- between preview and activation, but before_fingerprint must remain stable.
BEGIN READ ONLY;
WITH clock AS (SELECT clock_timestamp() AS at), profiles_now AS (
    SELECT p.id,p.experience,p.level,w.balance AS gold,e.units,e.regen_anchor_at AS anchor,c.at,
           GREATEST(p.level,COALESCE((SELECT max(n) FROM (VALUES
               (1,0),(2,30),(3,60),(4,120),(5,500),(6,800),(7,1200),
               (8,1700),(9,2300),(10,3000)) AS levels(n,xp) WHERE p.experience>=xp),1)) AS target_level
    FROM profiles p JOIN wallets w ON w.profile_id=p.id AND w.currency='gold'
    JOIN profile_energy e ON e.profile_id=p.id CROSS JOIN clock c
), changes AS (
    SELECT *,CASE WHEN target_level>level THEN greatest(units,40)
                  WHEN units<40 THEN least(40,units+floor(extract(epoch FROM (at-anchor))/600)::bigint)
                  ELSE units END AS estimated_units
    FROM profiles_now
)
SELECT jsonb_build_object(
    'profile_count',count(*),
    'promoted_profiles',count(*) FILTER (WHERE target_level>level),
    'new_level_awards',coalesce(sum(target_level-level),0),
    'gold_delta',coalesce(sum(25*(target_level-level)),0),
    'estimated_energy_delta',coalesce(sum(estimated_units-units),0),
    'before_fingerprint',md5(coalesce(string_agg(format('%s|%s|%s|%s|%s|%s',id,experience,level,gold,units,
        coalesce(extract(epoch FROM anchor)::text,'null')), E'\n' ORDER BY id),'')),
    'running_matches',(SELECT count(*) FROM matches WHERE state='running'),
    'active_preparations',(SELECT count(*) FROM matches m JOIN match_participants mp ON mp.match_id=m.id
        WHERE m.state='preparing' AND mp.state IN ('waiting','ready','playing','dead')),
    'reserved_energy_profiles',(SELECT count(*) FROM profile_energy WHERE reserved_units<>0),
    'active_bot_assignments',(SELECT count(*) FROM bot_assignments WHERE status IN ('issued','accepted','admitted','playing','postmatch')),
    'already_activated',(SELECT EXISTS(SELECT 1 FROM economy_cutovers WHERE id='content-05'))
) AS preview FROM changes;
COMMIT;
