-- +goose Up
UPDATE project_backups SET created_at = strftime('%Y-%m-%d %H:%M:%S', substr(created_at, 1, 19) || substr(created_at, -6)) || substr(created_at, 20, length(created_at) - 25) || '+00:00'
WHERE created_at GLOB '????-??-?? ??:??:??*[+-][0-9][0-9]:[0-9][0-9]' AND created_at NOT LIKE '%+00:00' AND datetime(created_at) IS NOT NULL;
UPDATE project_backups SET updated_at = strftime('%Y-%m-%d %H:%M:%S', substr(updated_at, 1, 19) || substr(updated_at, -6)) || substr(updated_at, 20, length(updated_at) - 25) || '+00:00'
WHERE updated_at GLOB '????-??-?? ??:??:??*[+-][0-9][0-9]:[0-9][0-9]' AND updated_at NOT LIKE '%+00:00' AND datetime(updated_at) IS NOT NULL;
UPDATE project_backups SET completed_at = strftime('%Y-%m-%d %H:%M:%S', substr(completed_at, 1, 19) || substr(completed_at, -6)) || substr(completed_at, 20, length(completed_at) - 25) || '+00:00'
WHERE completed_at GLOB '????-??-?? ??:??:??*[+-][0-9][0-9]:[0-9][0-9]' AND completed_at NOT LIKE '%+00:00' AND datetime(completed_at) IS NOT NULL;
UPDATE project_backups SET orphaned_at = strftime('%Y-%m-%d %H:%M:%S', substr(orphaned_at, 1, 19) || substr(orphaned_at, -6)) || substr(orphaned_at, 20, length(orphaned_at) - 25) || '+00:00'
WHERE orphaned_at GLOB '????-??-?? ??:??:??*[+-][0-9][0-9]:[0-9][0-9]' AND orphaned_at NOT LIKE '%+00:00' AND datetime(orphaned_at) IS NOT NULL;
