-- +goose Up
ALTER TABLE s3_destinations ADD COLUMN type TEXT NOT NULL DEFAULT 's3';
ALTER TABLE s3_destinations ADD COLUMN host_key TEXT NOT NULL DEFAULT '';

-- +goose Down
DELETE FROM s3_destinations WHERE type <> 's3';
ALTER TABLE s3_destinations DROP COLUMN host_key;
ALTER TABLE s3_destinations DROP COLUMN type;
