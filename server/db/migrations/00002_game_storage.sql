-- +goose Up
-- This second stage is intentionally separate so upgrades from the profile
-- foundation exercise a genuine, non-empty schema transition.

CREATE TABLE operations (
    id uuid PRIMARY KEY,
    operation_key text NOT NULL UNIQUE,
    kind text NOT NULL,
    request_profile_id uuid NULL REFERENCES profiles(id),
    request_hash bytea NOT NULL,
    result jsonb NOT NULL,
    created_at timestamptz NOT NULL,
    CONSTRAINT operations_request_hash_length_check CHECK (octet_length(request_hash) = 32)
);

ALTER TABLE profile_characters
    ADD CONSTRAINT profile_characters_acquired_operation_fk
    FOREIGN KEY (acquired_operation_id) REFERENCES operations(id);

ALTER TABLE level_awards
    ADD CONSTRAINT level_awards_operation_fk
    FOREIGN KEY (operation_id) REFERENCES operations(id);

CREATE TABLE profile_energy (
    profile_id uuid PRIMARY KEY REFERENCES profiles(id),
    units bigint NOT NULL,
    reserved_units integer NOT NULL,
    regen_anchor_at timestamptz NULL,
    CONSTRAINT profile_energy_units_check CHECK (units >= 0),
    CONSTRAINT profile_energy_reserved_units_check
        CHECK (reserved_units IN (0, 3) AND reserved_units <= units),
    CONSTRAINT profile_energy_regen_anchor_check
        CHECK ((units >= 40 AND regen_anchor_at IS NULL)
            OR (units < 40 AND regen_anchor_at IS NOT NULL))
);

CREATE TABLE energy_entries (
    operation_id uuid NOT NULL REFERENCES operations(id),
    profile_id uuid NOT NULL REFERENCES profiles(id),
    units_delta bigint NOT NULL,
    reserved_delta integer NOT NULL,
    units_after bigint NOT NULL,
    reserved_after integer NOT NULL,
    reason text NOT NULL,
    created_at timestamptz NOT NULL,
    PRIMARY KEY (operation_id, profile_id),
    CONSTRAINT energy_entries_units_after_check CHECK (units_after >= 0),
    CONSTRAINT energy_entries_reserved_after_check
        CHECK (reserved_after IN (0, 3) AND reserved_after <= units_after)
);

CREATE INDEX energy_entries_profile_created_at_idx
    ON energy_entries (profile_id, created_at);

CREATE TABLE runtime_control (
    id smallint PRIMARY KEY,
    generation bigint NOT NULL,
    instance_id uuid NOT NULL,
    started_at timestamptz NOT NULL,
    state text NOT NULL,
    CONSTRAINT runtime_control_singleton_check CHECK (id = 1),
    CONSTRAINT runtime_control_generation_check CHECK (generation >= 1),
    CONSTRAINT runtime_control_state_check CHECK (state IN ('recovering', 'serving', 'draining'))
);

CREATE TABLE sessions (
    id uuid PRIMARY KEY,
    profile_id uuid NOT NULL REFERENCES profiles(id),
    token_hash bytea NOT NULL UNIQUE,
    owner_generation bigint NOT NULL,
    created_at timestamptz NOT NULL,
    ended_at timestamptz NULL,
    end_reason text NULL,
    CONSTRAINT sessions_token_hash_length_check CHECK (octet_length(token_hash) = 32),
    CONSTRAINT sessions_end_fields_check
        CHECK ((ended_at IS NULL AND end_reason IS NULL)
            OR (ended_at IS NOT NULL AND end_reason IS NOT NULL
                AND end_reason IN ('logout', 'timeout', 'server_restart')))
);

CREATE UNIQUE INDEX sessions_one_active_profile_idx
    ON sessions (profile_id) WHERE ended_at IS NULL;
CREATE INDEX sessions_active_owner_generation_idx
    ON sessions (owner_generation) WHERE ended_at IS NULL;

