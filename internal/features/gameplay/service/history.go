package service

import (
	"context"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/emount4/udav-back/internal/core/apperror"
	"github.com/emount4/udav-back/internal/features/gameplay/domain"
	"github.com/google/uuid"
)

var (
	errHistoryCursor = apperror.New(apperror.InvalidInput, "INVALID_BATTLE_HISTORY_CURSOR", "Передайте cursor из ответа истории матчей")
	errHistoryLimit  = apperror.New(apperror.InvalidInput, "INVALID_BATTLE_HISTORY_LIMIT", "Поле limit должно быть целым числом от 1 до 100")
)

type History struct {
	store domain.HistoryStore
}

func NewHistory(store domain.HistoryStore) *History { return &History{store: store} }

func (h *History) Page(ctx context.Context, userID, cursor, rawLimit string) ([]domain.HistoryEntry, *string, error) {
	limit := 20
	if rawLimit != "" {
		var err error
		limit, err = strconv.Atoi(rawLimit)
		if err != nil || limit < 1 || limit > 100 {
			return nil, nil, errHistoryLimit
		}
	}
	var before *domain.HistoryPosition
	if cursor != "" {
		position, err := decodeHistoryCursor(cursor)
		if err != nil {
			return nil, nil, err
		}
		before = &position
	}
	entries, err := h.store.History(ctx, userID, before, limit+1)
	if err != nil {
		return nil, nil, fmt.Errorf("read battle history: %w", err)
	}
	if len(entries) <= limit {
		return entries, nil, nil
	}
	last := entries[limit-1]
	// Cursor хранит точность PostgreSQL, даже когда время в ответе округлено до миллисекунд.
	next := base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(last.FinishedAt.UnixMicro(), 10) + "/" + last.ID))
	return entries[:limit], &next, nil
}

func decodeHistoryCursor(cursor string) (domain.HistoryPosition, error) {
	if len(cursor) > 80 {
		return domain.HistoryPosition{}, errHistoryCursor
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(cursor)
	if err != nil {
		return domain.HistoryPosition{}, errHistoryCursor
	}
	stamp, rawID, ok := strings.Cut(string(decoded), "/")
	microseconds, timeErr := strconv.ParseInt(stamp, 10, 64)
	id, idErr := uuid.Parse(rawID)
	finishedAt := time.UnixMicro(microseconds).UTC()
	if !ok || timeErr != nil || idErr != nil || rawID != id.String() || finishedAt.Year() < 1 || finishedAt.Year() > 9999 {
		return domain.HistoryPosition{}, errHistoryCursor
	}
	return domain.HistoryPosition{FinishedAt: finishedAt, BattleID: id.String()}, nil
}
