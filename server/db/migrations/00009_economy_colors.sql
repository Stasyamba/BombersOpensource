-- +goose Up
ALTER TABLE catalog_entities DROP CONSTRAINT catalog_entities_kind_check;
ALTER TABLE catalog_entities ADD CONSTRAINT catalog_entities_kind_check
    CHECK (kind IN ('character', 'item', 'map', 'location', 'offer', 'color'));
INSERT INTO catalog_entities(code,kind) VALUES
    ('default','color'),('scarlet','color'),('azure','color'),('violet','color')
ON CONFLICT DO NOTHING;

ALTER TABLE profile_characters ADD COLUMN color_code text NOT NULL DEFAULT 'default'
    REFERENCES catalog_entities(code);
ALTER TABLE profiles ADD COLUMN quick_matches_completed bigint NOT NULL DEFAULT 0
    CHECK (quick_matches_completed >= 0);
ALTER TABLE profiles ADD COLUMN quick_match_crystal_awarded boolean NOT NULL DEFAULT false;

ALTER TABLE match_participants ADD COLUMN alive_combat_us bigint NOT NULL DEFAULT 0
    CHECK (alive_combat_us >= 0);
ALTER TABLE match_participants ADD COLUMN gold_survival bigint NOT NULL DEFAULT 0
    CHECK (gold_survival >= 0);
ALTER TABLE match_participants ADD COLUMN milestone_crystals smallint NOT NULL DEFAULT 0
    CHECK (milestone_crystals IN (0,1));

-- One terminal operation may award both level gold and survival gold.
ALTER TABLE wallet_entries DROP CONSTRAINT wallet_entries_pkey;
ALTER TABLE wallet_entries ADD PRIMARY KEY (operation_id, profile_id, currency, reason);

-- The explicit one-shot reset archives previously earned levels so the same
-- level can be earned again while old match results retain their audit rows.
CREATE TABLE level_awards_before_economy_reset (
    profile_id uuid NOT NULL REFERENCES profiles(id),
    level smallint NOT NULL,
    operation_id uuid NOT NULL REFERENCES operations(id),
    awarded_at timestamptz NOT NULL,
    archived_at timestamptz NOT NULL,
    PRIMARY KEY (profile_id, level)
);
CREATE TABLE economy_resets (
    id text PRIMARY KEY,
    applied_at timestamptz NOT NULL
);

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM economy_resets) OR
       EXISTS (SELECT 1 FROM wallet_entries GROUP BY operation_id,profile_id,currency HAVING count(*) > 1) OR
       EXISTS (SELECT 1 FROM match_participants WHERE gold_survival <> 0 OR milestone_crystals <> 0) THEN
        RAISE EXCEPTION 'economy downgrade would discard reset or award history';
    END IF;
END $$;
-- +goose StatementEnd
DROP TABLE economy_resets;
DROP TABLE level_awards_before_economy_reset;
ALTER TABLE wallet_entries DROP CONSTRAINT wallet_entries_pkey;
ALTER TABLE wallet_entries ADD PRIMARY KEY (operation_id, profile_id, currency);
ALTER TABLE match_participants DROP COLUMN gold_survival;
ALTER TABLE match_participants DROP COLUMN milestone_crystals;
ALTER TABLE match_participants DROP COLUMN alive_combat_us;
ALTER TABLE profiles DROP COLUMN quick_match_crystal_awarded;
ALTER TABLE profiles DROP COLUMN quick_matches_completed;
ALTER TABLE profile_characters DROP COLUMN color_code;
DELETE FROM catalog_entities WHERE kind='color';
ALTER TABLE catalog_entities DROP CONSTRAINT catalog_entities_kind_check;
ALTER TABLE catalog_entities ADD CONSTRAINT catalog_entities_kind_check
    CHECK (kind IN ('character', 'item', 'map', 'location', 'offer'));