CREATE TABLE matches (
    id uuid PRIMARY KEY,
    room_id uuid NOT NULL,
    owner_generation bigint NOT NULL,
    content_release_id text NOT NULL REFERENCES content_releases(id),
    map_code text NULL REFERENCES catalog_entities(code),
    random_seed bytea NOT NULL,
    state text NOT NULL,
    started_at timestamptz NULL,
    ended_at timestamptz NULL,
    finish_reason text NULL,
    terminal_operation_id uuid NULL REFERENCES operations(id),
    CONSTRAINT matches_state_check CHECK (state IN ('preparing', 'running', 'finished', 'canceled')),
    CONSTRAINT matches_lifecycle_check
        CHECK (
            (state = 'preparing' AND started_at IS NULL AND ended_at IS NULL)
            OR (state = 'running' AND map_code IS NOT NULL AND started_at IS NOT NULL AND ended_at IS NULL)
            OR (state = 'finished' AND map_code IS NOT NULL AND started_at IS NOT NULL AND ended_at IS NOT NULL)
            OR (state = 'canceled' AND ended_at IS NOT NULL)
        )
);

CREATE INDEX matches_owner_generation_state_idx ON matches (owner_generation, state);

CREATE TABLE match_participants (
    match_id uuid NOT NULL REFERENCES matches(id),
    profile_id uuid NOT NULL REFERENCES profiles(id),
    slot smallint NULL,
    state text NOT NULL,
    ready_revision integer NOT NULL,
    character_code text NULL REFERENCES catalog_entities(code),
    loadout_snapshot jsonb NULL,
    entry_energy smallint NOT NULL,
    eliminated_at_ms bigint NULL,
    elimination_group integer NULL,
    death_reason text NULL,
    outcome text NULL,
    place_from smallint NULL,
    place_to smallint NULL,
    awarded_xp bigint NOT NULL,
    PRIMARY KEY (match_id, profile_id),
    CONSTRAINT match_participants_slot_check CHECK (slot BETWEEN 0 AND 3),
    CONSTRAINT match_participants_state_check
        CHECK (state IN ('waiting', 'ready', 'left', 'playing', 'dead', 'done')),
    CONSTRAINT match_participants_ready_revision_check CHECK (ready_revision >= 0),
    CONSTRAINT match_participants_entry_energy_check CHECK (entry_energy IN (0, 3)),
    CONSTRAINT match_participants_eliminated_at_check
        CHECK (eliminated_at_ms IS NULL OR eliminated_at_ms >= 0),
    CONSTRAINT match_participants_elimination_group_check
        CHECK (elimination_group IS NULL OR elimination_group >= 0),
    CONSTRAINT match_participants_place_check
        CHECK ((place_from IS NULL OR place_from >= 1)
            AND (place_to IS NULL OR place_to >= 1)
            AND (place_from IS NULL OR place_to IS NULL OR place_from <= place_to)),
    CONSTRAINT match_participants_awarded_xp_check CHECK (awarded_xp >= 0)
);

CREATE UNIQUE INDEX match_participants_occupied_slot_idx
    ON match_participants (match_id, slot) WHERE slot IS NOT NULL;
CREATE INDEX match_participants_profile_match_idx ON match_participants (profile_id, match_id);

CREATE TABLE energy_reservations (
    id uuid PRIMARY KEY,
    match_id uuid NOT NULL,
    profile_id uuid NOT NULL,
    ready_revision integer NOT NULL,
    units smallint NOT NULL,
    state text NOT NULL,
    created_at timestamptz NOT NULL,
    closed_at timestamptz NULL,
    CONSTRAINT energy_reservations_participant_fk
        FOREIGN KEY (match_id, profile_id)
        REFERENCES match_participants(match_id, profile_id),
    CONSTRAINT energy_reservations_revision_unique UNIQUE (match_id, profile_id, ready_revision),
    CONSTRAINT energy_reservations_ready_revision_check CHECK (ready_revision >= 0),
    CONSTRAINT energy_reservations_units_check CHECK (units = 3),
    CONSTRAINT energy_reservations_state_check CHECK (state IN ('reserved', 'committed', 'released')),
    CONSTRAINT energy_reservations_closed_at_check
        CHECK ((state = 'reserved' AND closed_at IS NULL)
            OR (state IN ('committed', 'released') AND closed_at IS NOT NULL))
);

