-- +goose Up
ALTER TABLE users ADD COLUMN IF NOT EXISTS ldap_id text;
ALTER TABLE users ADD COLUMN IF NOT EXISTS disabled boolean NOT NULL DEFAULT false;
CREATE UNIQUE INDEX IF NOT EXISTS idx_users_ldap_id ON users(ldap_id);

-- +goose Down
DROP INDEX IF EXISTS idx_users_ldap_id;
ALTER TABLE users DROP COLUMN IF EXISTS disabled;
ALTER TABLE users DROP COLUMN IF EXISTS ldap_id;
