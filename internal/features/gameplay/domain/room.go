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
	ErrCapacity     = errors.New("unsupported battle room capacity")
)

const DefaultRoomCapacity = 2

const (
	ModeFriendly = "friendly"
	ModeRanked   = "ranked"
)

type Room struct {
	ID             string
	Code           string
	PlayerIDs      []string
	PlayerProfiles map[string]PlayerProfile
	Capacity       int
	ExpiresAt      time.Time
	Game           string
	Mode           string
	RulesVersion   int
	Result         *BattleResult
}

type RoomSpec struct {
	Game         string
	Mode         string
	RulesVersion int
	Capacity     int
	TTL          time.Duration
}

type RoomStore interface {
	CreateRoom(ctx context.Context, hostID, code string, spec RoomSpec) (Room, error)
	JoinRoom(ctx context.Context, userID, code string) (Room, error)
	FindRoom(ctx context.Context, userID, id string) (Room, error)
}