CREATE UNIQUE INDEX energy_reservations_one_active_profile_idx
    ON energy_reservations (profile_id) WHERE state = 'reserved';
CREATE INDEX energy_reservations_state_match_idx ON energy_reservations (state, match_id);

CREATE TABLE loot_claims (
    match_id uuid NOT NULL,
    entity_id bigint NOT NULL,
    profile_id uuid NOT NULL,
    kind text NOT NULL,
    amount bigint NOT NULL,
    operation_id uuid NOT NULL REFERENCES operations(id),
    claimed_at_ms bigint NOT NULL,
    PRIMARY KEY (match_id, entity_id),
    CONSTRAINT loot_claims_participant_fk
        FOREIGN KEY (match_id, profile_id)
        REFERENCES match_participants(match_id, profile_id),
    CONSTRAINT loot_claims_amount_check CHECK (amount > 0),
    CONSTRAINT loot_claims_claimed_at_check CHECK (claimed_at_ms >= 0)
);

CREATE TABLE wallet_entries (
    operation_id uuid NOT NULL REFERENCES operations(id),
    profile_id uuid NOT NULL,
    currency text NOT NULL,
    delta bigint NOT NULL,
    balance_after bigint NOT NULL,
    reason text NOT NULL,
    created_at timestamptz NOT NULL,
    PRIMARY KEY (operation_id, profile_id, currency),
    CONSTRAINT wallet_entries_profile_fk
        FOREIGN KEY (profile_id) REFERENCES profiles(id),
    CONSTRAINT wallet_entries_wallet_fk
        FOREIGN KEY (profile_id, currency) REFERENCES wallets(profile_id, currency),
    CONSTRAINT wallet_entries_balance_after_check CHECK (balance_after >= 0)
);

CREATE INDEX wallet_entries_profile_created_at_idx
    ON wallet_entries (profile_id, created_at);

CREATE TABLE outbox_events (
    id uuid PRIMARY KEY,
    operation_id uuid NOT NULL REFERENCES operations(id),
    profile_id uuid NOT NULL REFERENCES profiles(id),
    profile_version bigint NOT NULL,
    type text NOT NULL,
    payload jsonb NOT NULL,
    created_at timestamptz NOT NULL,
    delivered_at timestamptz NULL,
    attempts integer NOT NULL,
    UNIQUE (operation_id, profile_id, type),
    CONSTRAINT outbox_events_profile_version_check CHECK (profile_version >= 1),
    CONSTRAINT outbox_events_attempts_check CHECK (attempts >= 0)
);

CREATE INDEX outbox_events_undelivered_created_at_idx
    ON outbox_events (created_at) WHERE delivered_at IS NULL;
CREATE INDEX outbox_events_profile_undelivered_created_at_idx
    ON outbox_events (profile_id, created_at) WHERE delivered_at IS NULL;

-- +goose Down
DROP TABLE outbox_events;
DROP TABLE wallet_entries;
DROP TABLE loot_claims;
DROP TABLE energy_reservations;
DROP TABLE match_participants;
DROP TABLE matches;
DROP TABLE sessions;
DROP TABLE runtime_control;
DROP TABLE energy_entries;
DROP TABLE profile_energy;
ALTER TABLE level_awards DROP CONSTRAINT level_awards_operation_fk;
ALTER TABLE profile_characters DROP CONSTRAINT profile_characters_acquired_operation_fk;
DROP TABLE operations;
