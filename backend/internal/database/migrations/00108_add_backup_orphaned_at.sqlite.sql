-- +goose Up
ALTER TABLE volume_backups ADD COLUMN orphaned_at DATETIME;
ALTER TABLE system_backup_runs ADD COLUMN orphaned_at DATETIME;

-- Installs that predate unmanaged backup cleanup keep their backups until an admin opts in.
INSERT INTO settings (key, value)
SELECT 'unmanagedBackupRetentionDays', '0'
WHERE EXISTS (SELECT 1 FROM settings WHERE key = 'instanceId')
  AND NOT EXISTS (SELECT 1 FROM settings WHERE key = 'unmanagedBackupRetentionDays');

-- +goose Down
DELETE FROM settings WHERE key = 'unmanagedBackupRetentionDays';
ALTER TABLE system_backup_runs DROP COLUMN orphaned_at;
ALTER TABLE volume_backups DROP COLUMN orphaned_at;
