package reaction

import (
	"testing"
	"time"

	"github.com/emount4/udav-back/internal/features/gameplay/domain"
	"github.com/emount4/udav-back/internal/features/gameplay/games/rounds"
)

func TestReactionFalseStartDeadlineAndWin(t *testing.T) {
	match, err := rounds.New([]string{"host", "guest"})
	if err != nil {
		t.Fatal(err)
	}
	g := &game{match: match, delay: func() time.Duration { return 1200 * time.Millisecond }}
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
