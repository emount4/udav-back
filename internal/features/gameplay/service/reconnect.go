package service

import (
	"time"

	"github.com/emount4/udav-back/internal/features/gameplay/domain"
)

func (s *LiveRooms) scheduleGrace(id string, l *lobby) {
	if l.graceTimer != nil {
		l.graceTimer.Stop()
		l.graceTimer = nil
	}
	var earliest time.Time
	for _, deadline := range l.absent {
		if earliest.IsZero() || deadline.Before(earliest) {
			earliest = deadline
		}
	}
	if earliest.IsZero() || l.update.Result != nil {
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(time.Until(earliest), func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.lobbies[id] != l || l.graceTimer != timer {
			return
		}
		cutoff := s.drainCommands(l)
		if l.graceTimer == timer {
			l.graceTimer = nil
			s.expireGrace(id, l, cutoff)
		}
	})
	l.graceTimer = timer
}

func (s *LiveRooms) expireGrace(id string, l *lobby, now time.Time) {
	if l.update.Result != nil || l.startsAt == nil {
		return
	}
	absent, expires := l.expiredPlayer(now)
	if expires.IsZero() {
		return
	}
	if _, group := l.game.(domain.EliminationGame); group {
		for !expires.IsZero() && l.update.Result == nil {
			delete(l.absent, absent)
			s.forfeit(id, l, absent, expires, "reconnect_timeout")
			absent, expires = l.expiredPlayer(now)
		}
		s.scheduleGrace(id, l)
		return
	}
	if len(l.peers) > 0 {
		s.forfeit(id, l, absent, expires, "reconnect_timeout")
		return
	}
	s.tick(id, l, expires)
	if l.update.Result == nil {
		l.update = l.game.Cancel()
		s.finish(id, l, expires, "both_disconnected")
	}
}

func (l *lobby) expiredPlayer(now time.Time) (string, time.Time) {
	var absent string
	var expires time.Time
	for user, deadline := range l.absent {
		if !now.Before(deadline) && (expires.IsZero() || deadline.Before(expires)) {
			absent, expires = user, deadline
		}
	}
	return absent, expires
}

func (s *LiveRooms) forfeit(id string, l *lobby, loser string, now time.Time, reason string) {
	s.tick(id, l, now)
	if l.update.Result != nil {
		return
	}
	if group, ok := l.game.(domain.EliminationGame); ok {
		group.Eliminate(loser)
		l.lastEliminationReason = reason
		l.update = group.Advance(now.Sub(*l.startsAt))
		if !s.finishGroupAfterElimination(id, l, now) {
			l.broadcast(id, now)
		}
		return
	}
	outcome := domain.Outcome{Outcome: "canceled"}
	for _, user := range l.players {
		if user != loser {
			outcome = domain.Outcome{Outcome: "win", WinnerID: &user}
		}
	}
	l.update = l.game.Cancel()
	l.update.Result = outcome
	s.finish(id, l, now, reason)
}

func (l *lobby) eliminated(userID string) bool {
	game, ok := l.game.(domain.EliminationGame)
	return ok && game.Eliminated(userID)
}

func (s *LiveRooms) finishGroupAfterElimination(id string, l *lobby, now time.Time) bool {
	if l.lastEliminationReason == "" || l.update.Result != nil {
		return false
	}
	var remaining string
	for _, userID := range l.players {
		if l.eliminated(userID) {
			continue
		}
		if remaining != "" {
			return false
		}
		remaining = userID
	}
	// Последний игрок сохраняет право вернуться до своего дедлайна переподключения.
	if remaining != "" && l.peers[remaining] == nil {
		return false
	}
	l.update = l.game.Cancel()
	if remaining != "" {
		l.update.Result = domain.Outcome{Outcome: "win", WinnerID: &remaining}
	}
	s.finish(id, l, now, l.lastEliminationReason)
	return true
}
