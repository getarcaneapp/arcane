-- +goose Up
CREATE TABLE IF NOT EXISTS group_idp_mappings (
    id TEXT PRIMARY KEY,
    claim_value TEXT NOT NULL,
    group_id TEXT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
    source TEXT NOT NULL DEFAULT 'manual',
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME
);
CREATE INDEX IF NOT EXISTS idx_gim_claim ON group_idp_mappings(claim_value);
CREATE INDEX IF NOT EXISTS idx_gim_group ON group_idp_mappings(group_id);
CREATE UNIQUE INDEX IF NOT EXISTS idx_gim_uniq ON group_idp_mappings(claim_value, group_id, source);

-- +goose Down
DROP TABLE IF EXISTS group_idp_mappings;
