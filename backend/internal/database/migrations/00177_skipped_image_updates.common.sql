-- +goose Up
CREATE TABLE skipped_image_updates (
    image_ref TEXT NOT NULL,
    target TEXT NOT NULL,
    PRIMARY KEY (image_ref, target)
);
ALTER TABLE image_updates ADD COLUMN skipped BOOLEAN NOT NULL DEFAULT FALSE;

-- +goose Down
ALTER TABLE image_updates DROP COLUMN skipped;
DROP TABLE skipped_image_updates;
