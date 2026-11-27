package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/emount4/udav-back/internal/app/http/testsupport"
	"github.com/emount4/udav-back/internal/features/gameplay/domain"
	"github.com/emount4/udav-back/internal/features/gameplay/games/tryasi"
)

type matchPersistence struct {
	domain.MatchStore
	err      error
	result   domain.BattleResult
	reserved bool
}

func (m *matchPersistence) Reserve(context.Context, string) error {
	m.reserved = true
	return nil
}

func (m *matchPersistence) Release(context.Context, string) error {
	m.reserved = false
	return nil
}

func (m *matchPersistence) Finalize(_ context.Context, _ string, candidate domain.BattleResult) (domain.BattleResult, error) {
	if m.err != nil {
		return domain.BattleResult{}, m.err
	}
	if m.result.ResultID == "" {
		m.result = candidate
	}
	return m.result, nil
}

func TestPersistentFinalWaitsForCommitAndDispatchesOnce(t *testing.T) {
	room := domain.Room{ID: "room", Game: "shake", RulesVersion: 1, PlayerIDs: []string{"host", "guest"}, ExpiresAt: time.Now().Add(time.Minute)}
	matches := &matchPersistence{err: errors.New("transaction failed")}
	live := NewBattleRooms(fixedRoom{room}, nil)
	live.matches, live.log = matches, testsupport.Logger{}
	t.Cleanup(func() { _ = live.Close() })
	l := newLobby(room, domain.Definition{ID: room.Game, RulesVersion: room.RulesVersion}, true)
	l.players = room.PlayerIDs
	peer := &subscription{states: make(chan domain.RoomState, 4), done: make(chan struct{})}
	l.peers["host"] = peer
	l.update.Result = domain.Outcome{Outcome: "draw"}
	now := time.Now()
	live.mu.Lock()
	live.lobbies[room.ID] = l
	live.finish(room.ID, l, now, "completed")
	first := l.snapshot(room.ID, now)
	pending := l.pendingResult != nil
	live.mu.Unlock()
	if first.Result != nil || first.Phase == domain.PhaseFinished || !pending {
		t.Fatalf("uncommitted final is visible: %+v", first)
	}
	live.mu.Lock()
	matches.err = nil
	live.persistFinal(room.ID, l)
	saved := matches.result
	live.mu.Unlock()
	if saved.ResultID != room.ID || len(peer.states) != 0 {
		t.Fatal("final must be saved before publication")
	}
	live.dispatchFinal(saved)
	live.dispatchFinal(saved)
	if len(peer.states) != 1 {
		t.Fatalf("expected one publication, got %d", len(peer.states))
	}
	state := <-peer.states
	if got := state.Result.(domain.BattleResult); got.ResultID != room.ID || got.Outcome.Outcome != "draw" {
		t.Fatalf("unexpected final: %+v", got)
	}
}

func TestPersistentSnapshotSurvivesRoomExpiry(t *testing.T) {
	room := domain.Room{ID: "old", Game: "reaction", RulesVersion: 1, PlayerIDs: []string{"host", "guest"}, ExpiresAt: time.Now().Add(-time.Hour)}
	room.Result = &domain.BattleResult{ResultID: room.ID, Outcome: domain.Outcome{Outcome: "canceled"}, FinishReason: "server_restart"}
	live := NewBattleRooms(fixedRoom{room}, nil)
	got, state, err := live.Snapshot(t.Context(), "host", room.ID)
	if err != nil || got.ID != room.ID || state.Phase != domain.PhaseFinished ||
		state.Result.(domain.BattleResult).FinishReason != "server_restart" || len(state.Players) != 2 {
		t.Fatalf("unexpected saved snapshot: %+v, %v", state, err)
	}
}

func TestPersistentCountdownReleasesReservationOnDisconnect(t *testing.T) {
	room := domain.Room{ID: "room", Game: tryasi.ID, RulesVersion: 1, PlayerIDs: []string{"host", "guest"}, ExpiresAt: time.Now().Add(5 * time.Minute)}
	games, err := NewRegistry(tryasi.New())
	if err != nil {
		t.Fatal(err)
	}
	matches := &matchPersistence{}
	live := NewBattleRooms(fixedRoom{room}, games)
	live.matches, live.log = matches, testsupport.Logger{}
	t.Cleanup(func() { _ = live.Close() })
	host, err := live.Attach(room, "host")
	if err != nil {
		t.Fatal(err)
	}
	guest, err := live.Attach(room, "guest")
	if err != nil {
		t.Fatal(err)
	}
	host.Ready()
	guest.Ready()
	live.mu.Lock()
	reserved := matches.reserved
	live.mu.Unlock()
	if !reserved {
		t.Fatal("countdown started without reservation")
	}
	guest.Close()
	live.mu.Lock()
	reserved = matches.reserved
	state := live.lobbies[room.ID].snapshot(room.ID, time.Now())
	live.mu.Unlock()
	if reserved || state.Phase != domain.PhaseWaiting || state.Players[0].Ready {
		t.Fatalf("countdown did not release reservation and readiness: %+v", state)
	}
}
