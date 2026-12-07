-- +goose Up
ALTER TABLE achievement_progress ADD COLUMN activity jsonb NOT NULL DEFAULT '{}'::jsonb;
ALTER TABLE achievement_match_jobs ADD COLUMN details_processed_at timestamptz,
    ADD COLUMN leader_id uuid REFERENCES users(id) ON DELETE SET NULL;
CREATE INDEX achievement_match_jobs_details_idx ON achievement_match_jobs (finished_at, battle_id) WHERE details_processed_at IS NULL;

CREATE TABLE battle_shake_metrics (
    battle_id uuid NOT NULL,
    user_id uuid NOT NULL,
    elapsed_ms bigint NOT NULL CHECK (elapsed_ms >= 0),
    peak_progress double precision NOT NULL CHECK (peak_progress BETWEEN 0 AND 100),
    max_deficit double precision NOT NULL CHECK (max_deficit BETWEEN 0 AND 100),
    full_at_ms bigint CHECK (full_at_ms BETWEEN 1 AND elapsed_ms),
    accepted_strokes integer NOT NULL CHECK (accepted_strokes >= 0),
    PRIMARY KEY (battle_id, user_id),
    FOREIGN KEY (battle_id, user_id) REFERENCES battle_result_players(battle_id, user_id) ON DELETE CASCADE
);

-- Из сохранённых итогов можно подтвердить текущего лидера, позиции в прошлом не восстановить.
UPDATE achievement_match_jobs SET leader_id = (SELECT id FROM users ORDER BY rating DESC, id LIMIT 1)
WHERE battle_id = (SELECT job.battle_id FROM achievement_match_jobs job JOIN battle_rooms room ON room.id = job.battle_id
    WHERE room.mode = 'ranked' ORDER BY job.finished_at DESC, job.battle_id DESC LIMIT 1);

INSERT INTO achievement_unlocks (user_id, achievement_id, unlocked_at)
SELECT user_id, 'full-showcase', clock_timestamp() FROM achievement_showcases WHERE cardinality(achievement_ids) = 3
ON CONFLICT DO NOTHING;

INSERT INTO achievement_unlocks (user_id, achievement_id, unlocked_at)
SELECT user_id, 'unlocked-10', clock_timestamp() FROM achievement_unlocks WHERE achievement_id <> 'unlocked-10'
GROUP BY user_id HAVING count(*) >= 10 ON CONFLICT DO NOTHING;

-- +goose Down
DROP TABLE battle_shake_metrics;
DROP INDEX achievement_match_jobs_details_idx;
ALTER TABLE achievement_match_jobs DROP COLUMN leader_id, DROP COLUMN details_processed_at;
ALTER TABLE achievement_progress DROP COLUMN activity;
