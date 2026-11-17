package service

import (
	"testing"
	"time"

	"github.com/emount4/udav-back/internal/features/battles/domain"
)

func TestMatchTickResolvesBothPlayersTogether(t *testing.T) {
	for _, scenario := range []struct {
		name            string
		elapsed         time.Duration
		players         [2]matchPlayer
		outcome, winner string
	}{
		{"simultaneous finish", time.Second, [2]matchPlayer{{progress: 98, pending: 1}, {progress: 99, pending: 1}}, "draw", ""},
		{"timeout", matchDuration, [2]matchPlayer{{progress: 30}, {progress: 50}}, "win", "guest"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			start := time.Now()
			now := start.Add(scenario.elapsed)
			live := NewLiveRooms(nil)
			t.Cleanup(func() { _ = live.Close() })
			room := &lobby{
				players: []string{"host", "guest"}, startsAt: &start, expiresAt: now.Add(time.Minute),
				match: match{active: true, players: scenario.players, lastTick: now.Add(-matchTick)},
			}
			live.lobbies["room"] = room
			live.tick("room", room, now)
			result := room.match.result
			if result == nil || result.Outcome != scenario.outcome {
				t.Fatalf("result: %+v", result)
			}
			if (scenario.winner == "" && result.WinnerID != nil) ||
				(scenario.winner != "" && (result.WinnerID == nil || *result.WinnerID != scenario.winner)) {
				t.Fatalf("winner: %v", result.WinnerID)
			}
		})
	}
}

func TestProgressDecaysOnlyAfterGrace(t *testing.T) {
	hit := time.Now()
	player := matchPlayer{progress: 7, lastHit: hit}
	player.advance(hit, hit.Add(decayGrace))
	if player.progress != 7 {
		t.Fatalf("progress during grace: %v", player.progress)
	}
	player.advance(hit.Add(decayGrace), hit.Add(decayGrace+500*time.Millisecond))
	if player.progress != 3.5 {
		t.Fatalf("progress after decay: %v", player.progress)
	}
}

func TestStrokesIgnoreDuplicateSequenceAndTooCloseHits(t *testing.T) {
	start := time.Now().Add(-500 * time.Millisecond)
	validMS := time.Since(start).Milliseconds() - 80
	live := NewLiveRooms(nil)
	peer := &subscription{live: live, roomID: "room", userID: "host"}
	room := &lobby{
		players: []string{"host", "guest"}, startsAt: &start,
		peers: map[string]*subscription{"host": peer}, match: match{active: true},
	}
	live.lobbies["room"] = room
	peer.Strokes(1, []domain.Stroke{{N: 1, ElapsedMS: validMS, Direction: 1}})
	peer.Strokes(1, []domain.Stroke{{N: 2, ElapsedMS: validMS + 180, Direction: 1}})
	peer.Strokes(2, []domain.Stroke{{N: 3, ElapsedMS: validMS + 10, Direction: -1}})
	if got := room.match.players[0].pending; got != 1 {
		t.Fatalf("accepted strokes: %d", got)
	}
}
