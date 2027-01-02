-- name: ListFailoverEnvironments :many
SELECT * FROM environments
WHERE id <> '0' AND enabled = TRUE AND hidden = FALSE
  AND (failover = TRUE OR id IN (SELECT environment_id FROM failover_workloads WHERE status = 'moved'));

-- name: ListFailoverWorkloads :many
SELECT * FROM failover_workloads WHERE environment_id = @environment_id ORDER BY name, kind;

-- name: CreateFailoverWorkload :exec
INSERT INTO failover_workloads (environment_id, resource_id, kind, name, status, reason, detail, definition, backup_at, target_environment_id)
VALUES (@environment_id, @resource_id, @kind, @name, @status, @reason, @detail, @definition, @backup_at, @target_environment_id)
ON CONFLICT DO NOTHING;

-- name: DeleteFailoverWorkloads :exec
DELETE FROM failover_workloads WHERE environment_id = @environment_id AND status NOT IN ('moving', 'moved');
