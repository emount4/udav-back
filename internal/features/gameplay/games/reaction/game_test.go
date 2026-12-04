package reaction

import (
	"testing"
	"time"

	"github.com/emount4/udav-back/internal/features/gameplay/domain"
	"github.com/emount4/udav-back/internal/features/gameplay/games/rounds"
)

func TestReactionFalseStartDeadlineAndWin(t *testing.T) {
	match, err := rounds.New([]string{"host", "guest"}, 2)
	if err != nil {
		t.Fatal(err)
	}
	g := &game{Match: match, delay: func() time.Duration { return 1200 * time.Millisecond }}
	start := g.Advance(0)
	if start.Round.Phase != "wait" || start.Round.EndsAt != 0 || len(start.Events) != 0 {
		t.Fatalf("wait exposes the upcoming signal: %+v", start.Round)
	}
	tap := func(round string) domain.Action {
		return domain.Action{Type: "battle.reaction.tap", Payload: []byte(round)}
	}
	if err := g.Handle("host", tap(`{"round":1}`), time.Second); err != nil {
		t.Fatal(err)
	}
	first := g.Advance(time.Second)
	if len(first.Events) != 1 || first.Events[0].Payload["reason"] != "false_start" {
		t.Fatalf("expected one false start event: %+v", first.Events)
	}
	const secondSignal = 3350 * time.Millisecond
	second := g.Advance(secondSignal)
	if second.Round.Phase != "signal" || len(second.Events) != 1 || second.Events[0].Type != "battle.reaction.signal" {
		t.Fatalf("expected second signal: %+v", second)
	}
	if err := g.Handle("guest", tap(`{"round":2}`), secondSignal+3*time.Second); err == nil {
		t.Fatal("tap exactly at deadline was accepted")
	}
	second = g.Advance(secondSignal + 3*time.Second)
	if len(second.Events) != 1 || second.Events[0].Payload["reason"] != "timeout" {
		t.Fatalf("expected one timeout event: %+v", second.Events)
	}
	const thirdSignal = 8700 * time.Millisecond
	if err := g.Handle("guest", tap(`{"round":3}`), thirdSignal); err != nil {
		t.Fatal(err)
	}
	if err := g.Handle("host", tap(`{"round":3}`), thirdSignal); err == nil {
		t.Fatal("accepted second tap in resolved round")
	}
	result := g.Advance(thirdSignal)
	outcome := result.Result.(domain.Outcome)
	if outcome.WinnerID == nil || *outcome.WinnerID != "guest" || result.Scores["guest"] != 2 {
		t.Fatalf("unexpected final: %+v", result)
	}
	if len(g.Advance(20*time.Second).Events) != 0 {
		t.Fatal("emitted the final round twice")
	}
}

func TestGroupFalseStartsAndRoundTie(t *testing.T) {
	players := []string{"a", "b", "c", "d"}
	instance, err := NewGroup().New(players)
	if err != nil {
		t.Fatal(err)
	}
	g := instance.(*game)
	g.delay = func() time.Duration { return 1200 * time.Millisecond }
	tap := func(round string) domain.Action {
		return domain.Action{Type: "battle.reaction.tap", Payload: []byte(round)}
	}
	first := tap(`{"round":1}`)
	if err := g.Handle("a", first, time.Second); err != nil {
		t.Fatal(err)
	}
	blocked := g.Advance(time.Second)
	if !blocked.SnapshotNow || blocked.Round.Phase != "wait" || len(blocked.Events) != 0 ||
		blocked.Players["a"].(map[string]any)["roundEligible"] != false {
		t.Fatalf("false start must block only its author: %+v", blocked)
	}
	const signal = 1200 * time.Millisecond
	if err := g.Handle("a", first, signal); err == nil {
		t.Fatal("accepted a tap from a blocked player")
	}
	if err := g.Handle("b", first, signal); err != nil {
		t.Fatal(err)
	}
	if err := g.Handle("c", first, signal); err == nil {
		t.Fatal("accepted another winner in the same round")
	}
	g.Advance(signal)
	const second = signal + rounds.Break
	reset := g.Advance(second)
	if reset.Players["a"].(map[string]any)["roundEligible"] != true {
		t.Fatal("false start carried into the next round")
	}
	for _, player := range players {
		if err := g.Handle(player, tap(`{"round":2}`), second); err != nil {
			t.Fatal(err)
		}
	}
	resolved := g.Advance(second)
	if len(resolved.Events) != 1 || resolved.Events[0].Payload["reason"] != "no_eligible_players" || resolved.Result != nil {
		t.Fatalf("all false starts must end the round without a winner: %+v", resolved)
	}
	const thirdSignal = second + rounds.Break + signal
	if err := g.Handle("c", tap(`{"round":3}`), thirdSignal); err != nil {
		t.Fatal(err)
	}
	final := g.Advance(thirdSignal)
	if final.Result.(domain.Outcome).Outcome != "draw" || final.Scores["b"] != 1 || final.Scores["c"] != 1 || len(final.Scores) != 4 {
		t.Fatalf("unexpected result for tied leaders: %+v", final)
	}
}
