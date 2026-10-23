-- +goose Up
-- The foundation deliberately has no player rows. Profile creation belongs to
-- the application transaction described in section 10.2.

CREATE TABLE catalog_entities (
    code text PRIMARY KEY,
    kind text NOT NULL,
    CONSTRAINT catalog_entities_kind_check
        CHECK (kind IN ('character', 'item', 'map', 'location', 'offer'))
);

CREATE TABLE content_releases (
    id text PRIMARY KEY,
    manifest jsonb NOT NULL,
    sha256 bytea NOT NULL UNIQUE,
    created_at timestamptz NOT NULL,
    CONSTRAINT content_releases_sha256_length_check CHECK (octet_length(sha256) = 32)
);

CREATE TABLE profiles (
    id uuid PRIMARY KEY,
    nickname_display text NOT NULL,
    nickname_key text COLLATE "C" NOT NULL UNIQUE,
    selected_character_code text NOT NULL REFERENCES catalog_entities(code),
    experience bigint NOT NULL,
    level smallint NOT NULL,
    version bigint NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT profiles_experience_check CHECK (experience >= 0),
    CONSTRAINT profiles_level_check CHECK (level BETWEEN 1 AND 10),
    CONSTRAINT profiles_version_check CHECK (version >= 1)
);

CREATE TABLE profile_characters (
    profile_id uuid NOT NULL REFERENCES profiles(id),
    character_code text NOT NULL REFERENCES catalog_entities(code),
    acquired_operation_id uuid NOT NULL,
    acquired_at timestamptz NOT NULL,
    PRIMARY KEY (profile_id, character_code)
);

ALTER TABLE profiles
    ADD CONSTRAINT profiles_selected_character_owned_fk
    FOREIGN KEY (id, selected_character_code)
    REFERENCES profile_characters(profile_id, character_code)
    DEFERRABLE INITIALLY DEFERRED;

CREATE TABLE profile_items (
    profile_id uuid NOT NULL REFERENCES profiles(id),
    item_code text NOT NULL REFERENCES catalog_entities(code),
    owned_uses integer NOT NULL,
    PRIMARY KEY (profile_id, item_code),
    CONSTRAINT profile_items_owned_uses_check CHECK (owned_uses >= 0)
);

CREATE TABLE wallets (
    profile_id uuid NOT NULL REFERENCES profiles(id),
    currency text NOT NULL,
    balance bigint NOT NULL,
    PRIMARY KEY (profile_id, currency),
    CONSTRAINT wallets_currency_check CHECK (currency IN ('gold', 'crystal', 'premium')),
    CONSTRAINT wallets_balance_check CHECK (balance >= 0)
);

CREATE TABLE level_awards (
    profile_id uuid NOT NULL REFERENCES profiles(id),
    level smallint NOT NULL,
    operation_id uuid NOT NULL,
    awarded_at timestamptz NOT NULL,
    PRIMARY KEY (profile_id, level),
    CONSTRAINT level_awards_level_check CHECK (level BETWEEN 2 AND 10)
);

-- +goose Down
ALTER TABLE profiles DROP CONSTRAINT profiles_selected_character_owned_fk;
DROP TABLE level_awards;
DROP TABLE wallets;
DROP TABLE profile_items;
DROP TABLE profile_characters;
DROP TABLE profiles;
DROP TABLE content_releases;
DROP TABLE catalog_entities;
