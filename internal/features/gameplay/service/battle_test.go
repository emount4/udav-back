package service

import (
	"testing"
	"time"

	"github.com/emount4/udav-back/internal/features/gameplay/domain"
	"github.com/emount4/udav-back/internal/features/gameplay/games/reaction"
	"github.com/emount4/udav-back/internal/features/gameplay/games/tryasi"
	"github.com/google/uuid"
)

func TestBattleCommandsResumeAndForfeit(t *testing.T) {
	registry, err := NewRegistry(tryasi.New(), reaction.New())
	if err != nil {
		t.Fatal(err)
	}
	room := domain.Room{ID: "room", Game: "reaction", RulesVersion: 1, PlayerIDs: []string{"host", "guest"}, ExpiresAt: time.Now().Add(time.Minute)}
	live := NewBattleRooms(fixedRoom{room}, registry)
	t.Cleanup(func() { _ = live.Close() })
	host, err := live.Attach(room, "host")
	if err != nil {
		t.Fatal(err)
	}
	guest, err := live.Attach(room, "guest")
	if err != nil {
		t.Fatal(err)
	}
	send := func(peer domain.LiveSession, action domain.Action) {
		t.Helper()
		if err := peer.Handle(action); err != nil {
			t.Fatal(err)
		}
	}
	read := func(peer domain.LiveSession, kind string) domain.RoomState {
		t.Helper()
		for {
			select {
			case state, ok := <-peer.Updates():
				if !ok {
					t.Fatal("connection closed")
				}
				if state.EventType == kind {
					return state
				}
			default:
				t.Fatalf("no message with event type %q", kind)
			}
		}
	}
	ready := domain.Action{Type: "battle.ready", ID: uuid.NewString(), Sequence: 1}
	send(host, ready)
	send(host, ready)
	for range 2 {
		ack := read(host, "battle.ack").EventPayload.(actionReceipt)
		if ack.ID != ready.ID || ack.Sequence != 1 {
			t.Fatalf("unexpected ack: %+v", ack)
		}
	}
	conflict := ready
	conflict.Payload = []byte(`{}`)
	send(host, conflict)
	if got := read(host, "battle.action_rejected").EventPayload.(actionReceipt).Code; got != "ACTION_ID_CONFLICT" {
		t.Fatalf("conflict code: %q", got)
	}
	send(guest, ready)
	live.mu.Lock()
	l := live.lobbies[room.ID]
	start := time.Now().Add(-100 * time.Millisecond)
	l.startsAt = &start
	live.tick(room.ID, l, time.Now())
	live.mu.Unlock()
	tap := domain.Action{Type: "battle.reaction.tap", ID: uuid.NewString(), Sequence: 2, Payload: []byte(`{"round":1}`)}
	send(host, tap)
	resolved := read(host, "battle.round.finished").EventPayload.(map[string]any)
	if resolved["reason"] != "false_start" {
		t.Fatalf("unexpected round: %+v", resolved)
	}
	host.Close()
	host, err = live.Attach(room, "host")
	if err != nil {
		t.Fatal(err)
	}
	state := read(host, "")
	if state.Game != "reaction" || state.Round.Phase != "resolved" || state.LastAcceptedClientSeq != 2 {
		t.Fatalf("bad reconnect state: %+v", state)
	}
	send(host, tap)
	if ack := read(host, "battle.ack").EventPayload.(actionReceipt); ack.Sequence != 2 {
		t.Fatalf("duplicate not acknowledged: %+v", ack)
	}
	send(host, domain.Action{Type: "battle.leave", ID: uuid.NewString(), Sequence: 3})
	state = read(host, "")
	if state.Result == nil {
		t.Fatal("missing result")
	}
	result := state.Result.(domain.BattleResult)
	var otherResult *domain.BattleResult
	for len(guest.Updates()) > 0 {
		if state := <-guest.Updates(); state.Result != nil {
			matchResult := state.Result.(domain.BattleResult)
			otherResult = &matchResult
			break
		}
	}
	if otherResult == nil || otherResult.ResultID != result.ResultID || otherResult.WinnerID == nil || result.WinnerID == nil || *otherResult.WinnerID != *result.WinnerID {
		t.Fatalf("different final on opponent connection: %+v", otherResult)
	}
	_, snapshot, err := live.Snapshot(t.Context(), "guest", room.ID)
	if err != nil {
		t.Fatal(err)
	}
	if result.WinnerID == nil || *result.WinnerID != "guest" || result.FinishReason != "player_left" || result.ResultID != snapshot.Result.(domain.BattleResult).ResultID {
		t.Fatalf("invalid final after forfeit: %+v", result)
	}
}
