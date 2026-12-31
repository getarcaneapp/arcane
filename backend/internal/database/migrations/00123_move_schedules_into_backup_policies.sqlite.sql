-- +goose Up
INSERT INTO backup_policies (
    id, subject_kind, subject_id, enabled, schedule, retention_count, stop_containers, local_enabled, s3_enabled,
    s3_destination_id, options, created_at, updated_at
)
SELECT id, 'system', '', enabled, schedule, retention_count, false, local_enabled, s3_enabled,
    COALESCE(s3_destination_id, ''), '{}', created_at, updated_at
FROM system_backup_policies;
DROP TABLE system_backup_policies;

INSERT INTO backup_policies (
    id, subject_kind, subject_id, enabled, schedule, retention_count, stop_containers, local_enabled, s3_enabled,
    s3_destination_id, options, created_at
)
SELECT json_extract(p.value, '$.id'), 'volume', '',
    COALESCE(json_extract(p.value, '$.enabled'), 0),
    COALESCE(json_extract(p.value, '$.schedule'), ''),
    COALESCE(json_extract(p.value, '$.retentionCount'), 0),
    COALESCE(json_extract(p.value, '$.stopContainers'), 0),
    COALESCE(json_extract(p.value, '$.localEnabled'), 0),
    COALESCE(json_extract(p.value, '$.s3Enabled'), 0),
    COALESCE(json_extract(p.value, '$.s3DestinationId'), ''),
    json_object(
        'selectionMode', COALESCE(json_extract(p.value, '$.selectionMode'), ''),
        'volumeNames', json(COALESCE(json_extract(p.value, '$.volumeNames'), 'null')),
        'ignoreAnonymous', json(CASE WHEN json_extract(p.value, '$.ignoreAnonymous') THEN 'true' ELSE 'false' END)
    ),
    datetime('now', '+' || p.key || ' seconds')
FROM settings, json_each(settings.value, '$.policies') AS p
WHERE settings.key = 'systemVolumeBackupConfig' AND json_valid(settings.value)
    AND json_type(settings.value, '$.policies') = 'array' AND COALESCE(json_extract(p.value, '$.id'), '') <> '';
DELETE FROM settings WHERE key = 'systemVolumeBackupConfig';

-- +goose Down
CREATE TABLE system_backup_policies (
    id TEXT PRIMARY KEY,
    enabled INTEGER NOT NULL DEFAULT 0,
    schedule TEXT NOT NULL,
    retention_count INTEGER NOT NULL DEFAULT 7,
    local_enabled INTEGER NOT NULL DEFAULT 1,
    s3_enabled INTEGER NOT NULL DEFAULT 0,
    s3_destination_id TEXT,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME
);
CREATE INDEX idx_system_backup_policies_s3_destination_id ON system_backup_policies(s3_destination_id);
INSERT INTO system_backup_policies (
    id, enabled, schedule, retention_count, local_enabled, s3_enabled, s3_destination_id, created_at, updated_at
)
SELECT id, enabled, schedule, retention_count, local_enabled, s3_enabled, NULLIF(s3_destination_id, ''), created_at, updated_at
FROM backup_policies WHERE subject_kind = 'system';
DELETE FROM settings WHERE key = 'systemVolumeBackupConfig';
INSERT INTO settings (key, value, type, isInternal)
SELECT 'systemVolumeBackupConfig', json_object('policies', json_group_array(json_object(
    'id', id,
    'enabled', json(CASE WHEN enabled THEN 'true' ELSE 'false' END),
    'schedule', schedule,
    'retentionCount', retention_count,
    'stopContainers', json(CASE WHEN stop_containers THEN 'true' ELSE 'false' END),
    'localEnabled', json(CASE WHEN local_enabled THEN 'true' ELSE 'false' END),
    's3Enabled', json(CASE WHEN s3_enabled THEN 'true' ELSE 'false' END),
    's3DestinationId', s3_destination_id,
    'selectionMode', COALESCE(json_extract(options, '$.selectionMode'), ''),
    'volumeNames', json(COALESCE(json_extract(options, '$.volumeNames'), 'null')),
    'ignoreAnonymous', json(CASE WHEN json_extract(options, '$.ignoreAnonymous') THEN 'true' ELSE 'false' END)
))), 'string', true
FROM (SELECT * FROM backup_policies WHERE subject_kind = 'volume' AND subject_id = '' ORDER BY created_at, id);
DELETE FROM backup_policies WHERE subject_kind = 'system' OR (subject_kind = 'volume' AND subject_id = '');
