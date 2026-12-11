-- +goose Up
ALTER TABLE profiles ADD COLUMN login_kind text NOT NULL DEFAULT 'nickname'
    CHECK (login_kind IN ('nickname', 'external'));
ALTER TABLE profiles ADD CONSTRAINT profiles_id_login_kind_key UNIQUE (id, login_kind);

-- Old binaries omit login_kind. Their default nickname session cannot reference
-- an external profile, even if the old binary resolves the nickname first.
ALTER TABLE sessions ADD COLUMN login_kind text NOT NULL DEFAULT 'nickname';
ALTER TABLE sessions ADD CONSTRAINT sessions_profile_login_kind_fk FOREIGN KEY (profile_id, login_kind)
    REFERENCES profiles(id, login_kind);

CREATE TABLE external_identities (
    provider text COLLATE "C" NOT NULL CHECK (octet_length(provider) BETWEEN 1 AND 64),
    subject text COLLATE "C" NOT NULL CHECK (octet_length(subject) BETWEEN 1 AND 512),
    profile_id uuid NOT NULL UNIQUE REFERENCES profiles(id),
    PRIMARY KEY (provider, subject)
);

-- +goose Down
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM profiles WHERE login_kind = 'external') THEN
        RAISE EXCEPTION 'refusing to make externally authenticated profiles accessible by nickname';
    END IF;
END;
$$;
-- +goose StatementEnd
DROP TABLE external_identities;
ALTER TABLE sessions DROP CONSTRAINT sessions_profile_login_kind_fk;
ALTER TABLE sessions DROP COLUMN login_kind;
ALTER TABLE profiles DROP CONSTRAINT profiles_id_login_kind_key;
ALTER TABLE profiles DROP COLUMN login_kind;
