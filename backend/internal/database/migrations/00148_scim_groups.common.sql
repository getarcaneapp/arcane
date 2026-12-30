-- +goose Up
ALTER TABLE groups ADD COLUMN scim_external_id TEXT;

-- +goose Down
ALTER TABLE groups DROP COLUMN scim_external_id;
