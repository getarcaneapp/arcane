-- +goose Up
CREATE TABLE IF NOT EXISTS group_idp_mappings (
    id text PRIMARY KEY,
    claim_value text NOT NULL,
    group_id text NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
    source text NOT NULL DEFAULT 'manual',
    created_at timestamp with time zone NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at timestamp with time zone
);
CREATE INDEX IF NOT EXISTS idx_gim_claim ON group_idp_mappings USING btree (claim_value);
CREATE INDEX IF NOT EXISTS idx_gim_group ON group_idp_mappings USING btree (group_id);
CREATE UNIQUE INDEX IF NOT EXISTS idx_gim_uniq ON group_idp_mappings USING btree (claim_value, group_id, source);

-- +goose Down
DROP TABLE IF EXISTS group_idp_mappings;
