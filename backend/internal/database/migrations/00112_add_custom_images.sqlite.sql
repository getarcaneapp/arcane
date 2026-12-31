-- +goose Up
CREATE TABLE custom_images (
    id TEXT PRIMARY KEY,
    slot TEXT NOT NULL,
    size INTEGER NOT NULL DEFAULT 0,
    data BLOB NOT NULL,
    mime_type TEXT NOT NULL,
    created_at DATETIME NOT NULL,
    updated_at DATETIME
);
CREATE UNIQUE INDEX idx_custom_images_slot_size ON custom_images (slot, size);

-- +goose Down
DROP TABLE custom_images;
DELETE FROM settings WHERE key IN ('customLogoHash', 'customLogoFullHash', 'customFaviconHash', 'customPwaIconHash');
