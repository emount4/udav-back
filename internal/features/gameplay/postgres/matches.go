package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/emount4/udav-back/internal/core/db"
	"github.com/emount4/udav-back/internal/features/gameplay/domain"
)

type Matches struct {
	query     db.DBTX
	tx        db.Transactor
	runtimeID string
}

func NewMatches(query db.DBTX, tx db.Transactor, runtimeID string) *Matches {
	return &Matches{query: query, tx: tx, runtimeID: runtimeID}
}

func (s *Matches) ActiveBattle(ctx context.Context, userID string) (string, error) {
	const active = `SELECT p.battle_id::text FROM battle_active_players p JOIN battle_rooms r ON r.id=p.battle_id
		WHERE p.user_id=$1::uuid AND r.runtime_id=$2::uuid AND r.status='active' AND r.expires_at>clock_timestamp()`
	var id string
	if err := s.query.QueryRow(ctx, active, userID, s.runtimeID).Scan(&id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil
		}
		return "", fmt.Errorf("find active battle: %w", err)
	}
	return id, nil
}

func (s *Matches) Reserve(ctx context.Context, id string, playerIDs []string) error {
	err := s.tx.WithinTx(ctx, func(tx db.DBTX) error {
		const lock = `SELECT id::text FROM battle_rooms
			WHERE id=$1::uuid AND runtime_id=$2::uuid AND status IN ('waiting','active')
			AND expires_at > clock_timestamp() FOR UPDATE`
		var found string
		err := tx.QueryRow(ctx, lock, id, s.runtimeID).Scan(&found)
		if errors.Is(err, sql.ErrNoRows) {
			return domain.ErrRoomNotFound
		}
		if err != nil {
			return fmt.Errorf("lock startable battle: %w", err)
		}
		// Вход блокирует ту же строку. Состав читается после получения блокировки.
		const roster = `SELECT r.capacity, ` + battleRoster + ` FROM battle_rooms r WHERE r.id=$1::uuid`
		var capacity int
		var seated []string
		if err := tx.QueryRow(ctx, roster, id).Scan(&capacity, &seated); err != nil {
			return fmt.Errorf("read battle roster for reservation: %w", err)
		}
		if len(seated) != capacity || !slices.Equal(seated, playerIDs) {
			return domain.ErrRosterChanged
		}
		// Порядок по UUID одинаков для комнат с пересекающимся составом.
		const reserve = `INSERT INTO battle_active_players(user_id,battle_id)
			SELECT user_id,battle_id FROM battle_participants WHERE battle_id=$1::uuid
			ORDER BY user_id ON CONFLICT (user_id) DO NOTHING`
		if _, err := tx.Exec(ctx, reserve, id); err != nil {
			return fmt.Errorf("reserve battle players: %w", err)
		}
		var seats int
		const count = `SELECT count(*) FROM battle_active_players WHERE battle_id=$1::uuid`
		if err := tx.QueryRow(ctx, count, id).Scan(&seats); err != nil {
			return fmt.Errorf("count reserved battle players: %w", err)
		}
		if seats != capacity {
			return domain.ErrPlayerBusy
		}
		updated, err := tx.Exec(ctx, `UPDATE battle_rooms SET status='active' WHERE id=$1::uuid AND expires_at > clock_timestamp()`, id)
		if err != nil {
			return fmt.Errorf("mark battle active: %w", err)
		}
		if updated.RowsAffected() == 0 {
			return domain.ErrRoomNotFound
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("reserve battle: %w", err)
	}
	return nil
}

func (s *Matches) Release(ctx context.Context, id string) error {
	err := s.tx.WithinTx(ctx, func(tx db.DBTX) error {
		const reset = `UPDATE battle_rooms SET status='waiting' WHERE id=$1::uuid AND runtime_id=$2::uuid AND status='active'`
		changed, err := tx.Exec(ctx, reset, id, s.runtimeID)
		if err != nil {
			return fmt.Errorf("reset battle countdown: %w", err)
		}
		if changed.RowsAffected() == 0 {
			return nil
		}
		return releasePlayers(ctx, tx, id)
	})
	if err != nil {
		return fmt.Errorf("release battle: %w", err)
	}
	return nil
}

func releasePlayers(ctx context.Context, tx db.DBTX, id string) error {
	if _, err := tx.Exec(ctx, `DELETE FROM battle_active_players WHERE battle_id=$1::uuid`, id); err != nil {
		return fmt.Errorf("release battle players: %w", err)
	}
	return nil
}

func (s *Matches) Finalize(ctx context.Context, id string, candidate domain.BattleResult) (domain.BattleResult, error) {
	var result domain.BattleResult
	err := s.tx.WithinTx(ctx, func(tx db.DBTX) error {
		const lock = `SELECT game,rules_version,mode FROM battle_rooms WHERE id=$1::uuid AND runtime_id IS NOT NULL FOR UPDATE`
		result = candidate
		if err := tx.QueryRow(ctx, lock, id).Scan(&result.Game, &result.RulesVersion, &result.Mode); err != nil {
			return fmt.Errorf("lock battle for finalization: %w", err)
		}
		const saved = `SELECT payload FROM battle_results WHERE battle_id=$1::uuid`
		var payload []byte
		err := tx.QueryRow(ctx, saved, id).Scan(&payload)
		if err == nil {
			result, err = decodeFinal(payload)
			return err
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("read existing battle result: %w", err)
		}
		result.ResultID = id
		rankedWin := result.Mode == domain.ModeRanked && result.Outcome.Outcome == "win"
		if result.Mode == domain.ModeRanked && (rankedWin || result.Outcome.Outcome == "draw") {
			// Два одновременных финала не должны фиксировать разных лидеров по частично обновлённому рейтингу.
			const lockLeaderboard = `SELECT pg_advisory_xact_lock(hashtextextended('udav:ranked-finish',0))`
			if _, err := tx.Exec(ctx, lockLeaderboard); err != nil {
				return fmt.Errorf("lock ranked battle finalization: %w", err)
			}
		}
		result.Players, err = readFinalPlayers(ctx, tx, id, candidate.Players, rankedWin)
		if err != nil {
			return err
		}
		if result.Outcome.Outcome == "win" && (result.WinnerID == nil || !slices.ContainsFunc(result.Players, func(player domain.BattleScore) bool {
			return player.UserID == *result.WinnerID
		})) {
			return fmt.Errorf("finalize battle: winner is not a participant")
		}
		if rankedWin {
			domain.TransferRating(result.Players, *result.WinnerID)
			if err := writeRatings(ctx, tx, result.Players); err != nil {
				return err
			}
		}
		return storeFinal(ctx, tx, result)
	})
	if err != nil {
		return domain.BattleResult{}, fmt.Errorf("finalize battle: %w", err)
	}
	return result, nil
}

func readFinalPlayers(ctx context.Context, tx db.DBTX, id string, scores []domain.BattleScore, lockRatings bool) ([]domain.BattleScore, error) {
	query := `SELECT p.user_id::text, u.rating, u.name, u.avatar_asset_id::text, a.id IS NOT NULL, p.seat
		FROM battle_participants p JOIN users u ON u.id=p.user_id
		LEFT JOIN avatar_uploads a ON a.id = u.avatar_asset_id AND a.user_id = u.id AND a.confirmed_at IS NOT NULL
		WHERE p.battle_id=$1::uuid ORDER BY u.id`
	if lockRatings {
		// Рейтинги блокируем в порядке ID, а итог возвращаем в порядке мест комнаты.
		query += ` FOR UPDATE OF u`
	}
	rows, err := tx.Query(ctx, query, id)
	if err != nil {
		return nil, fmt.Errorf("read battle participants: %w", err)
	}
	defer rows.Close()
	byUser := make(map[string]float64, len(scores))
	for _, score := range scores {
		byUser[score.UserID] = score.Score
	}
	seated := make(map[int]domain.BattleScore)
	var seats []int
	for rows.Next() {
		var player domain.BattleScore
		var profile storedPlayerProfile
		var seat int
		if err := rows.Scan(&player.UserID, &player.RatingBefore, &profile.Name, &profile.AvatarAssetID, &profile.Uploaded, &seat); err != nil {
			return nil, fmt.Errorf("scan battle participant: %w", err)
		}
		player.PlayerProfile = profile.publicProfile()
		player.Score = byUser[player.UserID]
		player.RatingAfter = player.RatingBefore
		seated[seat] = player
		seats = append(seats, seat)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate battle participants: %w", err)
	}
	if len(seats) == 0 {
		return nil, fmt.Errorf("read battle participants: empty roster")
	}
	slices.Sort(seats)
	players := make([]domain.BattleScore, 0, len(seats))
	for _, seat := range seats {
		players = append(players, seated[seat])
	}
	return players, nil
}

func writeRatings(ctx context.Context, tx db.DBTX, players []domain.BattleScore) error {
	const update = `UPDATE users SET rating=$2 WHERE id=$1::uuid`
	for _, player := range players {
		if player.RatingDelta == 0 {
			continue
		}
		if _, err := tx.Exec(ctx, update, player.UserID, player.RatingAfter); err != nil {
			return fmt.Errorf("update battle participant rating: %w", err)
		}
	}
	return nil
}

func storeFinal(ctx context.Context, tx db.DBTX, result domain.BattleResult) error {
	body, err := json.Marshal(result)
	if err != nil {
		return fmt.Errorf("encode battle result: %w", err)
	}
	id := result.ResultID
	const save = `INSERT INTO battle_results(battle_id,finished_at,payload) VALUES ($1::uuid,$2,$3::jsonb)`
	if _, err := tx.Exec(ctx, save, id, result.FinishedAt, body); err != nil {
		return fmt.Errorf("insert battle result: %w", err)
	}
	const player = `INSERT INTO battle_result_players(battle_id,user_id,score,rating_before,rating_after)
		VALUES ($1::uuid,$2::uuid,$3,$4,$5)`
	for _, score := range result.Players {
		if _, err := tx.Exec(ctx, player, id, score.UserID, score.Score, score.RatingBefore, score.RatingAfter); err != nil {
			return fmt.Errorf("insert battle player result: %w", err)
		}
		if metrics, ok := result.Shake[score.UserID]; ok {
			const details = `INSERT INTO battle_shake_metrics(battle_id,user_id,elapsed_ms,peak_progress,max_deficit,full_at_ms,accepted_strokes)
				VALUES ($1::uuid,$2::uuid,$3,$4,$5,$6,$7)`
			if _, err := tx.Exec(ctx, details, id, score.UserID, metrics.ElapsedMS, metrics.PeakProgress, metrics.MaxDeficit, metrics.FullAtMS, metrics.AcceptedStrokes); err != nil {
				return fmt.Errorf("insert shake achievement metrics: %w", err)
			}
		}
	}
	if result.Outcome.Outcome == "win" || result.Outcome.Outcome == "draw" {
		// Место в рейтинге фиксируем после пересчёта очков, пока итог и рейтинг видны в одной транзакции.
		const job = `INSERT INTO achievement_match_jobs(battle_id,finished_at,leader_id)
			VALUES ($1::uuid,$2,CASE WHEN $3::boolean THEN (SELECT id FROM users ORDER BY rating DESC,id LIMIT 1) END)`
		if _, err := tx.Exec(ctx, job, id, result.FinishedAt, result.Mode == domain.ModeRanked); err != nil {
			return fmt.Errorf("enqueue battle achievement progress: %w", err)
		}
	}
	const event = `INSERT INTO battle_outbox(battle_id,event_type,payload) VALUES ($1::uuid,'battle.finished',$2::jsonb)`
	if _, err := tx.Exec(ctx, event, id, body); err != nil {
		return fmt.Errorf("insert battle outbox event: %w", err)
	}
	status := "finished"
	if result.Outcome.Outcome == "canceled" {
		status = "canceled"
	}
	if _, err := tx.Exec(ctx, `UPDATE battle_rooms SET status=$2 WHERE id=$1::uuid`, id, status); err != nil {
		return fmt.Errorf("mark battle terminal: %w", err)
	}
	return releasePlayers(ctx, tx, id)
}

func (s *Matches) RecoverInterrupted(ctx context.Context) error {
	for {
		ids, err := s.interruptedIDs(ctx)
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		for _, id := range ids {
			result := domain.BattleResult{Outcome: domain.Outcome{Outcome: "canceled"}, FinishReason: "server_restart", FinishedAt: time.Now().UTC()}
			if _, err := s.Finalize(ctx, id, result); err != nil {
				return fmt.Errorf("recover interrupted battle: %w", err)
			}
		}
	}
}

func (s *Matches) interruptedIDs(ctx context.Context) ([]string, error) {
	const query = `SELECT id::text FROM battle_rooms WHERE runtime_id IS NOT NULL AND runtime_id<>$1::uuid
		AND status IN ('waiting','active') ORDER BY id LIMIT 100`
	rows, err := s.query.Query(ctx, query, s.runtimeID)
	if err != nil {
		return nil, fmt.Errorf("query interrupted battles: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan interrupted battle: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate interrupted battles: %w", err)
	}
	return ids, nil
}

func (s *Matches) PendingFinals(ctx context.Context) ([]domain.BattleResult, error) {
	const query = `SELECT payload FROM battle_outbox WHERE published_at IS NULL ORDER BY created_at,battle_id LIMIT 100`
	rows, err := s.query.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("query pending battle finals: %w", err)
	}
	defer rows.Close()
	var results []domain.BattleResult
	for rows.Next() {
		var body []byte
		if err := rows.Scan(&body); err != nil {
			return nil, fmt.Errorf("scan battle outbox: %w", err)
		}
		result, err := decodeFinal(body)
		if err != nil {
			return nil, err
		}
		results = append(results, result)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate battle outbox: %w", err)
	}
	return results, nil
}

func (s *Matches) MarkFinalPublished(ctx context.Context, id string) error {
	const query = `UPDATE battle_outbox SET published_at=clock_timestamp() WHERE battle_id=$1::uuid AND published_at IS NULL`
	if _, err := s.query.Exec(ctx, query, id); err != nil {
		return fmt.Errorf("mark battle final published: %w", err)
	}
	return nil
}

func decodeFinal(body []byte) (domain.BattleResult, error) {
	var result domain.BattleResult
	if err := json.Unmarshal(body, &result); err != nil {
		return domain.BattleResult{}, fmt.Errorf("decode battle final: %w", err)
	}
	return result, nil
}
