package domain

import (
	"context"
	"time"
)

type HistoryPosition struct {
	FinishedAt time.Time
	BattleID   string
}

type HistoryOpponent struct {
	UserID string `json:"userId"`
	PlayerProfile
}

type HistoryEntry struct {
	ID          string            `json:"id"`
	Game        string            `json:"game"`
	Mode        string            `json:"mode"`
	Outcome     string            `json:"outcome"`
	Score       float64           `json:"score"`
	RatingDelta int               `json:"ratingDelta"`
	Opponent    *HistoryOpponent  `json:"opponent"`
	Opponents   []HistoryOpponent `json:"opponents"`
	FinishedAt  time.Time         `json:"-"`
}

type HistoryStore interface {
	History(ctx context.Context, userID string, before *HistoryPosition, limit int) ([]HistoryEntry, error)
}
