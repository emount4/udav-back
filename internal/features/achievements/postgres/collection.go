package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/emount4/udav-back/internal/core/db"
	"github.com/emount4/udav-back/internal/features/achievements/domain"
)

func (s *Store) Collection(ctx context.Context, userID string) (domain.Collection, error) {
	const query = `SELECT COALESCE(p.played,0),COALESCE(p.wins,0),COALESCE(p.losses,0),COALESCE(p.ranked_played,0),COALESCE(p.opponents,0),
		COALESCE(p.activity,'{}'::jsonb),
		COALESCE((SELECT jsonb_object_agg(achievement_id,unlocked_at) FROM achievement_unlocks WHERE user_id=u.id),'{}'::jsonb),
		COALESCE(v.achievement_ids,ARRAY[]::text[]),COALESCE(v.version,1)
		FROM users u LEFT JOIN achievement_progress p ON p.user_id=u.id
		LEFT JOIN achievement_showcases v ON v.user_id=u.id WHERE u.id=$1::uuid`
	var collection domain.Collection
	var activity, unlocks []byte
	p := &collection.Progress
	err := s.query.QueryRow(ctx, query, userID).Scan(&p.Played, &p.Wins, &p.Losses, &p.RankedPlayed, &p.Opponents,
		&activity, &unlocks, &collection.Showcase.AchievementIDs, &collection.Showcase.Version)
	if err != nil {
		return domain.Collection{}, fmt.Errorf("read achievement collection: %w", err)
	}
	if err := json.Unmarshal(activity, &collection.Activity); err != nil {
		return domain.Collection{}, fmt.Errorf("decode collection activity: %w", err)
	}
	if err := json.Unmarshal(unlocks, &collection.Unlocks); err != nil {
		return domain.Collection{}, fmt.Errorf("decode unlocked achievements: %w", err)
	}
	return collection, nil
}

func (s *Store) SaveShowcase(ctx context.Context, userID string, requested domain.Showcase) (domain.Showcase, error) {
	var saved domain.Showcase
	err := s.tx.WithinTx(ctx, func(tx db.DBTX) error {
		if len(requested.AchievementIDs) == 3 {
			// Общая блокировка не даёт пропустить десятую награду при одновременной выдаче из матча и витрины.
			if _, _, err := lockProgress(ctx, tx, userID); err != nil {
				return err
			}
		}
		const initialize = `INSERT INTO achievement_showcases(user_id,achievement_ids,version) VALUES ($1::uuid,'{}',1) ON CONFLICT DO NOTHING`
		if _, err := tx.Exec(ctx, initialize, userID); err != nil {
			return fmt.Errorf("initialize achievement showcase: %w", err)
		}
		const lock = `SELECT version FROM achievement_showcases WHERE user_id=$1::uuid FOR UPDATE`
		var version int64
		if err := tx.QueryRow(ctx, lock, userID).Scan(&version); err != nil {
			return fmt.Errorf("lock achievement showcase: %w", err)
		}
		if version != requested.Version {
			return domain.ErrShowcaseVersion
		}
		const owned = `SELECT count(*) FROM achievement_unlocks WHERE user_id=$1::uuid AND achievement_id=ANY($2::text[])`
		var count int
		if err := tx.QueryRow(ctx, owned, userID, requested.AchievementIDs).Scan(&count); err != nil {
			return fmt.Errorf("verify showcase achievements: %w", err)
		}
		if count != len(requested.AchievementIDs) {
			return domain.ErrShowcaseLocked
		}
		const update = `UPDATE achievement_showcases SET achievement_ids=$2,version=version+1 WHERE user_id=$1::uuid RETURNING achievement_ids,version`
		if err := tx.QueryRow(ctx, update, userID, requested.AchievementIDs).Scan(&saved.AchievementIDs, &saved.Version); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return domain.ErrShowcaseVersion
			}
			return fmt.Errorf("update achievement showcase: %w", err)
		}
		if len(saved.AchievementIDs) == 3 {
			if err := grantAchievements(ctx, tx, userID, []string{domain.FullShowcase}, time.Now().UTC()); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return domain.Showcase{}, fmt.Errorf("save achievement showcase: %w", err)
	}
	return saved, nil
}
