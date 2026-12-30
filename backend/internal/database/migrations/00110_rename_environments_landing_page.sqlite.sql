-- +goose Up
UPDATE users SET preferences = json_set(preferences, '$.defaultLandingPage', '/agents')
WHERE CASE WHEN json_valid(preferences) THEN json_extract(preferences, '$.defaultLandingPage') = '/environments' ELSE 0 END;

-- +goose Down
UPDATE users SET preferences = json_set(preferences, '$.defaultLandingPage', '/environments')
WHERE CASE WHEN json_valid(preferences) THEN json_extract(preferences, '$.defaultLandingPage') = '/agents' ELSE 0 END;
