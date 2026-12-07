package postgres

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/emount4/udav-back/internal/features/gameplay/domain"
)

func (s *Matches) Leaderboard(ctx context.Context, userID string, after *domain.LeaderboardPosition, limit int) (domain.LeaderboardPage, error) {
	// Страница и своё место считаются в одном снимке, чтобы обновления рейтинга не разошлись в ответе.
	const query = `
		WITH board AS (
			SELECT id, rating FROM users
			WHERE $2::integer IS NULL OR rating < $2 OR (rating = $2 AND id > $3::uuid)
			ORDER BY rating DESC, id LIMIT $4
		), prefix AS (
			SELECT count(*) AS size FROM users
			WHERE $2::integer IS NOT NULL AND (rating > $2 OR (rating = $2 AND id <= $3::uuid))
		), page AS (
			SELECT board.*, prefix.size + row_number() OVER (ORDER BY rating DESC, id) AS rank FROM board CROSS JOIN prefix
		), own AS (
			SELECT me.id, me.rating, 1 + (SELECT count(*) FROM users u
				WHERE u.rating > me.rating OR (u.rating = me.rating AND u.id < me.id)) AS rank
			FROM users me WHERE me.id = $1::uuid
		), cards AS (
			SELECT r.id, r.rank, r.self, jsonb_build_object('userId', r.id, 'rating', r.rating, 'rank', r.rank,
				'name', u.name, 'avatarAssetId', u.avatar_asset_id, 'uploaded', a.id IS NOT NULL) AS card
			FROM (SELECT page.*, false AS self FROM page UNION ALL SELECT own.*, true FROM own) r
			JOIN users u ON u.id = r.id
			LEFT JOIN avatar_uploads a ON a.id = u.avatar_asset_id AND a.user_id = u.id AND a.confirmed_at IS NOT NULL
		)
		SELECT COALESCE(jsonb_agg(card ORDER BY rank) FILTER (WHERE NOT self), '[]'::jsonb),
			(SELECT card FROM cards WHERE self) FROM cards`
	var rating *int
	var id *string
	if after != nil {
		rating, id = &after.Rating, &after.UserID
	}
	var items, own []byte
	if err := s.query.QueryRow(ctx, query, userID, rating, id, limit).Scan(&items, &own); err != nil {
		return domain.LeaderboardPage{}, fmt.Errorf("select leaderboard: %w", err)
	}
	type card struct {
		storedPlayerProfile
		UserID string `json:"userId"`
		Rank   int64  `json:"rank"`
		Rating int    `json:"rating"`
	}
	var rows []card
	if err := json.Unmarshal(items, &rows); err != nil {
		return domain.LeaderboardPage{}, fmt.Errorf("decode leaderboard rows: %w", err)
	}
	var self card
	if err := json.Unmarshal(own, &self); err != nil {
		return domain.LeaderboardPage{}, fmt.Errorf("decode own leaderboard position: %w", err)
	}
	page := domain.LeaderboardPage{Items: make([]domain.LeaderboardEntry, 0, len(rows)), Self: domain.LeaderboardEntry{
		UserID: self.UserID, Rating: self.Rating, Rank: self.Rank, PlayerProfile: self.publicProfile(),
	}}
	for _, row := range rows {
		page.Items = append(page.Items, domain.LeaderboardEntry{UserID: row.UserID, Rating: row.Rating, Rank: row.Rank, PlayerProfile: row.publicProfile()})
	}
	return page, nil
}
