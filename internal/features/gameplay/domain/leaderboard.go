package domain

import "context"

type LeaderboardPosition struct {
	Rating int
	UserID string
}

type LeaderboardEntry struct {
	UserID string `json:"userId"`
	PlayerProfile
	Rating int   `json:"rating"`
	Rank   int64 `json:"rank"`
}

type LeaderboardPage struct {
	Items      []LeaderboardEntry `json:"items"`
	Self       LeaderboardEntry   `json:"self"`
	NextCursor *string            `json:"nextCursor"`
}

type LeaderboardStore interface {
	Leaderboard(ctx context.Context, userID string, after *LeaderboardPosition, limit int) (LeaderboardPage, error)
}
