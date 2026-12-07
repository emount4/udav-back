-- +goose Up
CREATE TABLE achievement_match_jobs (
    battle_id uuid PRIMARY KEY REFERENCES battle_results(battle_id) ON DELETE CASCADE,
    finished_at timestamptz NOT NULL,
    processed_at timestamptz
);

CREATE INDEX achievement_match_jobs_pending_idx ON achievement_match_jobs (finished_at, battle_id) WHERE processed_at IS NULL;

INSERT INTO achievement_match_jobs (battle_id, finished_at)
SELECT battle_id, finished_at FROM battle_results WHERE payload->>'outcome' IN ('win', 'draw');

CREATE TABLE achievement_progress (
    user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    played bigint NOT NULL,
    wins bigint NOT NULL,
    losses bigint NOT NULL,
    ranked_played bigint NOT NULL,
    opponents bigint NOT NULL
);

CREATE TABLE achievement_opponents (
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    opponent_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    PRIMARY KEY (user_id, opponent_id),
    CHECK (user_id <> opponent_id)
);

CREATE TABLE achievement_unlocks (
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    achievement_id text NOT NULL,
    unlocked_at timestamptz NOT NULL,
    PRIMARY KEY (user_id, achievement_id)
);

CREATE TABLE achievement_showcases (
    user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    achievement_ids text[] NOT NULL CHECK (cardinality(achievement_ids) <= 3),
    version bigint NOT NULL CHECK (version >= 1)
);

-- +goose Down
DROP TABLE achievement_showcases;
DROP TABLE achievement_unlocks;
DROP TABLE achievement_opponents;
DROP TABLE achievement_progress;
DROP TABLE achievement_match_jobs;
