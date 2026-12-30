-- +goose Up
ALTER TABLE webhooks ADD COLUMN targets TEXT NOT NULL DEFAULT '{}';
ALTER TABLE webhooks ADD COLUMN user_id TEXT NOT NULL DEFAULT '';
ALTER TABLE webhooks ADD COLUMN api_key_id TEXT NOT NULL DEFAULT '';
UPDATE webhooks SET targets = '{"targetMode":"selected"}' WHERE target_type IN ('project','gitops') AND target_id <> '';

-- +goose Down
UPDATE webhooks SET enabled = FALSE WHERE target_type IN ('project', 'gitops') AND target_id = '';
ALTER TABLE webhooks DROP COLUMN api_key_id;
ALTER TABLE webhooks DROP COLUMN user_id;
ALTER TABLE webhooks DROP COLUMN targets;
