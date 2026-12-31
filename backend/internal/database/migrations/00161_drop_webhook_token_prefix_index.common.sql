-- +goose Up
DROP INDEX IF EXISTS idx_webhooks_token_prefix;

-- +goose Down
CREATE INDEX IF NOT EXISTS idx_webhooks_token_prefix ON webhooks(token_prefix);
