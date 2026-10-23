-- +goose Up
-- Fresh databases have no old 600-second anchors or old XP levels. Existing
-- databases remain unactivated until the explicit offline ledgered cutover.
CREATE TABLE economy_cutovers (
    id text PRIMARY KEY,
    applied_at timestamptz NOT NULL,
    summary jsonb NOT NULL
);
INSERT INTO economy_cutovers(id,applied_at,summary)
SELECT 'content-05',now(),'{"fresh":true}'::jsonb
WHERE NOT EXISTS (SELECT 1 FROM profiles);

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM profiles) OR
       EXISTS (SELECT 1 FROM economy_cutovers WHERE id='content-05' AND summary->>'fresh' IS DISTINCT FROM 'true') THEN
        RAISE EXCEPTION 'early progression downgrade requires an unused fresh database or explicit reverse rate cutover';
    END IF;
END $$;
-- +goose StatementEnd
DROP TABLE economy_cutovers;
