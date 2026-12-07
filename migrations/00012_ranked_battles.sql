-- +goose Up
ALTER TABLE battle_rooms ADD COLUMN mode text NOT NULL DEFAULT 'friendly' CHECK (mode IN ('friendly', 'ranked'));
CREATE INDEX users_rating_order_idx ON users (rating DESC, id ASC);

-- +goose Down
DROP INDEX users_rating_order_idx;
ALTER TABLE battle_rooms DROP COLUMN mode;
