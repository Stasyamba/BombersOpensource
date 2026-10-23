-- +goose Up
-- Existing results predate the separate quick/friend pool and retain an
-- explicit unknown origin. New preparing matches always record their kind.
ALTER TABLE matches ADD COLUMN room_kind text NOT NULL DEFAULT 'unknown';
ALTER TABLE matches ADD CONSTRAINT matches_room_kind_check CHECK (room_kind IN ('unknown','friend','quick'));
CREATE INDEX matches_room_kind_state_idx ON matches (room_kind,state,started_at);

ALTER TABLE quick_search_attempts ADD COLUMN room_id uuid NULL;
ALTER TABLE quick_search_attempts ADD COLUMN match_id uuid NULL REFERENCES matches(id);
ALTER TABLE quick_search_attempts ADD COLUMN playing_at timestamptz NULL;
CREATE INDEX quick_search_attempts_match_idx ON quick_search_attempts (match_id) WHERE match_id IS NOT NULL;

-- +goose Down
DROP INDEX quick_search_attempts_match_idx;
ALTER TABLE quick_search_attempts DROP COLUMN playing_at;
ALTER TABLE quick_search_attempts DROP COLUMN match_id;
ALTER TABLE quick_search_attempts DROP COLUMN room_id;
DROP INDEX matches_room_kind_state_idx;
ALTER TABLE matches DROP CONSTRAINT matches_room_kind_check;
ALTER TABLE matches DROP COLUMN room_kind;
