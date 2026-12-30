package migrations

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/pressly/goose/v3"
)

const (
	v155SQLiteUp = `
CREATE TABLE totp_credentials (
    user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    secret TEXT NOT NULL,
    last_used_step BIGINT NOT NULL,
    failed_attempts INTEGER NOT NULL DEFAULT 0,
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL
);
`
	v155PostgresUp = `
CREATE TABLE totp_credentials (
    user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    secret TEXT NOT NULL,
    last_used_step BIGINT NOT NULL,
    failed_attempts INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMP WITH TIME ZONE NOT NULL,
    updated_at TIMESTAMP WITH TIME ZONE NOT NULL
);
`
)

func init() {
	goose.AddMigrationContext(run(v155SQLiteUp, v155PostgresUp), down155)
}

// Dropping an authenticator in use would lock its owner out or silently weaken their sign-in, so this refuses instead.
func down155(ctx context.Context, tx *sql.Tx) error {
	var enrolled int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM totp_credentials`).Scan(&enrolled); err != nil {
		return fmt.Errorf("failed to count authenticator apps: %w", err)
	}
	if enrolled > 0 {
		return fmt.Errorf("%d account(s) use an authenticator app, which the older schema does not support; turn MFA off for them first", enrolled)
	}
	_, err := tx.ExecContext(ctx, `DROP TABLE totp_credentials`)
	return err
}
