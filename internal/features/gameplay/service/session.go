package service

import (
	"fmt"
	"sync"
	"time"

	"github.com/emount4/udav-back/internal/features/gameplay/domain"
)

const snapshotEvery = 100 * time.Millisecond

type queuedCommand struct {
	peer   *subscription
	action domain.Action
	at     time.Time
}

type commandInbox struct {
	mu      sync.Mutex
	pending []queuedCommand
}

func (q *commandInbox) receive(p *subscription, action domain.Action) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	select {
	case <-p.done:
		return false
	default:
		q.pending = append(q.pending, queuedCommand{peer: p, action: action, at: time.Now()})
		return true
	}
}

// Отметка и порядок приёма фиксируются до ожидания блокировки игрового цикла.
func (s *LiveRooms) drainCommands(l *lobby) time.Time {
	l.inbox.mu.Lock()
	cutoff := time.Now()
	commands := l.inbox.pending
	l.inbox.pending = nil
	l.inbox.mu.Unlock()
	for _, command := range commands {
		p := command.peer
		if l.peers[p.userID] == p {
			s.handleCommand(p, l, command.action, command.at)
		}
	}
	return cutoff
}

func (p *subscription) Handle(action domain.Action) error {
	s := p.live
	if p.lobby.modern {
		if !p.lobby.inbox.receive(p, action) {
			return nil
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.lobbies[p.roomID] == p.lobby {
			s.drainCommands(p.lobby)
		}
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.lobbies[p.roomID]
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
		s.onTimer(id, l, timer)
	})
	l.timer = timer
}

func (s *LiveRooms) onTimer(id string, l *lobby, timer *time.Timer) {
	if s.lobbies[id] != l || l.timer != timer {
		return
	}
	now := time.Now()
	if l.modern {
		now = s.drainCommands(l)
		s.expireGrace(id, l, now)
		if l.timer != timer {
			return
		}
	}
	l.timer = nil
	switch {
	case l.pendingResult != nil:
		s.persistFinal(id, l)
	case l.releasePending:
		s.releaseCountdown(id, l)
	case l.update.Result != nil:
		for _, peer := range l.peers {
			peer.stop()
		}
		delete(s.lobbies, id)
	default:
		s.tick(id, l, now)
	}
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
	if s.advanceGame(id, l, now) {
		return
	}
	roundChange := l.update.Round != nil && (previous == nil || *l.update.Round != *previous)
	critical := roundChange || l.update.SnapshotNow
	if critical || l.update.NextUpdate == 0 || now.Sub(l.lastSent) >= snapshotEvery || l.lastSent.IsZero() {
		l.lastSent = now
		l.publish(id, now, critical)
	}
	s.scheduleNextUpdate(id, l, now)
}

func (s *LiveRooms) advanceGame(id string, l *lobby, now time.Time) bool {
	l.update = l.game.Advance(now.Sub(*l.startsAt))
	l.publishGameEvents(id, now)
	if l.update.Result == nil {
		return false
	}
	s.finish(id, l, now, "completed")
	return true
}

func (s *LiveRooms) scheduleNextUpdate(id string, l *lobby, now time.Time) {
	// Нулевая задержка позволяет модулю ждать следующего действия без активного таймера.
	if l.update.NextUpdate > 0 {
		delay := l.update.NextUpdate
		if l.modern {
			delay = time.Until(now.Add(delay))
		}
		s.schedule(id, l, delay)
	}
}

func (s *LiveRooms) finish(id string, l *lobby, now time.Time, reason string) {
	if l.modern {
		if s.matches != nil {
			candidate := l.finalResult(id, now, reason)
			l.pendingResult = &candidate
			s.persistFinal(id, l)
			return
		}
		result := l.finalResult(id, now, reason)
		l.result = &result
	}
	l.broadcast(id, now)
	s.schedule(id, l, time.Until(l.expiresAt))
}
