package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/emount4/udav-back/internal/features/gameplay/domain"
)

type historyStub struct {
	entries []domain.HistoryEntry
	before  *domain.HistoryPosition
}

func (s *historyStub) History(_ context.Context, _ string, before *domain.HistoryPosition, limit int) ([]domain.HistoryEntry, error) {
	s.before = before
	return s.entries[:min(len(s.entries), limit)], nil
}

func TestHistoryCursorPreservesTimestampAndID(t *testing.T) {
	const firstID = "20c28157-6cf3-4f57-8d76-3786dcb71b01"
	const secondID = "10c28157-6cf3-4f57-8d76-3786dcb71b01"
	finished := time.Date(2026, 12, 4, 12, 0, 0, 123456000, time.UTC)
	store := &historyStub{entries: []domain.HistoryEntry{{ID: firstID, FinishedAt: finished}, {ID: secondID, FinishedAt: finished}}}
	history := NewHistory(store)
	items, next, err := history.Page(t.Context(), "user", "", "1")
	if err != nil || len(items) != 1 || items[0].ID != firstID || next == nil || store.before != nil {
		t.Fatalf("first page: %+v, %v, %v", items, next, err)
	}
	store.entries = store.entries[1:]
	items, end, err := history.Page(t.Context(), "user", *next, "1")
	if err != nil || len(items) != 1 || items[0].ID != secondID || end != nil {
		t.Fatalf("second page: %+v, %v, %v", items, end, err)
	}
	if store.before == nil || store.before.BattleID != firstID || !store.before.FinishedAt.Equal(finished) {
		t.Fatalf("cursor lost timestamp precision or battle ID: %+v", store.before)
	}
	if _, _, err := history.Page(t.Context(), "user", "invalid!", "1"); !errors.Is(err, errHistoryCursor) {
		t.Fatalf("invalid cursor: %v", err)
	}
}
