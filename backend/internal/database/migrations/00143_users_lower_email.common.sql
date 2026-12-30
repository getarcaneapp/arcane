-- +goose Up
CREATE INDEX idx_users_lower_email ON users (LOWER(email));

-- +goose Down
DROP INDEX idx_users_lower_email;
