-- +goose Up
ALTER TABLE battle_rooms
    ADD COLUMN runtime_id uuid,
    ADD COLUMN game text NOT NULL DEFAULT 'shake' CHECK (game <> ''),
    ADD COLUMN rules_version integer NOT NULL DEFAULT 1 CHECK (rules_version > 0);

-- +goose Down
DELETE FROM battle_rooms WHERE runtime_id IS NOT NULL;
ALTER TABLE battle_rooms DROP COLUMN rules_version, DROP COLUMN game, DROP COLUMN runtime_id;
