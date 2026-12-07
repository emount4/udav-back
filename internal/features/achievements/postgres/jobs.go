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
	"github.com/emount4/udav-back/internal/features/achievements/domain"
	gameplay "github.com/emount4/udav-back/internal/features/gameplay/domain"
)

type Store struct {
	query db.DBTX
	tx    db.Transactor
}

func NewStore(query db.DBTX, tx db.Transactor) *Store { return &Store{query: query, tx: tx} }

func (s *Store) ProcessNext(ctx context.Context, evaluate func(domain.Progress, domain.Activity, domain.MatchFacts) (domain.Activity, []string)) (bool, error) {
	var processed bool
	err := s.tx.WithinTx(ctx, func(tx db.DBTX) error {
		const next = `SELECT job.battle_id::text, job.finished_at, COALESCE(r.payload->>'winnerId',''),
			COALESCE(r.payload->>'mode' = 'ranked',false), COALESCE(r.payload->>'finishReason',''),
			job.processed_at IS NOT NULL, COALESCE(job.leader_id::text,'')
			FROM achievement_match_jobs job JOIN battle_results r ON r.battle_id = job.battle_id
			WHERE job.details_processed_at IS NULL ORDER BY job.finished_at, job.battle_id LIMIT 1 FOR UPDATE OF job`
		var battleID, winnerID, reason, leaderID string
		var finishedAt time.Time
		var ranked, counted bool
		err := tx.QueryRow(ctx, next).Scan(&battleID, &finishedAt, &winnerID, &ranked, &reason, &counted, &leaderID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("select pending achievement match: %w", err)
		}
		playerIDs, players, err := readPlayers(ctx, tx, battleID)
		if err != nil {
			return err
		}
		ids := slices.Clone(playerIDs)
		if leaderID != "" && !slices.Contains(ids, leaderID) {
			ids = append(ids, leaderID)
			slices.Sort(ids)
		}
		ratingGap := duelRatingGap(playerIDs, players, winnerID, ranked)
		// Общий порядок участников позволяет обрабатывать разные матчи без обратного порядка блокировок.
		for _, userID := range ids {
			player, played := players[userID]
			if played && !counted {
				if err := updatePlayerProgress(ctx, tx, userID, playerIDs, winnerID, ranked); err != nil {
					return err
				}
			}
			// Старые задачи пересчитывают новые правила, сохраняя уже обработанные счётчики.
			progress, activity, err := lockProgress(ctx, tx, userID)
			if err != nil {
				return err
			}
			facts := domain.MatchFacts{Played: played, Won: played && winnerID == userID, Lost: played && winnerID != "" && winnerID != userID,
				FinishedAt: finishedAt, FinishReason: reason, FirstOnBoard: leaderID == userID, RatingGap: ratingGap, Shake: player.shake}
			updated, achievements := evaluate(progress, activity, facts)
			if err := saveActivity(ctx, tx, userID, updated); err != nil {
				return err
			}
			if err := grantAchievements(ctx, tx, userID, achievements, finishedAt); err != nil {
				return err
			}
		}
		const mark = `UPDATE achievement_match_jobs SET processed_at=COALESCE(processed_at,clock_timestamp()),
			details_processed_at=clock_timestamp() WHERE battle_id=$1::uuid`
		if _, err := tx.Exec(ctx, mark, battleID); err != nil {
			return fmt.Errorf("mark achievement match processed: %w", err)
		}
		processed = true
		return nil
	})
	if err != nil {
		return false, fmt.Errorf("process battle achievements: %w", err)
	}
	return processed, nil
}

type playerFacts struct {
	rating int
	shake  *gameplay.ShakeMetrics
}

func readPlayers(ctx context.Context, tx db.DBTX, battleID string) ([]string, map[string]playerFacts, error) {
	const query = `SELECT p.user_id::text,p.rating_before,m.elapsed_ms,COALESCE(m.peak_progress,0),
		COALESCE(m.max_deficit,0),m.full_at_ms,COALESCE(m.accepted_strokes,0)
		FROM battle_result_players p LEFT JOIN battle_shake_metrics m USING (battle_id,user_id)
		WHERE p.battle_id=$1::uuid ORDER BY p.user_id`
	rows, err := tx.Query(ctx, query, battleID)
	if err != nil {
		return nil, nil, fmt.Errorf("read achievement match participants: %w", err)
	}
	defer rows.Close()
	players := make(map[string]playerFacts)
	var ids []string
	for rows.Next() {
		var id string
		var p playerFacts
		var elapsed *int64
		var shake gameplay.ShakeMetrics
		if err := rows.Scan(&id, &p.rating, &elapsed, &shake.PeakProgress, &shake.MaxDeficit, &shake.FullAtMS, &shake.AcceptedStrokes); err != nil {
			return nil, nil, fmt.Errorf("scan achievement match participant: %w", err)
		}
		if elapsed != nil {
			shake.ElapsedMS = *elapsed
			p.shake = &shake
		}
		players[id] = p
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("iterate achievement match participants: %w", err)
	}
	return ids, players, nil
}

