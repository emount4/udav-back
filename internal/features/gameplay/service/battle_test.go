package service

import (
	"testing"
	"time"

	"github.com/emount4/udav-back/internal/features/gameplay/domain"
	"github.com/emount4/udav-back/internal/features/gameplay/games/reaction"
	"github.com/emount4/udav-back/internal/features/gameplay/games/tryasi"
	"github.com/google/uuid"
)

func TestGroupGraceWaitsForLastParticipant(t *testing.T) {
	for _, returns := range []bool{false, true} {
		name := "all grace periods expire"
		if returns {
			name = "last participant returns"
		}
		t.Run(name, func(t *testing.T) {
			registry, err := NewRegistry(tryasi.NewV3())
			if err != nil {
				t.Fatal(err)
			}
			room := domain.Room{
				ID: "group", Game: "shake", RulesVersion: 3, Capacity: 3,
				PlayerIDs: []string{"first", "second", "last"}, ExpiresAt: time.Now().Add(5 * time.Minute),
			}
			live := NewBattleRooms(fixedRoom{room}, registry)
			t.Cleanup(func() { _ = live.Close() })
			for _, user := range room.PlayerIDs {
				if _, err := live.Attach(room, user); err != nil {
					t.Fatal(err)
				}
			}
			now := time.Now()
			live.mu.Lock()
			l := live.lobbies[room.ID]
			started := now.Add(-5 * time.Second)
			l.startsAt = &started
			for _, peer := range l.peers {
				peer.stop()
			}
			clear(l.peers)
			l.absent["first"] = now.Add(-2 * time.Second)
			l.absent["second"] = now.Add(-time.Second)
			l.absent["last"] = now.Add(time.Minute)
			live.expireGrace(room.ID, l, now)
			waitingForLast := l.update.Result == nil && l.eliminated("first") && l.eliminated("second") && !l.eliminated("last")
			live.mu.Unlock()
			if !waitingForLast {
				t.Fatal("the disconnected last participant must get the full grace period")
			}

			if returns {
				if _, err := live.Attach(room, "last"); err != nil {
					t.Fatal(err)
				}
			} else {
				live.mu.Lock()
				live.expireGrace(room.ID, l, now.Add(time.Minute))
				live.mu.Unlock()
			}
			_, state, err := live.Snapshot(t.Context(), "last", room.ID)
			if err != nil {
				t.Fatal(err)
			}
			final, finished := state.Result.(domain.BattleResult)
			if !finished || len(final.Players) != 3 {
				t.Fatalf("missing full result: %+v", state)
			}
			if returns {
				if final.WinnerID == nil || *final.WinnerID != "last" {
					t.Fatalf("expected the returning participant to win: %+v", final)
				}
			} else if final.Outcome.Outcome != "canceled" || final.WinnerID != nil {
				t.Fatalf("unexpected result for an empty group: %+v", final)
			}
		})
	}
}

