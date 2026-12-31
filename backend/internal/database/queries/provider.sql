-- name: ListProviders :many
SELECT sqlc.embed(providers),
  CAST(COALESCE((SELECT string_agg(environment_id, ',' ORDER BY environment_id) FROM provider_environments WHERE provider_id = providers.id), '') AS TEXT) AS environment_ids
FROM providers
WHERE (CAST(sqlc.narg('id') AS TEXT) IS NULL OR providers.id = sqlc.narg('id'));

-- name: GetProvider :one
SELECT * FROM providers WHERE id = @id;

-- name: GetProviderForUpdate :one
SELECT * FROM providers WHERE id = @id FOR UPDATE;

-- name: ProviderExists :one
SELECT EXISTS (SELECT 1 FROM providers WHERE id = @id);

-- name: ListProviderEnvironmentIDs :many
SELECT environment_id FROM provider_environments WHERE provider_id = @provider_id ORDER BY environment_id;

-- name: ListScheduledProviders :many
SELECT id, refresh_interval FROM providers WHERE enabled = TRUE AND refresh_interval <> '';

-- name: ListUnscheduledProviderIDs :many
SELECT id FROM providers WHERE enabled = TRUE AND refresh_interval = '' ORDER BY created_at, id;

-- name: ListEffectiveProviders :many
SELECT id, name, created_at FROM providers
WHERE enabled = TRUE AND (all_environments = TRUE OR id IN (SELECT provider_id FROM provider_environments WHERE environment_id = @environment_id));

-- name: GetEffectiveProvider :one
SELECT * FROM providers
WHERE id = @id AND enabled = TRUE AND (all_environments = TRUE OR id IN (SELECT provider_id FROM provider_environments WHERE environment_id = @environment_id));

-- name: CreateProvider :exec
INSERT INTO providers (id, created_at, updated_at, name, kind, preset_id, definition, inputs, credentials, path, key_prefix, refresh_interval, all_environments, inject_into_containers, enabled)
VALUES (@id, @created_at, @updated_at, @name, @kind, @preset_id, @definition, @inputs, @credentials, @path, @key_prefix, @refresh_interval, @all_environments, @inject_into_containers, @enabled);

-- name: UpdateProvider :exec
UPDATE providers
SET name = @name, kind = @kind, preset_id = @preset_id, definition = @definition, inputs = @inputs, credentials = @credentials, path = @path, key_prefix = @key_prefix, refresh_interval = @refresh_interval,
  all_environments = @all_environments, inject_into_containers = @inject_into_containers, enabled = @enabled, updated_at = @updated_at
WHERE id = @id;

-- name: SetProviderError :exec
UPDATE providers SET last_error = @last_error WHERE id = @id;

-- name: SetProviderFetched :exec
UPDATE providers
SET last_error = '', last_fetched_at = @last_fetched_at, last_keys = @last_keys, last_key_count = @last_key_count, last_skipped_key_count = @last_skipped_key_count
WHERE id = @id;

-- name: DeleteProvider :execrows
DELETE FROM providers WHERE id = @id;

-- name: CreateProviderEnvironment :exec
INSERT INTO provider_environments (provider_id, environment_id)
VALUES (@provider_id, @environment_id);

-- name: DeleteProviderEnvironments :exec
DELETE FROM provider_environments WHERE provider_id = @provider_id;
