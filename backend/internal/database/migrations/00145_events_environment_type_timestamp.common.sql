-- +goose Up
CREATE INDEX idx_events_environment_type_timestamp ON events (environment_id, type, timestamp DESC, id ASC);

-- +goose Down
DROP INDEX idx_events_environment_type_timestamp;
