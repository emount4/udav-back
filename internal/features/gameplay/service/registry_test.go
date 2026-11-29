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
	return domain.Definition{ID: "answer", MinPlayers: 1, MaxPlayers: 3, RulesVersion: 1}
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
	if _, err := registry.ForCapacity("missing", 2); err == nil {
		t.Fatal("found unknown game")
	}
}

func TestDifferentModuleUsesSameLiveRooms(t *testing.T) {
	room := domain.Room{ID: "room", PlayerIDs: []string{"host"}, ExpiresAt: time.Now().Add(time.Minute)}
	live := NewLiveRooms(fixedRoom{room}, answerModule{})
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

func TestRegistryKeepsExistingRulesAndUsesLatestForNewRooms(t *testing.T) {
	legacy, duel, group := tryasi.New(), tryasi.NewV2(), tryasi.NewV3()
	registry, err := NewRegistry(group, legacy, duel)
	if err != nil {
		t.Fatal(err)
	}
	for size, expected := range map[int]domain.Module{2: duel, 3: group, 4: group} {
		chosen, err := registry.ForCapacity(tryasi.ID, size)
		if err != nil || chosen != expected {
			t.Fatalf("new room with %d seats: module %v, error %v", size, chosen, err)
		}
	}
	if _, err := registry.ForCapacity(tryasi.ID, 5); err == nil {
		t.Fatal("accepted a room above the supported limit")
	}
	room := domain.Room{Game: tryasi.ID, RulesVersion: tryasi.LegacyVersion}
	battles := NewBattleRooms(fixedRoom{room}, registry)
	chosen, err := battles.selectModule(room)
	if err != nil || chosen != legacy {
		t.Fatalf("stored version: module %v, error %v", chosen, err)
	}
	room.RulesVersion = 0
	if _, err := battles.selectModule(room); err == nil {
		t.Fatal("missing stored version silently used latest rules")
	}
}

func TestModuleCreatesIsolatedGamesWithoutNetwork(t *testing.T) {
	registry, err := NewRegistry(answerModule{})
	if err != nil {
		t.Fatal(err)
	}
	module, err := registry.Find("answer", 1)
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
