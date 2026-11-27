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

type Profile struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	Bio           string  `json:"bio"`
	AvatarAssetID *string `json:"avatarAssetId"`
	Rating        int     `json:"rating"`
	Version       int64   `json:"version"`
}

type SessionRepository interface {
	// MutateRefresh блокирует сессию до чтения состояния и фиксирует изменение по решению callback.
	MutateRefresh(ctx context.Context, tokenHash, keyHash []byte, decide func(RefreshSession) (SessionChange, error)) error
	FindProfile(ctx context.Context, userID string) (Profile, error)
}
