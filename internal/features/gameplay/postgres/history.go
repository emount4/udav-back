package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/emount4/udav-back/internal/features/gameplay/domain"
)

func (s *Matches) History(ctx context.Context, userID string, before *domain.HistoryPosition, limit int) ([]domain.HistoryEntry, error) {
	const query = `
		WITH page AS (
			SELECT b.battle_id AS id, b.finished_at, b.payload, me.score, me.rating_delta
			FROM battle_result_players me JOIN battle_results b ON b.battle_id = me.battle_id
			WHERE me.user_id = $1::uuid
			  AND ($2::timestamptz IS NULL OR (b.finished_at, b.battle_id) < ($2::timestamptz, $3::uuid))
			ORDER BY b.finished_at DESC, b.battle_id DESC LIMIT $4
		)
		SELECT r.id::text, r.finished_at, r.payload, r.score, r.rating_delta,
			CASE WHEN r.payload->'players'->0 ? 'name' THEN '{}'::jsonb ELSE ` + battleProfiles + ` END
		FROM page r ORDER BY r.finished_at DESC, r.id DESC`
	var finishedAt *time.Time
	var id *string
	if before != nil {
		finishedAt, id = &before.FinishedAt, &before.BattleID
	}
	rows, err := s.query.Query(ctx, query, userID, finishedAt, id, limit)
	if err != nil {
		return nil, fmt.Errorf("select player battle history: %w", err)
	}
	defer rows.Close()
	entries := make([]domain.HistoryEntry, 0, limit)
	for rows.Next() {
		var entry domain.HistoryEntry
		var payload, profiles []byte
		if err := rows.Scan(&entry.ID, &entry.FinishedAt, &payload, &entry.Score, &entry.RatingDelta, &profiles); err != nil {
			return nil, fmt.Errorf("scan player battle history: %w", err)
		}
		result, err := decodeFinal(payload)
		if err != nil {
			return nil, err
		}
		fallback, err := decodePlayerProfiles(profiles)
		if err != nil {
			return nil, err
		}
		entry.Game, entry.Mode, entry.Outcome = result.Game, result.Mode, result.Outcome.Outcome
		if entry.Outcome == "win" && result.WinnerID != nil && *result.WinnerID != userID {
			entry.Outcome = "loss"
		}
		entry.Opponents = make([]domain.HistoryOpponent, 0, len(result.Players))
		for _, player := range result.Players {
			if player.UserID == userID {
				continue
			}
			profile := player.PlayerProfile
			if profile.Name == "" {
				// Старые итоги содержат только ID. Для них используем текущий публичный профиль.
				profile = fallback[player.UserID]
			}
			entry.Opponents = append(entry.Opponents, domain.HistoryOpponent{UserID: player.UserID, PlayerProfile: profile})
		}
		if len(entry.Opponents) == 1 {
			entry.Opponent = &entry.Opponents[0]
		}
		entries = append(entries, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate player battle history: %w", err)
	}
	return entries, nil
}
