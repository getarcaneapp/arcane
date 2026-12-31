-- +goose Up
ALTER TABLE volume_backups ADD COLUMN IF NOT EXISTS orphaned_at timestamp with time zone;
ALTER TABLE system_backup_runs ADD COLUMN IF NOT EXISTS orphaned_at timestamp with time zone;

-- Installs that predate unmanaged backup cleanup keep their backups until an admin opts in.
INSERT INTO settings (key, value)
SELECT 'unmanagedBackupRetentionDays', '0'
WHERE EXISTS (SELECT 1 FROM settings WHERE key = 'instanceId')
  AND NOT EXISTS (SELECT 1 FROM settings WHERE key = 'unmanagedBackupRetentionDays');

-- +goose Down
DELETE FROM settings WHERE key = 'unmanagedBackupRetentionDays';
ALTER TABLE system_backup_runs DROP COLUMN IF EXISTS orphaned_at;
ALTER TABLE volume_backups DROP COLUMN IF EXISTS orphaned_at;
