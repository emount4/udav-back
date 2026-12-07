package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/emount4/udav-back/internal/core/logger"
	"github.com/emount4/udav-back/internal/features/gameplay/domain"
)

const matchWriteTimeout = 2 * time.Second
const matchRetryDelay = time.Second

func OpenBattleRooms(ctx context.Context, rooms roomReader, games moduleFinder, matches domain.MatchStore, log logger.Logger) (*LiveRooms, error) {
	if err := matches.RecoverInterrupted(ctx); err != nil {
		return nil, fmt.Errorf("open persistent battle rooms: %w", err)
	}
	s := NewBattleRooms(rooms, games)
	s.matches, s.log = matches, log
	s.outboxWake = make(chan struct{}, 1)
	s.outboxDone = make(chan struct{})
	outboxCtx, cancel := context.WithCancel(context.Background())
	s.stopOutbox = cancel
	go s.publishFinals(outboxCtx)
	s.wakeOutbox()
	return s, nil
}

func (s *LiveRooms) reserveBattle(id string, l *lobby) string {
	if s.matches == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), matchWriteTimeout)
	defer cancel()
	err := s.matches.Reserve(ctx, id, l.players)
	if errors.Is(err, domain.ErrPlayerBusy) {
		return "BATTLE_PLAYER_BUSY"
	}
	if errors.Is(err, domain.ErrRosterChanged) || errors.Is(err, domain.ErrRoomNotFound) {
		return "INVALID_PHASE"
	}
	if err != nil {
		s.logBattleError(ctx, id, "reserve battle players", err)
		// После ошибки фиксации результат SQL может быть неизвестен. Сбрасываем резерв до нового старта.
		s.releaseCountdown(id, l)
		return "BATTLE_STORAGE_UNAVAILABLE"
	}
	return ""
}

func (s *LiveRooms) releaseCountdown(id string, l *lobby) {
	ctx, cancel := context.WithTimeout(context.Background(), matchWriteTimeout)
	defer cancel()
	if err := s.matches.Release(ctx, id); err != nil {
		l.releasePending = true
		s.logBattleError(ctx, id, "release battle countdown", err)
		s.schedule(id, l, matchRetryDelay)
		return
	}
	l.releasePending = false
	if len(l.peers) == 0 {
		delete(s.lobbies, id)
		return
	}
	l.broadcast(id, time.Now())
}

func (s *LiveRooms) persistFinal(id string, l *lobby) {
	ctx, cancel := context.WithTimeout(context.Background(), matchWriteTimeout)
	defer cancel()
	result, err := s.matches.Finalize(ctx, id, *l.pendingResult)
	if err != nil {
		s.logBattleError(ctx, id, "save battle final", err)
		s.schedule(id, l, matchRetryDelay)
		return
	}
	l.pendingResult = nil
	l.releasePending = false
	l.result = &result
	s.schedule(id, l, time.Until(l.expiresAt))
	s.wakeOutbox()
}

func (l *lobby) loadResult(room domain.Room) {
	l.result = room.Result
	l.pendingResult = nil
	l.releasePending = false
	l.update.Result = room.Result.Outcome
	l.players = room.PlayerIDs
	l.capacity = room.Capacity
	l.mode = room.Mode
	l.profiles = make(map[string]domain.PlayerProfile, len(l.players))
	for _, player := range room.Result.Players {
		l.profiles[player.UserID] = player.PlayerProfile
	}
}

func (s *LiveRooms) wakeOutbox() {
	select {
	case s.outboxWake <- struct{}{}:
	default:
	}
}

func (s *LiveRooms) publishFinals(ctx context.Context) {
	defer close(s.outboxDone)
	timer := time.NewTicker(matchRetryDelay)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-s.outboxWake:
		}
		s.drainFinals(ctx)
	}
}

func (s *LiveRooms) drainFinals(ctx context.Context) {
	query, cancel := context.WithTimeout(ctx, matchWriteTimeout)
	pending, err := s.matches.PendingFinals(query)
	cancel()
	if err != nil {
		s.logBattleError(ctx, "", "read battle outbox", err)
		return
	}
	for _, result := range pending {
		if ctx.Err() != nil {
			return
		}
		s.dispatchFinal(result)
		write, cancel := context.WithTimeout(ctx, matchWriteTimeout)
		err := s.matches.MarkFinalPublished(write, result.ResultID)
		cancel()
		if err != nil {
			s.logBattleError(ctx, result.ResultID, "mark battle outbox published", err)
			return
		}
	}
}

func (s *LiveRooms) dispatchFinal(result domain.BattleResult) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.lobbies[result.ResultID]
	if s.closed || l == nil || l.finalSent {
		return
	}
	l.result = &result
	l.pendingResult = nil
	l.update.Result = result.Outcome
	l.finalSent = true
	l.broadcast(result.ResultID, time.Now())
	s.schedule(result.ResultID, l, time.Until(l.expiresAt))
}

func (s *LiveRooms) logBattleError(ctx context.Context, id, message string, err error) {
	if ctx.Err() != context.Canceled {
		s.log.Error(ctx, message, logger.Field{Key: "battle_id", Value: id}, logger.Field{Key: "error", Value: err})
	}
}
