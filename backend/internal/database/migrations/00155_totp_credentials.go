package migrations

import "github.com/pressly/goose/v3"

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
	// Without passkeys, these users would have no second factor left and could not sign in.
	v155Down = `
UPDATE users SET passkey_mfa_enabled = false
WHERE id IN (SELECT user_id FROM totp_credentials) AND id NOT IN (SELECT user_id FROM passkeys);
DROP TABLE totp_credentials;
`
)

func init() {
	goose.AddMigrationContext(run(v155SQLiteUp, v155PostgresUp), run(v155Down, v155Down))
}
