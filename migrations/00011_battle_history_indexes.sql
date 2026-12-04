-- +goose Up
CREATE INDEX battle_result_players_history_idx ON battle_result_players (user_id, battle_id);
CREATE INDEX battle_results_finished_idx ON battle_results (finished_at DESC, battle_id DESC);

-- +goose Down
DROP INDEX battle_results_finished_idx;
DROP INDEX battle_result_players_history_idx;
