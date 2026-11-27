-- +goose Up
CREATE TABLE battle_participants (
    battle_id uuid NOT NULL REFERENCES battle_rooms(id) ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES users(id),
    seat smallint NOT NULL CHECK (seat BETWEEN 1 AND 2),
    PRIMARY KEY (battle_id, user_id),
    UNIQUE (battle_id, seat)
);

INSERT INTO battle_participants (battle_id, user_id, seat)
SELECT id, host_id, 1 FROM battle_rooms WHERE runtime_id IS NOT NULL
UNION ALL
SELECT id, guest_id, 2 FROM battle_rooms WHERE runtime_id IS NOT NULL AND guest_id IS NOT NULL;

CREATE INDEX battle_participants_user_id_idx ON battle_participants (user_id, battle_id);

CREATE TABLE battle_active_players (
    user_id uuid PRIMARY KEY,
    battle_id uuid NOT NULL,
    FOREIGN KEY (battle_id, user_id) REFERENCES battle_participants(battle_id, user_id) ON DELETE CASCADE
);

CREATE INDEX battle_active_players_battle_id_idx ON battle_active_players (battle_id);
CREATE INDEX battle_rooms_unfinished_idx ON battle_rooms (runtime_id, id)
    WHERE runtime_id IS NOT NULL AND status IN ('waiting', 'active');

CREATE TABLE battle_results (
    battle_id uuid PRIMARY KEY REFERENCES battle_rooms(id) ON DELETE CASCADE,
    finished_at timestamptz NOT NULL,
    payload jsonb NOT NULL CHECK (jsonb_typeof(payload) = 'object')
);

CREATE TABLE battle_result_players (
    battle_id uuid NOT NULL REFERENCES battle_results(battle_id) ON DELETE CASCADE,
    user_id uuid NOT NULL,
    score double precision NOT NULL CHECK (score >= 0 AND score < 'Infinity'::double precision),
    rating_before integer NOT NULL CHECK (rating_before >= 0),
    rating_after integer NOT NULL CHECK (rating_after >= 0),
    rating_delta integer GENERATED ALWAYS AS (rating_after - rating_before) STORED,
    PRIMARY KEY (battle_id, user_id),
    FOREIGN KEY (battle_id, user_id) REFERENCES battle_participants(battle_id, user_id)
);

CREATE TABLE battle_outbox (
    battle_id uuid PRIMARY KEY REFERENCES battle_results(battle_id) ON DELETE CASCADE,
    event_type text NOT NULL,
    payload jsonb NOT NULL CHECK (jsonb_typeof(payload) = 'object'),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    published_at timestamptz
);

CREATE INDEX battle_outbox_pending_idx ON battle_outbox (created_at, battle_id) WHERE published_at IS NULL;

-- +goose Down
DROP TABLE battle_outbox;
DROP TABLE battle_result_players;
DROP TABLE battle_results;
DROP INDEX battle_rooms_unfinished_idx;
DROP TABLE battle_active_players;
DROP TABLE battle_participants;
