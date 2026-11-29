-- +goose Up
ALTER TABLE battle_rooms
    ADD COLUMN capacity smallint NOT NULL DEFAULT 2 CHECK (capacity >= 2);

ALTER TABLE battle_participants
    DROP CONSTRAINT battle_participants_seat_check,
    ADD CONSTRAINT battle_participants_seat_check CHECK (seat > 0);

-- +goose Down
ALTER TABLE battle_participants
    DROP CONSTRAINT battle_participants_seat_check,
    ADD CONSTRAINT battle_participants_seat_check CHECK (seat BETWEEN 1 AND 2);

ALTER TABLE battle_rooms DROP COLUMN capacity;
