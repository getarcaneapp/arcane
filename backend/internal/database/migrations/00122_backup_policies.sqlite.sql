-- +goose Up
CREATE TABLE IF NOT EXISTS backup_policies (
    id TEXT PRIMARY KEY,
    subject_kind TEXT NOT NULL,
    subject_id TEXT NOT NULL DEFAULT '',
    enabled BOOLEAN NOT NULL DEFAULT false,
    schedule TEXT NOT NULL,
    retention_count INTEGER NOT NULL DEFAULT 7,
    stop_containers BOOLEAN NOT NULL DEFAULT false,
    local_enabled BOOLEAN NOT NULL DEFAULT true,
    s3_enabled BOOLEAN NOT NULL DEFAULT false,
    s3_destination_id TEXT NOT NULL DEFAULT '',
    options TEXT NOT NULL DEFAULT '{}',
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME
);
CREATE INDEX IF NOT EXISTS idx_backup_policies_subject ON backup_policies(subject_kind, subject_id);
CREATE INDEX IF NOT EXISTS idx_backup_policies_s3_destination_id ON backup_policies(s3_destination_id);
INSERT INTO backup_policies (
    id, subject_kind, subject_id, enabled, schedule, retention_count, stop_containers, local_enabled, s3_enabled,
    s3_destination_id, options, created_at, updated_at
)
SELECT id, 'volume', volume_name, enabled, schedule, retention_count, stop_containers, local_enabled, s3_enabled,
    COALESCE(s3_destination_id, ''), '{}', created_at, updated_at
FROM volume_backup_policies;
DROP TABLE volume_backup_policies;
ALTER TABLE project_backups ADD COLUMN policy_id TEXT NOT NULL DEFAULT '';
ALTER TABLE project_backups ADD COLUMN orphaned_at TIMESTAMP;
CREATE INDEX IF NOT EXISTS idx_project_backups_policy_id ON project_backups(policy_id);

-- +goose Down
DROP INDEX IF EXISTS idx_project_backups_policy_id;
ALTER TABLE project_backups DROP COLUMN orphaned_at;
ALTER TABLE project_backups DROP COLUMN policy_id;
CREATE TABLE volume_backup_policies (
    id TEXT PRIMARY KEY,
    volume_name TEXT NOT NULL,
    enabled INTEGER NOT NULL DEFAULT 0,
    schedule TEXT NOT NULL,
    retention_count INTEGER NOT NULL DEFAULT 7,
    stop_containers INTEGER NOT NULL DEFAULT 0,
    local_enabled INTEGER NOT NULL DEFAULT 1,
    s3_enabled INTEGER NOT NULL DEFAULT 0,
    s3_destination_id TEXT,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME
);
CREATE INDEX idx_volume_backup_policies_volume_name ON volume_backup_policies(volume_name);
CREATE INDEX idx_volume_backup_policies_s3_destination_id ON volume_backup_policies(s3_destination_id);
INSERT INTO volume_backup_policies (
    id, volume_name, enabled, schedule, retention_count, stop_containers, local_enabled, s3_enabled, s3_destination_id,
    created_at, updated_at
)
SELECT id, subject_id, enabled, schedule, retention_count, stop_containers, local_enabled, s3_enabled, s3_destination_id,
    created_at, updated_at
FROM backup_policies WHERE subject_kind = 'volume';
DROP TABLE backup_policies;
