-- +goose Up
CREATE INDEX idx_events_environment_severity ON events (environment_id, severity);

-- +goose Down
DROP INDEX idx_events_environment_severity;
