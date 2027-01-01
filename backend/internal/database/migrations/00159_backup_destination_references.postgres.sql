-- +goose Up
CREATE INDEX IF NOT EXISTS idx_project_backups_s3_destination_id ON project_backups(s3_destination_id);
UPDATE system_backup_runs SET s3_destination_id = BTRIM(s3_destination_id, E' \t\n\x0B\f\r') WHERE s3_destination_id <> BTRIM(s3_destination_id, E' \t\n\x0B\f\r');
UPDATE volume_backups SET s3_destination_id = BTRIM(s3_destination_id, E' \t\n\x0B\f\r') WHERE s3_destination_id <> BTRIM(s3_destination_id, E' \t\n\x0B\f\r');
UPDATE project_backups SET s3_destination_id = BTRIM(s3_destination_id, E' \t\n\x0B\f\r') WHERE s3_destination_id <> BTRIM(s3_destination_id, E' \t\n\x0B\f\r');
UPDATE backup_policies SET s3_destination_id = BTRIM(s3_destination_id, E' \t\n\x0B\f\r') WHERE s3_destination_id <> BTRIM(s3_destination_id, E' \t\n\x0B\f\r');

-- +goose Down
DROP INDEX IF EXISTS idx_project_backups_s3_destination_id;
