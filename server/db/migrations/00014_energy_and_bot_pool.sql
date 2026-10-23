-- +goose Up
-- Additive only: neither rate conversion nor bot retirement may run before
-- the operator has acquired the stopped owner's advisory lock and idle guards.
CREATE TABLE energy_policy (
    id smallint PRIMARY KEY CHECK (id=1),
    interval_seconds integer NOT NULL CHECK (interval_seconds IN (60,180)),
    revision bigint NOT NULL CHECK (revision>=0),
    changed_at timestamptz NOT NULL
);
INSERT INTO energy_policy VALUES (1,60,0,clock_timestamp());
ALTER TABLE profiles DROP CONSTRAINT profiles_bot_slot_check;
ALTER TABLE profiles ADD CONSTRAINT profiles_bot_slot_check
    CHECK (bot_slot IS NULL OR (is_bot AND bot_slot BETWEEN 1 AND 306));

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    RAISE EXCEPTION 'energy/named pool rollback keeps current schema; use offline activation';
END $$;
-- +goose StatementEnd
