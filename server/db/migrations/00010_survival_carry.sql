-- +goose Up
ALTER TABLE profiles ADD COLUMN survival_carry_us bigint NOT NULL DEFAULT 0
    CONSTRAINT profiles_survival_carry_us_check CHECK (survival_carry_us >= 0 AND survival_carry_us < 20000000);
ALTER TABLE match_participants ADD COLUMN survival_carry_us_before bigint NOT NULL DEFAULT 0
    CONSTRAINT match_participants_survival_carry_before_check CHECK (survival_carry_us_before >= 0 AND survival_carry_us_before < 20000000);
ALTER TABLE match_participants ADD COLUMN survival_carry_us_after bigint NOT NULL DEFAULT 0
    CONSTRAINT match_participants_survival_carry_after_check CHECK (survival_carry_us_after >= 0 AND survival_carry_us_after < 20000000);

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM profiles WHERE survival_carry_us <> 0) OR
       EXISTS (SELECT 1 FROM match_participants WHERE survival_carry_us_before <> 0 OR survival_carry_us_after <> 0) THEN
        RAISE EXCEPTION 'survival carry downgrade would discard earned time history';
    END IF;
END $$;
-- +goose StatementEnd
ALTER TABLE match_participants DROP COLUMN survival_carry_us_after;
ALTER TABLE match_participants DROP COLUMN survival_carry_us_before;
ALTER TABLE profiles DROP COLUMN survival_carry_us;
