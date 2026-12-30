-- +goose Up
CREATE TABLE IF NOT EXISTS custom_images (
    id text PRIMARY KEY,
    slot text NOT NULL,
    size integer NOT NULL DEFAULT 0,
    data bytea NOT NULL,
    mime_type text NOT NULL,
    created_at timestamp with time zone NOT NULL,
    updated_at timestamp with time zone
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_custom_images_slot_size ON custom_images (slot, size);

-- +goose Down
DROP TABLE IF EXISTS custom_images;
DELETE FROM settings WHERE key IN ('customLogoHash', 'customLogoFullHash', 'customFaviconHash', 'customPwaIconHash');
