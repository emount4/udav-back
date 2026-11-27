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
	var absent string
	var expires time.Time
	for user, deadline := range l.absent {
		if !now.Before(deadline) && (expires.IsZero() || deadline.Before(expires)) {
			absent, expires = user, deadline
		}
	}
	if expires.IsZero() {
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

func (s *LiveRooms) forfeit(id string, l *lobby, loser string, now time.Time, reason string) {
	s.tick(id, l, now)
	if l.update.Result != nil {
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
