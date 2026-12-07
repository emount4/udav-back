package service

import (
	"context"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"

	"github.com/emount4/udav-back/internal/core/apperror"
	"github.com/emount4/udav-back/internal/features/gameplay/domain"
	"github.com/google/uuid"
)

var (
	errLeaderboardLimit  = apperror.New(apperror.InvalidInput, "INVALID_LEADERBOARD_LIMIT", "Поле limit должно быть целым числом от 1 до 100")
	errLeaderboardCursor = apperror.New(apperror.InvalidInput, "INVALID_LEADERBOARD_CURSOR", "Передайте cursor из ответа таблицы лидеров")
)

type Leaderboard struct{ store domain.LeaderboardStore }

func NewLeaderboard(store domain.LeaderboardStore) *Leaderboard { return &Leaderboard{store: store} }

func (l *Leaderboard) Page(ctx context.Context, userID, cursor, rawLimit string) (domain.LeaderboardPage, error) {
	limit := 20
	if rawLimit != "" {
		var err error
		limit, err = strconv.Atoi(rawLimit)
		if err != nil || limit < 1 || limit > 100 {
			return domain.LeaderboardPage{}, errLeaderboardLimit
		}
	}
	var after *domain.LeaderboardPosition
	if cursor != "" {
		var err error
		after, err = leaderboardCursor(cursor)
		if err != nil {
			return domain.LeaderboardPage{}, err
		}
	}
	page, err := l.store.Leaderboard(ctx, userID, after, limit+1)
	if err != nil {
		return domain.LeaderboardPage{}, fmt.Errorf("read leaderboard: %w", err)
	}
	if len(page.Items) > limit {
		last := page.Items[limit-1]
		next := base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(last.Rating) + "/" + last.UserID))
		page.NextCursor = &next
		page.Items = page.Items[:limit]
	}
	return page, nil
}

func leaderboardCursor(cursor string) (*domain.LeaderboardPosition, error) {
	if len(cursor) > 64 {
		return nil, errLeaderboardCursor
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(cursor)
	if err != nil {
		return nil, errLeaderboardCursor
	}
	score, rawID, ok := strings.Cut(string(decoded), "/")
	rating, ratingErr := strconv.ParseUint(score, 10, 31)
	id, idErr := uuid.Parse(rawID)
	if !ok || idErr != nil || ratingErr != nil || rawID != id.String() {
		return nil, errLeaderboardCursor
	}
	return &domain.LeaderboardPosition{Rating: int(rating), UserID: id.String()}, nil
}
