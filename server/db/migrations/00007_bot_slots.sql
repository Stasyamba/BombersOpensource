-- +goose Up
ALTER TABLE profiles ADD COLUMN bot_slot integer NULL;
ALTER TABLE profiles ADD CONSTRAINT profiles_bot_slot_check CHECK (bot_slot IS NULL OR (is_bot AND bot_slot BETWEEN 1 AND 128));
CREATE UNIQUE INDEX profiles_bot_slot_unique_idx ON profiles(bot_slot) WHERE bot_slot IS NOT NULL;

-- +goose Down
DROP INDEX profiles_bot_slot_unique_idx;
ALTER TABLE profiles DROP CONSTRAINT profiles_bot_slot_check;
ALTER TABLE profiles DROP COLUMN bot_slot;
