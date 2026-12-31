-- +goose Up
ALTER TABLE projects
    DROP COLUMN auto_update,
    DROP COLUMN is_external,
    DROP COLUMN is_legacy,
    DROP COLUMN is_remote;

-- +goose Down
ALTER TABLE projects
    ADD COLUMN auto_update boolean DEFAULT false NOT NULL,
    ADD COLUMN is_external boolean DEFAULT false NOT NULL,
    ADD COLUMN is_legacy boolean DEFAULT false NOT NULL,
    ADD COLUMN is_remote boolean DEFAULT false NOT NULL;
