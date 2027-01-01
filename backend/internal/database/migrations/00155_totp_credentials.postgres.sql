-- +goose Up
CREATE TABLE totp_credentials (
    user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    secret TEXT NOT NULL,
    last_used_step BIGINT NOT NULL,
    failed_attempts INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMP WITH TIME ZONE NOT NULL,
    updated_at TIMESTAMP WITH TIME ZONE NOT NULL
);

-- +goose Down
-- Dropping an authenticator in use would lock its owner out or silently weaken their sign-in, so this refuses instead.
CREATE TABLE totp_downgrade_guard (enrolled INTEGER CONSTRAINT turn_authenticator_mfa_off_before_downgrading CHECK (enrolled = 0));
INSERT INTO totp_downgrade_guard SELECT COUNT(*) FROM totp_credentials;
DROP TABLE totp_downgrade_guard;
DROP TABLE totp_credentials;
