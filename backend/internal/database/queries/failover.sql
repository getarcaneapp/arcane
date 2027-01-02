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

-- name: ClaimFailoverWorkload :execrows
UPDATE failover_workloads SET status = 'moving', detail = '', target_environment_id = @target_environment_id
WHERE environment_id = @environment_id AND resource_id = @resource_id AND status IN ('protected', 'failed');

-- name: FailFailoverWorkload :exec
UPDATE failover_workloads SET status = 'failed', detail = @detail
WHERE environment_id = @environment_id AND resource_id = @resource_id AND status <> 'moved';

-- name: CompleteFailoverWorkload :exec
UPDATE failover_workloads SET status = 'moved', target_environment_id = @target_environment_id
WHERE resource_id = @resource_id AND (environment_id = @environment_id OR (status = 'moved' AND target_environment_id = @environment_id));

-- name: DeleteMovedFailoverWorkload :exec
DELETE FROM failover_workloads WHERE environment_id = @environment_id AND resource_id = @resource_id AND status = 'moved';
