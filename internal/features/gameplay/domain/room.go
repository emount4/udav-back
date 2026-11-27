package domain

import (
	"context"
	"errors"
	"time"
)

var (
	ErrRoomNotFound = errors.New("battle room not found")
	ErrRoomFull     = errors.New("battle room full")
	ErrCodeTaken    = errors.New("battle room code taken")
)

type Room struct {
	ID           string
	Code         string
	PlayerIDs    []string
	ExpiresAt    time.Time
	Game         string
	RulesVersion int
	Result       *BattleResult
}

type RoomStore interface {
	CreateRoom(ctx context.Context, hostID, code, game string, rulesVersion int, ttl time.Duration) (Room, error)
	JoinRoom(ctx context.Context, userID, code string) (Room, error)
	FindRoom(ctx context.Context, userID, id string) (Room, error)
}
