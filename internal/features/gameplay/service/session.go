package service

import (
	"fmt"
	"time"

	"github.com/emount4/udav-back/internal/features/gameplay/domain"
)

const snapshotEvery = 100 * time.Millisecond

func (p *subscription) Handle(action domain.Action) error {
	s := p.live
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.lobbies[p.roomID]
	if l != nil && l.modern && l.peers[p.userID] == p {
		s.handleCommand(p, l, action, time.Now())
		return nil
	}
	if l == nil || l.peers[p.userID] != p || !l.active || l.update.Result != nil {
		return nil
	}
	if err := l.game.Handle(p.userID, action, time.Since(*l.startsAt)); err != nil {
		return fmt.Errorf("handle live game action: %w", err)
	}
	if l.update.NextUpdate == 0 {
		s.tick(p.roomID, l, time.Now())
	}
	return nil
}

// Таймер принадлежит комнате. Проверка указателя отсекает устаревшие вызовы после сброса.
func (s *LiveRooms) schedule(id string, l *lobby, delay time.Duration) {
	if l.timer != nil {
		l.timer.Stop()
	}
	var timer *time.Timer
	timer = time.AfterFunc(delay, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.lobbies[id] != l || l.timer != timer {
			return
		}
		l.timer = nil
		now := time.Now()
		if l.update.Result != nil {
			for _, peer := range l.peers {
				peer.stop()
			}
			delete(s.lobbies, id)
			return
		}
		s.tick(id, l, now)
	})
	l.timer = timer
}

func (s *LiveRooms) tick(id string, l *lobby, now time.Time) {
	if !l.active {
		l.active = true
		if !l.modern {
			l.lastSent = now
			l.broadcast(id, now)
		}
	}
	previous := l.update.Round
	l.update = l.game.Advance(now.Sub(*l.startsAt))
	l.publishGameEvents(id, now)
	if l.update.Result != nil {
		s.finish(id, l, now, "completed")
		return
	}
	roundChange := l.update.Round != nil && (previous == nil || *l.update.Round != *previous)
	if roundChange || l.update.NextUpdate == 0 || now.Sub(l.lastSent) >= snapshotEvery || l.lastSent.IsZero() {
		l.lastSent = now
		l.publish(id, now, roundChange)
	}
	// Нулевая задержка позволяет модулю ждать следующего действия без активного таймера.
	if l.update.NextUpdate > 0 {
		s.schedule(id, l, l.update.NextUpdate)
	}
}

func (s *LiveRooms) finish(id string, l *lobby, now time.Time, reason string) {
	if l.modern {
		l.finalize(id, now, reason)
	}
	l.broadcast(id, now)
	s.schedule(id, l, l.expiresAt.Sub(now))
}
