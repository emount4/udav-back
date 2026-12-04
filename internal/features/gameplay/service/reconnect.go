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
	for !expires.IsZero() && l.update.Result == nil {
		delete(l.absent, absent)
		if len(l.peers) == 0 && !l.waitsForDisconnectedSurvivor() {
			s.tick(id, l, expires)
			if l.update.Result == nil {
				s.finishForfeit(id, l, expires, "both_disconnected", "")
			}
			break
		}
		s.forfeit(id, l, absent, expires, "reconnect_timeout")
		absent, expires = l.expiredPlayer(now)
	}
	s.scheduleGrace(id, l)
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
	if game, ok := l.game.(domain.EliminationGame); ok {
		game.Eliminate(loser)
		l.lastEliminationReason = reason
		// Выбывание может закончить раунд раньше его таймера, если остальные уже исчерпали попытки.
		if s.advanceGame(id, l, now) || s.finishAfterElimination(id, l, now) {
			return
		}
		l.broadcast(id, now)
		s.scheduleNextUpdate(id, l, now)
		return
	}
	var winner string
	for _, user := range l.players {
		if user != loser {
			winner = user
		}
	}
	s.finishForfeit(id, l, now, reason, winner)
}

func (l *lobby) eliminated(userID string) bool {
	game, ok := l.game.(domain.EliminationGame)
	return ok && game.Eliminated(userID)
}

func (l *lobby) waitsForDisconnectedSurvivor() bool {
	_, canEliminate := l.game.(domain.EliminationGame)
	return canEliminate && len(l.players) > domain.DefaultRoomCapacity
}

func (s *LiveRooms) finishAfterElimination(id string, l *lobby, now time.Time) bool {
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
	// В групповом матче последний игрок может вернуться до своего дедлайна.
	if remaining != "" && l.peers[remaining] == nil && l.waitsForDisconnectedSurvivor() {
		return false
	}
	s.finishForfeit(id, l, now, l.lastEliminationReason, remaining)
	return true
}

func (s *LiveRooms) finishForfeit(id string, l *lobby, now time.Time, reason, winner string) {
	l.update = l.game.Cancel()
	if winner != "" {
		l.update.Result = domain.Outcome{Outcome: "win", WinnerID: &winner}
	}
	s.finish(id, l, now, reason)
}
