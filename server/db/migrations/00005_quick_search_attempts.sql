-- +goose Up
CREATE TABLE quick_search_attempts (
    profile_id uuid NOT NULL REFERENCES profiles(id),
    search_id uuid NOT NULL,
    owner_generation bigint NOT NULL,
    status text NOT NULL CHECK (status IN ('active','cancelled','failed','finished')),
    failure text NOT NULL DEFAULT '',
    started_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (profile_id, search_id)
);
CREATE INDEX quick_search_attempts_latest_idx ON quick_search_attempts (profile_id, started_at DESC, updated_at DESC);

-- +goose Down
DROP TABLE quick_search_attempts;
