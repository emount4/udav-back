package memory

import (
	"fmt"
	"testing"
	"time"

	"github.com/emount4/udav-back/internal/features/gameplay/domain"
	"github.com/emount4/udav-back/internal/features/gameplay/games/rounds"
)

func TestGroupWrongDigitOnlyBlocksCurrentRound(t *testing.T) {
	instance, err := NewGroup().New([]string{"a", "b", "c"})
	if err != nil {
		t.Fatal(err)
	}
	g := instance.(*game)
	g.digit = func() int { return 2 }
	press := func(player string, round, index, value int, at time.Duration) error {
		return g.Handle(player, domain.Action{
			Type:    "battle.memory.press",
			Payload: fmt.Appendf(nil, `{"round":%d,"index":%d,"value":%d}`, round, index, value),
		}, at)
	}
	const firstInput = firstFlash + 3*flashInterval
	if err := press("a", 1, 0, 1, firstInput); err != nil {
		t.Fatal(err)
	}
	if err := press("a", 1, 0, 2, firstInput); err == nil {
		t.Fatal("blocked player was allowed to retry a digit")
	}
	if err := press("b", 1, 0, 2, firstInput); err != nil {
		t.Fatal(err)
	}
	state := g.Advance(firstInput)
	if !state.SnapshotNow || state.Round.Phase != "input" || state.Round.Flash != nil || len(state.Events) != 0 ||
		state.Players["a"].(map[string]any)["roundEligible"] != false ||
		state.Players["b"].(map[string]any)["entered"] != 1 || state.Players["c"].(map[string]any)["entered"] != 0 {
		t.Fatalf("wrong digit must leave other players' input enabled and independent: %+v", state)
	}
	for index := range 3 {
		if err := press("c", 1, index, 2, firstInput); err != nil {
			t.Fatal(err)
		}
	}
	first := g.Advance(firstInput)
	if len(first.Events) != 1 || first.Events[0].Payload["reason"] != "completed" || first.Result != nil {
		t.Fatalf("unexpected first round: %+v", first)
	}
	const secondInput = firstInput + rounds.Break + firstFlash + 4*flashInterval
	if err := press("a", 2, 0, 2, secondInput); err != nil {
		t.Fatalf("blocked player could not play the next round: %v", err)
	}
	for index := range 4 {
		if err := press("c", 2, index, 2, secondInput); err != nil {
			t.Fatal(err)
		}
	}
	final := g.Advance(secondInput)
	result := final.Result.(domain.Outcome)
	if result.WinnerID == nil || *result.WinnerID != "c" || final.Scores["c"] != 2 || len(final.Scores) != 3 {
		t.Fatalf("unexpected final: %+v", final)
	}
}

func TestMemoryOnlyShowsVisibleDigitAndValidatesOrder(t *testing.T) {
	match, err := rounds.New([]string{"host", "guest"}, 2)
	if err != nil {
		t.Fatal(err)
	}
	g := &game{Match: match, digit: func() int { return 2 }}
	initial := g.Advance(0)
	if initial.Round.Length != 3 || initial.Round.Flash != nil || len(initial.Events) != 0 {
		t.Fatalf("unexpected initial memory state: %+v", initial.Round)
	}
	first := g.Advance(500 * time.Millisecond)
	if first.Round.Flash == nil || first.Round.Flash.Index != 0 || first.Round.Flash.Value != 2 || len(first.Events) != 1 {
		t.Fatalf("unexpected flash: %+v", first)
	}
	if observed := g.Advance(960 * time.Millisecond); observed.Round.Flash != nil {
		t.Fatal("hidden digit still visible")
	}
	press := func(body string) domain.Action {
		return domain.Action{Type: "battle.memory.press", Payload: []byte(body)}
	}
	if err := g.Handle("host", press(`{"round":1,"index":0,"value":2}`), 2*time.Second); err == nil {
		t.Fatal("accepted input during watch")
	}
	const inputAt = 2450 * time.Millisecond
	input := g.Advance(inputAt)
	if input.Round.Phase != "input" || input.Round.Flash != nil {
		t.Fatalf("invalid input snapshot: %+v", input.Round)
	}
	if err := g.Handle("host", press(`{"round":1,"index":1,"value":2}`), inputAt); err == nil {
		t.Fatal("accepted out-of-order digit")
	}
	for _, body := range []string{`{"round":1,"index":0,"value":2}`, `{"round":1,"index":1,"value":2}`, `{"round":1,"index":2,"value":2}`} {
		if err := g.Handle("host", press(body), inputAt); err != nil {
			t.Fatal(err)
		}
	}
	resolved := g.Advance(inputAt)
	if len(resolved.Events) != 1 || resolved.Events[0].Payload["reason"] != "completed" {
		t.Fatalf("expected one completion event, got %+v", resolved.Events)
	}
	const secondInputAt = 6700 * time.Millisecond
	second := g.Advance(secondInputAt)
	if second.Round.Length != 4 || second.Round.Phase != "input" || second.Players["host"].(map[string]any)["entered"] != 0 {
		t.Fatalf("expected a new four-digit round, got %+v", second)
	}
	if err := g.Handle("guest", press(`{"round":2,"index":0,"value":1}`), secondInputAt); err != nil {
		t.Fatal(err)
	}
	final := g.Advance(secondInputAt)
	outcome := final.Result.(domain.Outcome)
	if final.Events[0].Payload["reason"] != "wrong_digit" || outcome.WinnerID == nil || *outcome.WinnerID != "host" || final.Scores["host"] != 2 {
		t.Fatalf("unexpected result: %+v", final)
	}
}

func TestMemoryLateTimerOmitsExpiredFlashesAndTimesOutThreeRounds(t *testing.T) {
	match, err := rounds.New([]string{"host", "guest"}, 2)
	if err != nil {
		t.Fatal(err)
	}
	g := &game{Match: match, digit: func() int { return 3 }}
	first := g.Advance(firstFlash + flashDuration)
	if first.Round.Flash != nil || len(first.Events) != 0 {
		t.Fatalf("expired flash was replayed: %+v", first)
	}
	var start time.Duration
	for round := 1; round <= 3; round++ {
		input := start + firstFlash + time.Duration(round+2)*flashInterval
		snapshot := g.Advance(input)
		if snapshot.Round.Number != round || snapshot.Round.Length != round+2 || snapshot.Round.Phase != "input" ||
			snapshot.Round.EndsAt != input+inputDuration || snapshot.Round.Flash != nil || len(snapshot.Events) != 0 {
			t.Fatalf("incorrect input snapshot for round %d: %+v", round, snapshot)
		}
		done := g.Advance(input + inputDuration)
		if len(done.Events) != 1 || done.Events[0].Payload["reason"] != "timeout" {
			t.Fatalf("missing timeout for round %d: %+v", round, done.Events)
		}
		if round == 3 && done.Result.(domain.Outcome).Outcome != "draw" {
			t.Fatalf("unexpected match result: %+v", done.Result)
		}
		start = input + inputDuration + 1150*time.Millisecond
	}
}
