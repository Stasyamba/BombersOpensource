-- +goose Up
ALTER TABLE profiles ADD COLUMN selected_item_code text NULL REFERENCES catalog_entities(code);
ALTER TABLE profiles ADD COLUMN shop_intro_state smallint NOT NULL DEFAULT 0 CHECK (shop_intro_state BETWEEN 0 AND 2);
ALTER TABLE profiles ADD COLUMN shop_offer_state smallint NOT NULL DEFAULT 0 CHECK (shop_offer_state BETWEEN 0 AND 2);
-- Exclude technical/voluntary/canceled histories before the capped eligibility read.
CREATE INDEX match_participants_shop_completion_idx ON match_participants(profile_id,match_id)
    WHERE state='done' AND outcome IN ('ordinary','simultaneous_final_defeat');

-- +goose Down
DROP INDEX match_participants_shop_completion_idx;
ALTER TABLE profiles DROP COLUMN shop_offer_state;
ALTER TABLE profiles DROP COLUMN shop_intro_state;
ALTER TABLE profiles DROP COLUMN selected_item_code;
