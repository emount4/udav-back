-- +goose Up

CREATE TABLE battle_rooms (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    code text NOT NULL UNIQUE CHECK (code ~ '^[A-Z2-7]{6}$'),
    host_id uuid NOT NULL REFERENCES users (id),
    guest_id uuid REFERENCES users (id),
    status text NOT NULL DEFAULT 'waiting' CHECK (status IN ('waiting', 'active', 'finished', 'canceled')),
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL CHECK (expires_at > created_at),
    CHECK (guest_id IS NULL OR guest_id <> host_id)
);

CREATE INDEX battle_rooms_waiting_expires_at_idx ON battle_rooms (expires_at) WHERE status = 'waiting';
CREATE INDEX battle_rooms_host_id_idx ON battle_rooms (host_id);
CREATE INDEX battle_rooms_guest_id_idx ON battle_rooms (guest_id);

-- +goose Down

DROP TABLE battle_rooms;
