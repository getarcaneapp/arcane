-- name: ListGlobalVariables :many
SELECT sqlc.embed(global_variables),
  CAST(COALESCE((SELECT string_agg(environment_id, ',' ORDER BY environment_id) FROM global_variable_environments WHERE global_variable_id = global_variables.id), '') AS TEXT) AS environment_ids
FROM global_variables;

-- name: GetGlobalVariableForUpdate :one
SELECT * FROM global_variables WHERE id = @id FOR UPDATE;

-- name: ListGlobalVariableEnvironmentIDs :many
SELECT environment_id FROM global_variable_environments WHERE global_variable_id = @global_variable_id ORDER BY environment_id;

-- name: LockGlobalVariableKey :exec
SELECT pg_advisory_xact_lock(hashtext('global_variables.key'), hashtext(@key));

-- name: HasGlobalVariableConflict :one
SELECT EXISTS (
  SELECT 1 FROM global_variables
  WHERE key = @key AND id <> @id AND all_environments = @all_environments
    AND (all_environments = TRUE OR EXISTS (
      SELECT 1 FROM global_variable_environments
      WHERE global_variable_id = global_variables.id AND environment_id IN (SELECT key FROM json_each(sqlc.narg('environment_ids')))
    ))
);

-- name: ListGlobalVariableKeysForEnvironment :many
SELECT key FROM global_variables
WHERE all_environments = TRUE OR id IN (SELECT global_variable_id FROM global_variable_environments WHERE environment_id = @environment_id);

-- name: CreateGlobalVariable :exec
INSERT INTO global_variables (id, created_at, updated_at, key, value, is_secret, all_environments, inject_into_containers)
VALUES (@id, @created_at, @updated_at, @key, @value, @is_secret, @all_environments, @inject_into_containers);

-- name: UpdateGlobalVariable :exec
UPDATE global_variables
SET key = @key, value = @value, is_secret = @is_secret, all_environments = @all_environments, inject_into_containers = @inject_into_containers, updated_at = @updated_at
WHERE id = @id;

-- name: DeleteGlobalVariable :execrows
DELETE FROM global_variables WHERE id = @id;

-- name: CreateGlobalVariableEnvironment :exec
INSERT INTO global_variable_environments (global_variable_id, environment_id)
VALUES (@global_variable_id, @environment_id);

-- name: DeleteGlobalVariableEnvironments :exec
DELETE FROM global_variable_environments WHERE global_variable_id = @global_variable_id;

-- name: GetEnvironmentName :one
SELECT name FROM environments WHERE id = @id;

-- name: ListEnvironmentNames :many
SELECT id, name FROM environments;
