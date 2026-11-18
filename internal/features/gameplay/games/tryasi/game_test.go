package tryasi

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/emount4/udav-back/internal/features/gameplay/domain"
	"github.com/google/uuid"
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
			game := &game{ids: []string{"host", "guest"}, players: scenario.players, elapsed: scenario.elapsed - matchTick}
			game.Advance(scenario.elapsed)
			result := game.result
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
	hit := time.Second
	player := matchPlayer{progress: 7, lastHit: hit}
	player.advance(hit, hit+decayGrace)
	if player.progress != 7 {
		t.Fatalf("progress during grace: %v", player.progress)
	}
	player.advance(hit+decayGrace, hit+decayGrace+500*time.Millisecond)
	if player.progress != 3.5 {
		t.Fatalf("progress after decay: %v", player.progress)
	}
}

func TestStrokesIgnoreDuplicateSequenceAndTooCloseHits(t *testing.T) {
	game := &game{ids: []string{"host", "guest"}}
	for _, input := range []struct {
		seq, n    uint64
		ms        int64
		direction int
	}{
		{1, 1, 420, 1}, {1, 2, 600, 1}, {2, 3, 430, -1},
	} {
		payload, err := json.Marshal(struct {
			Strokes []stroke `json:"strokes"`
		}{[]stroke{{N: input.n, ElapsedMS: input.ms, Direction: input.direction}}})
		if err != nil {
			t.Fatal(err)
		}
		err = game.Handle("host", domain.Action{Type: "battle.strokes", ID: uuid.NewString(), Sequence: input.seq, Payload: payload}, 500*time.Millisecond)
		if err != nil {
			t.Fatal(err)
		}
	}
	if got := game.players[0].pending; got != 1 {
		t.Fatalf("accepted strokes: %d", got)
	}
}

func TestGameRejectsMalformedAndUnknownActions(t *testing.T) {
	game, err := New().New([]string{"host", "guest"})
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range []domain.Action{
		{Type: "other"},
		{Type: "battle.strokes", Payload: json.RawMessage("{")},
	} {
		if err := game.Handle("host", action, time.Second); err == nil {
			t.Fatalf("accepted invalid action %+v", action)
		}
	}
}

func TestFinishedGameKeepsResult(t *testing.T) {
	game := &game{ids: []string{"host", "guest"}}
	first := game.Advance(matchDuration).Result.(result)
	canceled := game.Cancel().Result.(result)
	if first.Outcome != canceled.Outcome {
		t.Fatal("finished result changed")
	}
}

func TestGameFinishesThroughModuleInterface(t *testing.T) {
	module := New()
	game, err := module.New([]string{"host", "guest"})
	if err != nil {
		t.Fatal(err)
	}
	var update domain.Update
	for n := uint64(1); n <= 15; n++ {
		elapsed := time.Duration(n) * 200 * time.Millisecond
		payload, err := json.Marshal(struct {
			Strokes []stroke `json:"strokes"`
		}{[]stroke{{N: n, ElapsedMS: elapsed.Milliseconds(), Direction: 1}}})
		if err != nil {
			t.Fatal(err)
		}
		if err := game.Handle("host", domain.Action{
			Type: "battle.strokes", ID: uuid.NewString(), Sequence: n, Payload: payload,
		}, elapsed); err != nil {
			t.Fatal(err)
		}
		update = game.Advance(elapsed)
	}
	finished, ok := update.Result.(result)
	if !ok || finished.Outcome != "win" || finished.WinnerID == nil || *finished.WinnerID != "host" {
		t.Fatalf("unexpected result: %+v", update.Result)
	}
	if update.NextUpdate != 0 {
		t.Fatal("finished module requested another tick")
	}
}
