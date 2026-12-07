package service

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"time"

	"github.com/emount4/udav-back/internal/core/apperror"
	"github.com/emount4/udav-back/internal/features/gameplay/domain"
	"github.com/google/uuid"
)

const roomTTL = 10 * time.Minute
const maxRoomCodeAttempts = 8

var (
	errRoomMissing = apperror.New(apperror.NotFound, "ROOM_NOT_FOUND", "Комната не найдена или срок кода истёк")
	errRoomFull    = apperror.New(apperror.Conflict, "ROOM_FULL", "В комнате нет свободных мест")
	errDemoFull    = apperror.New(apperror.Conflict, "ROOM_FULL", "В комнате уже два игрока")
	errRoomLimit   = apperror.New(apperror.Unavailable, "ROOM_LIMIT", "Сейчас нельзя создать новую комнату")
)

type Rooms struct {
	store  domain.RoomStore
	games  capacityModuleFinder
	legacy domain.Definition
}

type capacityModuleFinder interface {
	ForCapacity(string, int) (domain.Module, error)
}

func NewRooms(store domain.RoomStore, legacy domain.Definition) *Rooms {
	return &Rooms{store: store, legacy: legacy}
}

func (s *Rooms) Create(ctx context.Context, userID string) (domain.Room, error) {
	return s.create(ctx, userID, s.legacy, domain.DefaultRoomCapacity, domain.ModeFriendly)
}

func NewBattleCodes(store domain.RoomStore, games capacityModuleFinder) *Rooms {
	return &Rooms{store: store, games: games}
}

func (s *Rooms) CreateForGame(ctx context.Context, userID, game string, capacity int) (domain.Room, error) {
	module, err := s.games.ForCapacity(game, capacity)
	if errors.Is(err, errGameNotRegistered) {
		return domain.Room{}, apperror.New(apperror.InvalidInput, "UNKNOWN_GAME", "Выберите доступную игру")
	}
	if err != nil {
		return domain.Room{}, fmt.Errorf("select battle rules for room capacity: %w", err)
	}
	return s.create(ctx, userID, module.Definition(), capacity, domain.ModeRanked)
}

func (s *Rooms) create(ctx context.Context, userID string, definition domain.Definition, capacity int, mode string) (domain.Room, error) {
	spec := domain.RoomSpec{Game: definition.ID, Mode: mode, RulesVersion: definition.RulesVersion, Capacity: capacity, TTL: roomTTL}
	for range maxRoomCodeAttempts {
		room, err := s.store.CreateRoom(ctx, userID, rand.Text()[:6], spec)
		if errors.Is(err, domain.ErrCodeTaken) {
			continue
		}
		if err != nil {
			return domain.Room{}, fmt.Errorf("create battle room: %w", err)
		}
		return room, nil
	}
	return domain.Room{}, errRoomLimit
}

func (s *Rooms) Join(ctx context.Context, userID, code string) (domain.Room, error) {
	room, err := s.store.JoinRoom(ctx, userID, code)
	switch {
	case errors.Is(err, domain.ErrRoomNotFound):
		return domain.Room{}, errRoomMissing
	case errors.Is(err, domain.ErrRoomFull):
		if s.games == nil {
			return domain.Room{}, errDemoFull
		}
		return domain.Room{}, errRoomFull
	case err != nil:
		return domain.Room{}, fmt.Errorf("join battle room: %w", err)
	default:
		return room, nil
	}
}

func (s *Rooms) Get(ctx context.Context, userID, id string) (domain.Room, error) {
	roomID, err := uuid.Parse(id)
	if err != nil || roomID.String() != id {
		return domain.Room{}, errRoomMissing
	}
	room, err := s.store.FindRoom(ctx, userID, id)
	if errors.Is(err, domain.ErrRoomNotFound) {
		return domain.Room{}, errRoomMissing
	}
	if err != nil {
		return domain.Room{}, fmt.Errorf("get battle room: %w", err)
	}
	return room, nil
}
