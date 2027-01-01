-- +goose Up
UPDATE gitops_syncs SET created_at = strftime('%Y-%m-%d %H:%M:%S', substr(created_at, 1, 19) || substr(created_at, -6)) || substr(created_at, 20, length(created_at) - 25) || '+00:00'
WHERE created_at GLOB '????-??-?? ??:??:??*[+-][0-9][0-9]:[0-9][0-9]' AND created_at NOT LIKE '%+00:00' AND datetime(created_at) IS NOT NULL;
UPDATE gitops_syncs SET updated_at = strftime('%Y-%m-%d %H:%M:%S', substr(updated_at, 1, 19) || substr(updated_at, -6)) || substr(updated_at, 20, length(updated_at) - 25) || '+00:00'
WHERE updated_at GLOB '????-??-?? ??:??:??*[+-][0-9][0-9]:[0-9][0-9]' AND updated_at NOT LIKE '%+00:00' AND datetime(updated_at) IS NOT NULL;
UPDATE gitops_syncs SET last_sync_at = strftime('%Y-%m-%d %H:%M:%S', substr(last_sync_at, 1, 19) || substr(last_sync_at, -6)) || substr(last_sync_at, 20, length(last_sync_at) - 25) || '+00:00'
WHERE last_sync_at GLOB '????-??-?? ??:??:??*[+-][0-9][0-9]:[0-9][0-9]' AND last_sync_at NOT LIKE '%+00:00' AND datetime(last_sync_at) IS NOT NULL;
UPDATE gitops_syncs SET last_backup_at = strftime('%Y-%m-%d %H:%M:%S', substr(last_backup_at, 1, 19) || substr(last_backup_at, -6)) || substr(last_backup_at, 20, length(last_backup_at) - 25) || '+00:00'
WHERE last_backup_at GLOB '????-??-?? ??:??:??*[+-][0-9][0-9]:[0-9][0-9]' AND last_backup_at NOT LIKE '%+00:00' AND datetime(last_backup_at) IS NOT NULL;
UPDATE gitops_syncs SET backup_pending_since = strftime('%Y-%m-%d %H:%M:%S', substr(backup_pending_since, 1, 19) || substr(backup_pending_since, -6)) || substr(backup_pending_since, 20, length(backup_pending_since) - 25) || '+00:00'
WHERE backup_pending_since GLOB '????-??-?? ??:??:??*[+-][0-9][0-9]:[0-9][0-9]' AND backup_pending_since NOT LIKE '%+00:00' AND datetime(backup_pending_since) IS NOT NULL;
UPDATE gitops_syncs SET pre_deploy_last_run_at = strftime('%Y-%m-%d %H:%M:%S', substr(pre_deploy_last_run_at, 1, 19) || substr(pre_deploy_last_run_at, -6)) || substr(pre_deploy_last_run_at, 20, length(pre_deploy_last_run_at) - 25) || '+00:00'
WHERE pre_deploy_last_run_at GLOB '????-??-?? ??:??:??*[+-][0-9][0-9]:[0-9][0-9]' AND pre_deploy_last_run_at NOT LIKE '%+00:00' AND datetime(pre_deploy_last_run_at) IS NOT NULL;
