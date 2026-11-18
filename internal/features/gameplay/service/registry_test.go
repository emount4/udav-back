package service

import (
	"fmt"
	"testing"
	"time"

	"github.com/emount4/udav-back/internal/features/gameplay/domain"
	"github.com/emount4/udav-back/internal/features/gameplay/games/tryasi"
)

type answerModule struct{}

func (answerModule) Definition() domain.Definition {
	return domain.Definition{ID: "answer", MinPlayers: 1, MaxPlayers: 3}
}

func (answerModule) New([]string) (domain.Game, error) { return &answerGame{}, nil }

type answerGame struct{ result any }

func (g *answerGame) Handle(_ string, action domain.Action, _ time.Duration) error {
	if action.Type != "answer.submit" {
		return fmt.Errorf("unknown answer action %q", action.Type)
	}
	g.result = struct {
		Points int `json:"points"`
	}{42}
	return nil
}

func (g *answerGame) Advance(time.Duration) domain.Update {
	return domain.Update{Result: g.result}
}

func (g *answerGame) Cancel() domain.Update {
	return domain.Update{Result: struct {
		Canceled bool `json:"canceled"`
	}{true}}
}

func TestRegistryRejectsDuplicatesAndUnknownGames(t *testing.T) {
	if _, err := NewRegistry(answerModule{}, answerModule{}); err == nil {
		t.Fatal("accepted duplicate game ID")
	}
	registry, err := NewRegistry(answerModule{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Find("missing"); err == nil {
		t.Fatal("found unknown game")
	}
}

func TestDifferentModuleUsesSameLiveRooms(t *testing.T) {
	registry, err := NewRegistry(tryasi.New(), answerModule{})
	if err != nil {
		t.Fatal(err)
	}
	room := domain.Room{ID: "room", PlayerIDs: []string{"host"}, ExpiresAt: time.Now().Add(time.Minute)}
	live, err := NewLiveRooms(fixedRoom{room}, registry, "answer")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = live.Close() })
	peer, err := live.Attach(room, "host")
	if err != nil {
		t.Fatal(err)
	}
	peer.Ready()
	state := <-peer.Updates()
	if state.StartsAt == nil {
		t.Fatal("one-player module did not start countdown")
	}
	expanded := room
	expanded.PlayerIDs = []string{"host", "late"}
	if _, err := live.Attach(expanded, "late"); err == nil {
		t.Fatal("roster changed after countdown started")
	}
	// Продвигаем серверное время без ожидания таймера и проверяем игру без периодических тиков.
	live.mu.Lock()
	lobby := live.lobbies[room.ID]
	lobby.timer.Stop()
	lobby.timer = nil
	start := time.Now().Add(-time.Second)
	lobby.startsAt = &start
	live.tick(room.ID, lobby, time.Now())
	live.mu.Unlock()
	if err := peer.Handle(domain.Action{Type: "answer.submit"}); err != nil {
		t.Fatal(err)
	}
	finished := <-peer.Updates()
	if finished.Phase != domain.PhaseFinished || finished.Result == nil {
		t.Fatalf("module did not finish: %+v", finished)
	}
	if err := peer.Handle(domain.Action{Type: "answer.submit"}); err != nil {
		t.Fatal(err)
	}
	select {
	case state := <-peer.Updates():
		t.Fatalf("repeated action changed finished session: %+v", state)
	default:
	}
}

func TestModuleCreatesIsolatedGamesWithoutNetwork(t *testing.T) {
	registry, err := NewRegistry(answerModule{})
	if err != nil {
		t.Fatal(err)
	}
	module, err := registry.Find("answer")
	if err != nil {
		t.Fatal(err)
	}
	first, err := module.New([]string{"host"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := module.New([]string{"other"})
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Handle("host", domain.Action{Type: "answer.submit"}, 0); err != nil {
		t.Fatal(err)
	}
	if first.Advance(0).Result == nil || second.Advance(0).Result != nil {
		t.Fatal("game instances share state")
	}
}
