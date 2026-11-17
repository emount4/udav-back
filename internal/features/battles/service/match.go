package service

import (
	"math"
	"slices"
	"time"

	"github.com/emount4/udav-back/internal/features/battles/domain"
)

const (
	matchDuration = 120 * time.Second
	matchTick     = 50 * time.Millisecond
	snapshotEvery = 100 * time.Millisecond
	decayGrace    = 550 * time.Millisecond
	strokeGapMS   = 180
)

type match struct {
	active   bool
	players  [2]matchPlayer
	lastTick time.Time
	lastSent time.Time
	result   *domain.Result
}

type matchPlayer struct {
	progress  float64
	lastHit   time.Time
	lastSeq   uint64
	lastN     uint64
	elapsedMS int64
	pending   int
}

func (p *subscription) Strokes(seq uint64, strokes []domain.Stroke) {
	s := p.live
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.lobbies[p.roomID]
	if l == nil || l.peers[p.userID] != p || !l.match.active || l.match.result != nil {
		return
	}
	elapsed := time.Since(*l.startsAt)
	if elapsed >= matchDuration || seq == 0 || len(strokes) > 2 {
		return
	}
	player := &l.match.players[slices.Index(l.players, p.userID)]
	if seq <= player.lastSeq {
		return
	}
	player.lastSeq = seq
	serverMS := elapsed.Milliseconds()
	var firstMS int64
	for i, stroke := range strokes {
		if i == 0 {
			firstMS = stroke.ElapsedMS
		}
		if stroke.N == 0 || stroke.N <= player.lastN || stroke.ElapsedMS < 0 ||
			stroke.ElapsedMS < serverMS-1000 || stroke.ElapsedMS > serverMS+150 ||
			stroke.ElapsedMS < firstMS || stroke.ElapsedMS-firstMS > 200 ||
			(stroke.Direction != -1 && stroke.Direction != 1) ||
			(player.lastN != 0 && stroke.ElapsedMS-player.elapsedMS < strokeGapMS) {
			continue
		}
		player.lastN, player.elapsedMS = stroke.N, stroke.ElapsedMS
		player.pending++
	}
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
		if l.match.result != nil {
			for _, peer := range l.peers {
				close(peer.states)
			}
			delete(s.lobbies, id)
			return
		}
		s.tick(id, l, now)
	})
	l.timer = timer
}

func (s *LiveRooms) tick(id string, l *lobby, now time.Time) {
	if !l.match.active {
		l.match.active = true
		l.match.lastTick, l.match.lastSent = *l.startsAt, now
		l.broadcast(id, now)
	}
	deadline := l.startsAt.Add(matchDuration)
	at := now
	if at.After(deadline) {
		at = deadline
	}
	for i := range l.match.players {
		l.match.players[i].advance(l.match.lastTick, at)
	}
	l.match.lastTick = at
	first, second := l.match.players[0].progress, l.match.players[1].progress
	if first >= 100 || second >= 100 || !now.Before(deadline) {
		result := &domain.Result{Outcome: "draw"}
		if math.Abs(first-second) > 1e-9 {
			index := 0
			if second > first {
				index = 1
			}
			winner := l.players[index]
			result = &domain.Result{Outcome: "win", WinnerID: &winner}
		}
		l.match.result = result
		s.finish(id, l, now)
		return
	}
	if now.Sub(l.match.lastSent) >= snapshotEvery {
		l.match.lastSent = now
		l.broadcast(id, now)
	}
	s.schedule(id, l, min(matchTick, deadline.Sub(now)))
}

func (p *matchPlayer) advance(previous, now time.Time) {
	decayFrom := p.lastHit.Add(decayGrace)
	if previous.After(decayFrom) {
		decayFrom = previous
	}
	if now.After(decayFrom) {
		p.progress = max(0, p.progress-7*now.Sub(decayFrom).Seconds())
	}
	if p.pending > 0 {
		p.progress = min(100, p.progress+7*float64(p.pending))
		p.lastHit = now
		p.pending = 0
	}
}

func (s *LiveRooms) finish(id string, l *lobby, now time.Time) {
	l.broadcast(id, now)
	s.schedule(id, l, l.expiresAt.Sub(now))
}