func TestShakeDuelKeepsForfeitContract(t *testing.T) {
	for _, tc := range []struct {
		name            string
		disconnectGuest bool
		leaveExplicitly bool
		wantReason      string
		wantWinner      string
	}{
		{name: "first deadline cancels an empty duel", disconnectGuest: true, wantReason: "both_disconnected"},
		{name: "timeout awards the connected player", wantReason: "reconnect_timeout", wantWinner: "guest"},
		{name: "leaving awards the disconnected opponent", disconnectGuest: true, leaveExplicitly: true, wantReason: "player_left", wantWinner: "guest"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			registry, err := NewRegistry(tryasi.NewV2())
			if err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			room := domain.Room{
				ID: "duel", Game: tryasi.ID, RulesVersion: tryasi.AlternatingVersion, Capacity: 2,
				PlayerIDs: []string{"host", "guest"}, ExpiresAt: now.Add(5 * time.Minute),
			}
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
			live.mu.Lock()
			l := live.lobbies[room.ID]
			started := now.Add(-time.Second)
			l.startsAt = &started
			live.mu.Unlock()
			if tc.disconnectGuest {
				guest.Close()
			}
			if tc.leaveExplicitly {
				err := host.Handle(domain.Action{Type: "battle.leave", ID: uuid.NewString(), Sequence: 1})
				if err != nil {
					t.Fatal(err)
				}
			} else {
				host.Close()
				live.mu.Lock()
				l.absent["host"] = now
				live.expireGrace(room.ID, l, now)
				live.mu.Unlock()
			}
			_, state, err := live.Snapshot(t.Context(), "guest", room.ID)
			if err != nil {
				t.Fatal(err)
			}
			final, finished := state.Result.(domain.BattleResult)
			if !finished || final.FinishReason != tc.wantReason || final.RulesVersion != tryasi.AlternatingVersion || len(final.Players) != 2 {
				t.Fatalf("unexpected duel result: %+v", state)
			}
			if tc.wantWinner == "" {
				if final.WinnerID != nil || final.Outcome.Outcome != "canceled" || !final.FinishedAt.Equal(now) {
					t.Fatalf("expected cancellation at the first deadline: %+v", final)
				}
			} else if final.WinnerID == nil || *final.WinnerID != tc.wantWinner || final.Outcome.Outcome != "win" {
				t.Fatalf("unexpected winner: %+v", final)
			}
			for _, player := range state.Players {
				if player.Eliminated {
					t.Fatalf("duel reports the departure through its final result: %+v", state.Players)
				}
			}
		})
	}
}

func TestBattleCommandsResumeAndForfeit(t *testing.T) {
	registry, err := NewRegistry(tryasi.New(), reaction.New())
	if err != nil {
		t.Fatal(err)
	}
	room := domain.Room{ID: "room", Game: "reaction", RulesVersion: 1, Capacity: 2, PlayerIDs: []string{"host", "guest"}, ExpiresAt: time.Now().Add(time.Minute)}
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

func TestBattleTimerProcessesEarlierReceivedTapsInOrder(t *testing.T) {
	registry, err := NewRegistry(reaction.New())
	if err != nil {
		t.Fatal(err)
	}
	room := domain.Room{ID: "room", Game: "reaction", RulesVersion: 1, Capacity: 2, PlayerIDs: []string{"host", "guest"}, ExpiresAt: time.Now().Add(time.Minute)}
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
	live.mu.Lock()
	defer live.mu.Unlock()
	l := live.lobbies[room.ID]
	start := time.Now().Add(-10 * time.Second)
	l.startsAt = &start
	signal := l.update.NextUpdate
	if signal < 1200*time.Millisecond || signal > 3300*time.Millisecond {
		t.Fatalf("invalid signal offset %s", signal)
	}
	beforeDeadline := start.Add(signal + 3*time.Second - time.Nanosecond)
	tap := func() domain.Action {
		return domain.Action{Type: "battle.reaction.tap", ID: uuid.NewString(), Sequence: 1, Payload: []byte(`{"round":1}`)}
	}
	l.inbox.pending = []queuedCommand{
		{peer: guest.(*subscription), action: tap(), at: beforeDeadline},
		{peer: host.(*subscription), action: tap(), at: beforeDeadline},
	}
	timer := time.AfterFunc(time.Hour, func() {})
	defer timer.Stop()
	l.timer = timer
	live.onTimer(room.ID, l, timer)
	if _, queued := l.inputs["guest"]; !queued || l.update.Round.Phase != "resolved" {
		t.Fatalf("late timer ignored the queued taps: %+v", l.update.Round)
	}
	outcomes := 0
	for len(host.Updates()) > 0 {
		state := <-host.Updates()
		if state.EventType != "battle.round.finished" {
			continue
		}
		outcomes++
		event := state.EventPayload.(map[string]any)
		winner, _ := event["winnerId"].(*string)
		if event["reason"] != "tap" || winner == nil || *winner != "guest" {
			t.Fatalf("round was decided out of order: %+v", event)
		}
	}
	if outcomes != 1 || l.lastAccepted("guest") != 1 || l.lastAccepted("host") != 0 {
		t.Fatalf("unexpected outcomes or acknowledgements: %d, %+v", outcomes, l.inputs)
	}
}
