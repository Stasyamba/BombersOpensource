-- +goose Up
CREATE TABLE bot_assignments (
    id uuid PRIMARY KEY,
    owner_generation bigint NOT NULL,
    profile_id uuid NOT NULL REFERENCES profiles(id),
    room_id uuid NOT NULL,
    search_id uuid NOT NULL,
    match_id uuid NULL REFERENCES matches(id),
    behavior text NOT NULL,
    policy_version text NOT NULL,
    reason text NOT NULL,
    status text NOT NULL CHECK (status IN ('issued','accepted','admitted','playing','postmatch','finished','failed','cancelled','timed_out')),
    not_before timestamptz NOT NULL,
    admission_deadline timestamptz NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);
CREATE INDEX bot_assignments_profile_created_idx ON bot_assignments (profile_id, created_at DESC);
CREATE INDEX bot_assignments_room_idx ON bot_assignments (room_id);

-- +goose Down
DROP TABLE bot_assignments;
