package migrations

import "github.com/pressly/goose/v3"

const (
	v152Up = `
DROP INDEX idx_activities_environment_status_updated;
CREATE INDEX idx_activities_environment_status ON activities(environment_id, status);
DROP INDEX idx_activities_environment_batch;
DROP INDEX idx_activities_started_by_user_id;
DROP INDEX idx_activities_resource;
DROP INDEX idx_image_updates_notification_sent;
DROP INDEX idx_image_updates_check_time;
DROP INDEX idx_events_resource_id;
DROP INDEX idx_environments_last_seen;
`
	v152Down = `
CREATE INDEX idx_environments_last_seen ON environments(last_seen);
CREATE INDEX idx_events_resource_id ON events(resource_id);
CREATE INDEX idx_image_updates_check_time ON image_updates(check_time);
CREATE INDEX idx_image_updates_notification_sent ON image_updates(notification_sent);
CREATE INDEX idx_activities_resource ON activities(resource_type, resource_id);
CREATE INDEX idx_activities_started_by_user_id ON activities(started_by_user_id);
CREATE INDEX idx_activities_environment_batch ON activities(environment_id, batch_id);
DROP INDEX idx_activities_environment_status;
CREATE INDEX idx_activities_environment_status_updated ON activities(environment_id, status, updated_at);
`
)

func init() {
	goose.AddMigrationContext(run(v152Up, v152Up), run(v152Down, v152Down))
}
