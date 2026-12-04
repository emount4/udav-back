package domain

import (
	"context"
	"time"
)

type RefreshSession struct {
	ID, UserID, Client, Name string
	Rating                   int
	ExpiresAt                time.Time
	Revoked, Used            bool
	CurrentHash              []byte
	AttemptSourceHash        []byte
	AttemptAt                *time.Time
}

type SessionChange struct {
	Revoke       bool
	NewTokenHash []byte
	Client       string
}

type SessionRepository interface {
	// MutateRefresh блокирует сессию до чтения состояния и фиксирует изменение по решению callback.
	MutateRefresh(ctx context.Context, tokenHash, keyHash []byte, decide func(RefreshSession) (SessionChange, error)) error
}
