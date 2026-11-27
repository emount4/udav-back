package service

import (
	"context"
	"time"

	"github.com/emount4/udav-back/internal/features/gameplay/domain"
)

func (s *LiveRooms) ActiveBattle(ctx context.Context, userID string) (string, error) {
	if s.matches == nil {
		return "", nil
	}
	return s.matches.ActiveBattle(ctx, userID)
}

func (s *LiveRooms) Subscribe(ctx context.Context, userID, id string) (domain.BattleSubscription, error) {
	room, err := s.rooms.Get(ctx, userID, id)
	if err != nil {
		return domain.BattleSubscription{}, err
	}
	if room.Result != nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		l := s.lobbies[id]
		if l == nil {
			l = newLobby(room, domain.Definition{ID: room.Game, RulesVersion: room.RulesVersion}, true)
			l.loadResult(room)
		} else if l.result == nil {
			l.loadResult(room)
			s.schedule(id, l, time.Until(l.expiresAt))
		}
		l.sequence++
		final := l.snapshot(id, time.Now())
		return domain.BattleSubscription{Final: &final}, nil
	}
	peer, err := s.Attach(room, userID)
	if err != nil {
		return domain.BattleSubscription{}, err
	}
	return domain.BattleSubscription{Peer: peer, EndsAt: room.ExpiresAt}, nil
}
