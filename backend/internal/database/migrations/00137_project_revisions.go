package migrations

import "github.com/pressly/goose/v3"

const (
	v137SQLiteUp = `
CREATE TABLE project_revisions (
    id TEXT NOT NULL PRIMARY KEY,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME,` + v137RevisionFields
	v137PostgresUp = `
CREATE TABLE project_revisions (
    id TEXT NOT NULL PRIMARY KEY,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ,` + v137RevisionFields
	v137RevisionFields = `
    project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    content TEXT NOT NULL,
    content_hash TEXT NOT NULL,
    created_by TEXT NOT NULL,
    source TEXT NOT NULL
);
CREATE INDEX idx_project_revisions_project_created ON project_revisions(project_id, created_at, id);`
	v137Down = `DROP TABLE project_revisions;`
)

func init() {
	goose.AddMigrationContext(run(v137SQLiteUp, v137PostgresUp), run(v137Down, v137Down))
}
