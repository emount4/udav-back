-- +goose Up
ALTER TABLE users ADD COLUMN status_id text;

-- +goose Down
ALTER TABLE users DROP COLUMN status_id;
