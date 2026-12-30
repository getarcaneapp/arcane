-- +goose Up
CREATE TABLE project_revisions (
    id TEXT NOT NULL PRIMARY KEY,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ,
    project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    content TEXT NOT NULL,
    content_hash TEXT NOT NULL,
    created_by TEXT NOT NULL,
    source TEXT NOT NULL
);
CREATE INDEX idx_project_revisions_project_created ON project_revisions(project_id, created_at, id);

-- +goose Down
DROP TABLE project_revisions;
