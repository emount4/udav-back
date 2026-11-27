package memory

import (
	"testing"
	"time"

	"github.com/emount4/udav-back/internal/features/gameplay/domain"
	"github.com/emount4/udav-back/internal/features/gameplay/games/rounds"
)

func TestMemoryOnlyShowsVisibleDigitAndValidatesOrder(t *testing.T) {
	match, err := rounds.New([]string{"host", "guest"})
	if err != nil {
		t.Fatal(err)
	}
	g := &game{match: match, digit: func() int { return 2 }}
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
	match, err := rounds.New([]string{"host", "guest"})
	if err != nil {
		t.Fatal(err)
	}
	g := &game{match: match, digit: func() int { return 3 }}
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
