-- +goose Up
UPDATE users SET preferences = regexp_replace(preferences, '([{,]\s*)"defaultLandingPage"\s*:\s*"/environments"', '\1"defaultLandingPage":"/agents"')
WHERE preferences ~ '[{,]\s*"defaultLandingPage"\s*:\s*"/environments"';

-- +goose Down
UPDATE users SET preferences = regexp_replace(preferences, '([{,]\s*)"defaultLandingPage"\s*:\s*"/agents"', '\1"defaultLandingPage":"/environments"')
WHERE preferences ~ '[{,]\s*"defaultLandingPage"\s*:\s*"/agents"';
