-- +goose Up
CREATE INDEX IF NOT EXISTS idx_project_backups_s3_destination_id ON project_backups(s3_destination_id);
UPDATE system_backup_runs SET s3_destination_id = TRIM(s3_destination_id, char(9, 10, 11, 12, 13, 32)) WHERE s3_destination_id <> TRIM(s3_destination_id, char(9, 10, 11, 12, 13, 32));
UPDATE volume_backups SET s3_destination_id = TRIM(s3_destination_id, char(9, 10, 11, 12, 13, 32)) WHERE s3_destination_id <> TRIM(s3_destination_id, char(9, 10, 11, 12, 13, 32));
UPDATE project_backups SET s3_destination_id = TRIM(s3_destination_id, char(9, 10, 11, 12, 13, 32)) WHERE s3_destination_id <> TRIM(s3_destination_id, char(9, 10, 11, 12, 13, 32));
UPDATE backup_policies SET s3_destination_id = TRIM(s3_destination_id, char(9, 10, 11, 12, 13, 32)) WHERE s3_destination_id <> TRIM(s3_destination_id, char(9, 10, 11, 12, 13, 32));

-- +goose Down
DROP INDEX IF EXISTS idx_project_backups_s3_destination_id;
