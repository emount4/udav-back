package domain

import (
	"context"
	"errors"
)

var ErrPlayerBusy = errors.New("battle participant is already reserved")
var ErrRosterChanged = errors.New("battle roster is incomplete or changed")

type MatchStore interface {
	ActiveBattle(ctx context.Context, userID string) (string, error)
	Reserve(ctx context.Context, id string, playerIDs []string) error
	Release(ctx context.Context, id string) error
	Finalize(ctx context.Context, id string, candidate BattleResult) (BattleResult, error)
	RecoverInterrupted(ctx context.Context) error
	PendingFinals(ctx context.Context) ([]BattleResult, error)
	MarkFinalPublished(ctx context.Context, id string) error
}
