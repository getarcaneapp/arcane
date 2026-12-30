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
SELECT p ->> 'id', 'volume', '',
    COALESCE((p ->> 'enabled')::boolean, false),
    COALESCE(p ->> 'schedule', ''),
    COALESCE((p ->> 'retentionCount')::integer, 0),
    COALESCE((p ->> 'stopContainers')::boolean, false),
    COALESCE((p ->> 'localEnabled')::boolean, false),
    COALESCE((p ->> 's3Enabled')::boolean, false),
    COALESCE(p ->> 's3DestinationId', ''),
    json_build_object(
        'selectionMode', COALESCE(p ->> 'selectionMode', ''),
        'volumeNames', COALESCE(p -> 'volumeNames', 'null'::json),
        'ignoreAnonymous', COALESCE((p ->> 'ignoreAnonymous')::boolean, false)
    )::text,
    CURRENT_TIMESTAMP + ord * interval '1 second'
FROM settings, json_array_elements(CASE
    WHEN json_typeof(NULLIF(btrim(settings.value), '')::json -> 'policies') = 'array' THEN settings.value::json -> 'policies'
    ELSE '[]'::json
END) WITH ORDINALITY AS t(p, ord)
WHERE settings.key = 'systemVolumeBackupConfig' AND COALESCE(p ->> 'id', '') <> '';
DELETE FROM settings WHERE key = 'systemVolumeBackupConfig';

-- +goose Down
CREATE TABLE system_backup_policies (
    id text NOT NULL,
    enabled boolean DEFAULT false NOT NULL,
    schedule text NOT NULL,
    retention_count integer DEFAULT 7 NOT NULL,
    local_enabled boolean DEFAULT true NOT NULL,
    s3_enabled boolean DEFAULT false NOT NULL,
    s3_destination_id text,
    created_at timestamp with time zone DEFAULT CURRENT_TIMESTAMP NOT NULL,
    updated_at timestamp with time zone,
    CONSTRAINT system_backup_policies_pkey PRIMARY KEY (id)
);
CREATE INDEX idx_system_backup_policies_s3_destination_id ON system_backup_policies USING btree (s3_destination_id);
INSERT INTO system_backup_policies (
    id, enabled, schedule, retention_count, local_enabled, s3_enabled, s3_destination_id, created_at, updated_at
)
SELECT id, enabled, schedule, retention_count, local_enabled, s3_enabled, NULLIF(s3_destination_id, ''), created_at, updated_at
FROM backup_policies WHERE subject_kind = 'system';
DELETE FROM settings WHERE key = 'systemVolumeBackupConfig';
INSERT INTO settings (key, value, type, isinternal)
SELECT 'systemVolumeBackupConfig', jsonb_build_object('policies', COALESCE(jsonb_agg(jsonb_build_object(
    'id', id,
    'enabled', enabled,
    'schedule', schedule,
    'retentionCount', retention_count,
    'stopContainers', stop_containers,
    'localEnabled', local_enabled,
    's3Enabled', s3_enabled,
    's3DestinationId', s3_destination_id,
    'selectionMode', COALESCE(options::jsonb ->> 'selectionMode', ''),
    'volumeNames', COALESCE(options::jsonb -> 'volumeNames', 'null'::jsonb),
    'ignoreAnonymous', COALESCE((options::jsonb ->> 'ignoreAnonymous')::boolean, false)
) ORDER BY created_at, id), '[]'::jsonb))::text, 'string', true
FROM backup_policies WHERE subject_kind = 'volume' AND subject_id = '';
DELETE FROM backup_policies WHERE subject_kind = 'system' OR (subject_kind = 'volume' AND subject_id = '');
