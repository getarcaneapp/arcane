-- +goose Up
ALTER TABLE users ADD COLUMN ldap_id TEXT;
ALTER TABLE users ADD COLUMN disabled BOOLEAN NOT NULL DEFAULT false;
CREATE UNIQUE INDEX IF NOT EXISTS idx_users_ldap_id ON users(ldap_id);

-- +goose Down
DROP INDEX IF EXISTS idx_users_ldap_id;
ALTER TABLE users DROP COLUMN disabled;
ALTER TABLE users DROP COLUMN ldap_id;
