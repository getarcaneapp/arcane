-- +goose Up
CREATE INDEX idx_activities_environment_list_order ON activities (
		environment_id,
		(CASE WHEN status IN ('queued', 'running') THEN 0 ELSE 1 END) ASC,
		(COALESCE(ended_at, created_at)) DESC,
		id DESC
	);

-- +goose Down
DROP INDEX idx_activities_environment_list_order;
