-- +goose Up
ALTER TABLE profiles ADD COLUMN is_bot boolean NOT NULL DEFAULT false;
CREATE INDEX profiles_bot_pool_idx ON profiles(id) WHERE is_bot;

-- +goose Down
DROP INDEX profiles_bot_pool_idx;
ALTER TABLE profiles DROP COLUMN is_bot;