func duelRatingGap(ids []string, players map[string]playerFacts, winnerID string, ranked bool) int {
	if !ranked || len(ids) != 2 || winnerID == "" {
		return 0
	}
	for _, id := range ids {
		if id != winnerID {
			return players[id].rating - players[winnerID].rating
		}
	}
	return 0
}

func updatePlayerProgress(ctx context.Context, tx db.DBTX, userID string, playerIDs []string, winnerID string, ranked bool) error {
	const rivals = `INSERT INTO achievement_opponents(user_id,opponent_id)
		SELECT $1::uuid, id::uuid FROM unnest($2::text[]) AS rivals(id) WHERE id <> $1::uuid::text ORDER BY id
		ON CONFLICT (user_id,opponent_id) DO NOTHING`
	newRivals, err := tx.Exec(ctx, rivals, userID, playerIDs)
	if err != nil {
		return fmt.Errorf("record achievement opponents: %w", err)
	}
	const increment = `INSERT INTO achievement_progress(user_id,played,wins,losses,ranked_played,opponents)
		VALUES ($1::uuid,1,$2::boolean::integer,$3::boolean::integer,$4::boolean::integer,$5)
		ON CONFLICT (user_id) DO UPDATE SET played=achievement_progress.played+1,
		wins=achievement_progress.wins+EXCLUDED.wins, losses=achievement_progress.losses+EXCLUDED.losses,
		ranked_played=achievement_progress.ranked_played+EXCLUDED.ranked_played, opponents=achievement_progress.opponents+EXCLUDED.opponents`
	if _, err := tx.Exec(ctx, increment, userID, winnerID == userID, winnerID != "" && winnerID != userID, ranked, newRivals.RowsAffected()); err != nil {
		return fmt.Errorf("increment achievement progress: %w", err)
	}
	return nil
}

func lockProgress(ctx context.Context, tx db.DBTX, userID string) (domain.Progress, domain.Activity, error) {
	const initialize = `INSERT INTO achievement_progress(user_id,played,wins,losses,ranked_played,opponents)
		VALUES ($1::uuid,0,0,0,0,0) ON CONFLICT DO NOTHING`
	if _, err := tx.Exec(ctx, initialize, userID); err != nil {
		return domain.Progress{}, domain.Activity{}, fmt.Errorf("initialize achievement progress: %w", err)
	}
	const lock = `SELECT played,wins,losses,ranked_played,opponents,activity FROM achievement_progress WHERE user_id=$1::uuid FOR UPDATE`
	var p domain.Progress
	var raw []byte
	if err := tx.QueryRow(ctx, lock, userID).Scan(&p.Played, &p.Wins, &p.Losses, &p.RankedPlayed, &p.Opponents, &raw); err != nil {
		return domain.Progress{}, domain.Activity{}, fmt.Errorf("lock achievement progress: %w", err)
	}
	var activity domain.Activity
	if err := json.Unmarshal(raw, &activity); err != nil {
		return domain.Progress{}, domain.Activity{}, fmt.Errorf("decode achievement activity: %w", err)
	}
	return p, activity, nil
}

func saveActivity(ctx context.Context, tx db.DBTX, userID string, activity domain.Activity) error {
	raw, err := json.Marshal(activity)
	if err != nil {
		return fmt.Errorf("encode achievement activity: %w", err)
	}
	const update = `UPDATE achievement_progress SET activity=$2::jsonb WHERE user_id=$1::uuid`
	if _, err := tx.Exec(ctx, update, userID, raw); err != nil {
		return fmt.Errorf("save achievement activity: %w", err)
	}
	return nil
}

func grantAchievements(ctx context.Context, tx db.DBTX, userID string, ids []string, at time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	const grant = `INSERT INTO achievement_unlocks(user_id,achievement_id,unlocked_at)
		SELECT $1::uuid, achievement_id, $3 FROM unnest($2::text[]) AS ids(achievement_id)
		ON CONFLICT (user_id,achievement_id) DO NOTHING`
	result, err := tx.Exec(ctx, grant, userID, ids, at)
	if err != nil {
		return fmt.Errorf("grant achievements: %w", err)
	}
	if result.RowsAffected() == 0 {
		return nil
	}
	// При подсчёте коллекции учитываем только остальные достижения.
	const collection = `INSERT INTO achievement_unlocks(user_id,achievement_id,unlocked_at)
		SELECT $1::uuid,$2,$3 FROM achievement_unlocks WHERE user_id=$1::uuid AND achievement_id<>$2
		HAVING count(*)>=10 ON CONFLICT (user_id,achievement_id) DO NOTHING`
	if _, err := tx.Exec(ctx, collection, userID, domain.UnlockedTen, at); err != nil {
		return fmt.Errorf("grant collection achievement: %w", err)
	}
	return nil
}
