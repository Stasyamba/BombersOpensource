-- +goose Up
ALTER TABLE profiles ADD COLUMN controls_intro_ack timestamptz NULL;
ALTER TABLE match_participants ADD COLUMN requeue_released_at timestamptz NULL;
ALTER TABLE match_participants ADD COLUMN requeue_release_id uuid NULL;
ALTER TABLE match_participants ADD COLUMN requeue_session_id uuid NULL;
CREATE UNIQUE INDEX match_participants_release_key_idx
    ON match_participants(profile_id,requeue_release_id) WHERE requeue_release_id IS NOT NULL;

-- +goose Down
DROP INDEX match_participants_release_key_idx;
ALTER TABLE match_participants DROP COLUMN requeue_session_id;
ALTER TABLE match_participants DROP COLUMN requeue_release_id;
ALTER TABLE match_participants DROP COLUMN requeue_released_at;
ALTER TABLE profiles DROP COLUMN controls_intro_ack;
