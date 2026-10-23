-- +goose Up
CREATE INDEX outbox_events_profile_version_id_idx
    ON outbox_events (profile_id, profile_version, id);
CREATE INDEX outbox_events_profile_unread_version_id_idx
    ON outbox_events (profile_id, profile_version, id)
    WHERE delivered_at IS NULL;

-- +goose Down
DROP INDEX outbox_events_profile_unread_version_id_idx;
DROP INDEX outbox_events_profile_version_id_idx;
