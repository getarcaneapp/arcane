-- +goose Up
UPDATE activities SET created_at = strftime('%Y-%m-%d %H:%M:%S', substr(created_at, 1, 19) || substr(created_at, -6)) || substr(created_at, 20, length(created_at) - 25) || '+00:00'
WHERE created_at GLOB '????-??-?? ??:??:??*[+-][0-9][0-9]:[0-9][0-9]' AND created_at NOT LIKE '%+00:00' AND datetime(created_at) IS NOT NULL;
UPDATE activities SET updated_at = strftime('%Y-%m-%d %H:%M:%S', substr(updated_at, 1, 19) || substr(updated_at, -6)) || substr(updated_at, 20, length(updated_at) - 25) || '+00:00'
WHERE updated_at GLOB '????-??-?? ??:??:??*[+-][0-9][0-9]:[0-9][0-9]' AND updated_at NOT LIKE '%+00:00' AND datetime(updated_at) IS NOT NULL;
UPDATE activities SET started_at = strftime('%Y-%m-%d %H:%M:%S', substr(started_at, 1, 19) || substr(started_at, -6)) || substr(started_at, 20, length(started_at) - 25) || '+00:00'
WHERE started_at GLOB '????-??-?? ??:??:??*[+-][0-9][0-9]:[0-9][0-9]' AND started_at NOT LIKE '%+00:00' AND datetime(started_at) IS NOT NULL;
UPDATE activities SET ended_at = strftime('%Y-%m-%d %H:%M:%S', substr(ended_at, 1, 19) || substr(ended_at, -6)) || substr(ended_at, 20, length(ended_at) - 25) || '+00:00'
WHERE ended_at GLOB '????-??-?? ??:??:??*[+-][0-9][0-9]:[0-9][0-9]' AND ended_at NOT LIKE '%+00:00' AND datetime(ended_at) IS NOT NULL;
UPDATE activity_messages SET created_at = strftime('%Y-%m-%d %H:%M:%S', substr(created_at, 1, 19) || substr(created_at, -6)) || substr(created_at, 20, length(created_at) - 25) || '+00:00'
WHERE created_at GLOB '????-??-?? ??:??:??*[+-][0-9][0-9]:[0-9][0-9]' AND created_at NOT LIKE '%+00:00' AND datetime(created_at) IS NOT NULL;
