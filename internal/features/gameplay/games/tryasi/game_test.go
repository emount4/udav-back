package tryasi

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/emount4/udav-back/internal/features/gameplay/domain"
	"github.com/google/uuid"
)

func TestMatchTickResolvesBothPlayersTogether(t *testing.T) {
	for _, scenario := range []struct {
		name            string
		elapsed         time.Duration
		players         []matchPlayer
		outcome, winner string
	}{
		{"simultaneous finish", time.Second, []matchPlayer{{progress: 98, pending: 1}, {progress: 99, pending: 1}}, "draw", ""},
		{"timeout", matchDuration, []matchPlayer{{progress: 30}, {progress: 50}}, "win", "guest"},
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
	game := &game{ids: []string{"host", "guest"}, players: make([]matchPlayer, 2)}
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
	game := &game{ids: []string{"host", "guest"}, players: make([]matchPlayer, 2)}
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

func sendStrokes(t *testing.T, g *game, user string, seq uint64, at time.Duration, strokes ...stroke) {
	t.Helper()
	body, err := json.Marshal(map[string][]stroke{"strokes": strokes})
	if err != nil {
		t.Fatal(err)
	}
	if err := g.Handle(user, domain.Action{Type: "battle.strokes", ID: uuid.NewString(), Sequence: seq, Payload: body}, at); err != nil {
		t.Fatal(err)
	}
}

func TestV2SortsWithinServerTickAndChecksStrokeLimits(t *testing.T) {
	g := &game{ids: []string{"host", "guest"}, players: make([]matchPlayer, 2), alternating: true}
	const at = 2 * time.Second
	sendStrokes(t, g, "host", 1, at, stroke{2, 1180, -1}, stroke{1, 1000, 1})
	sendStrokes(t, g, "host", 2, at, stroke{4, 1540, 1})
	sendStrokes(t, g, "host", 3, at, stroke{3, 1360, 1})
	sendStrokes(t, g, "host", 4, at, stroke{5, 1539, -1}, stroke{6, 1540, -1})
	sendStrokes(t, g, "host", 5, at, stroke{6, 1720, 1})
	sendStrokes(t, g, "host", 6, at, stroke{7, 2100, 1})
	sendStrokes(t, g, "guest", 1, at, stroke{1, 999, -1})
	sendStrokes(t, g, "guest", 2, at, stroke{2, 2101, 1})
	sendStrokes(t, g, "guest", 3, at, stroke{3, 2100, 1})
	if update := g.Advance(at + 99*time.Millisecond); update.NextUpdate != time.Millisecond || g.players[0].progress != 0 {
		t.Fatalf("strokes applied before the bucket closed: %+v", update)
	}
	tickEnd := at + 100*time.Millisecond
	if update := g.Advance(tickEnd); update.Shake != nil {
		t.Fatal("achievement metrics should only be attached to a final result")
	}
	if host, guest := g.players[0].progress, g.players[1].progress; host != 35 || guest != 7 {
		t.Fatalf("invalid stroke counts: host %v, guest %v", host, guest)
	}
	g.Advance(tickEnd + 600*time.Millisecond)
	if got := g.players[0].progress; math.Abs(got-34.65) > 1e-9 {
		t.Fatalf("expected fixed-tick decay after 550 ms, got %v", got)
	}
	metrics := g.Cancel().Shake
	if host := metrics["host"]; host.AcceptedStrokes != 5 || host.PeakProgress != 35 || host.FullAtMS != nil {
		t.Fatalf("unexpected host metrics: %+v", host)
	}
	if guest := metrics["guest"]; guest.AcceptedStrokes != 1 || guest.MaxDeficit != 28 {
		t.Fatalf("unexpected guest metrics: %+v", guest)
	}
}

func TestV2ResolvesAtServerTickBoundary(t *testing.T) {
	for _, tc := range []struct {
		name    string
		guestAt time.Duration
		want    string
	}{
		{"same bucket", 99 * time.Millisecond, "draw"},
		{"next bucket", 100 * time.Millisecond, "win"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := &game{ids: []string{"host", "guest"}, alternating: true, players: []matchPlayer{{progress: 98}, {progress: 99}}}
			sendStrokes(t, g, "host", 1, 50*time.Millisecond, stroke{1, 50, 1})
			sendStrokes(t, g, "guest", 1, tc.guestAt, stroke{1, tc.guestAt.Milliseconds(), 1})
			final := g.Advance(200 * time.Millisecond).Result.(result)
			if final.Outcome != tc.want || (tc.want == "win" && (final.WinnerID == nil || *final.WinnerID != "host")) {
				t.Fatalf("unexpected result: %+v", final)
			}
		})
	}
	g := &game{ids: []string{"host", "guest"}, players: make([]matchPlayer, 2), alternating: true}
	if update := g.Advance(matchDuration); update.Result.(result).Outcome != "draw" || update.NextUpdate != 0 {
		t.Fatalf("unexpected timeout: %+v", update)
	}
}

func TestGroupDrawForLeadersInOneTick(t *testing.T) {
	module, err := NewV3().New([]string{"a", "b", "c", "d"})
	if err != nil {
		t.Fatal(err)
	}
	group := module.(*eliminationGame)
	group.players[2].progress, group.players[3].progress = 98, 99
	sendStrokes(t, group.game, "c", 1, 90*time.Millisecond, stroke{1, 90, 1})
	sendStrokes(t, group.game, "d", 1, 99*time.Millisecond, stroke{1, 99, -1})
	update := group.Advance(100 * time.Millisecond)
	if update.Result.(result).Outcome != "draw" || len(update.Scores) != 4 || update.Scores["c"] != 100 || update.Scores["d"] != 100 {
		t.Fatalf("unexpected group result: %+v", update)
	}
}

func TestGroupTimeoutIgnoresEliminatedLeader(t *testing.T) {
	module, err := NewV3().New([]string{"a", "b", "c"})
	if err != nil {
		t.Fatal(err)
	}
	group := module.(*eliminationGame)
	start := matchDuration - alternatingTick
	group.elapsed = start
	group.players[0] = matchPlayer{progress: 99, lastHit: start}
	group.players[1] = matchPlayer{progress: 30, lastHit: start}
	group.players[2] = matchPlayer{progress: 20, lastHit: start}
	group.Eliminate("a")
	update := group.Advance(matchDuration)
	final := update.Result.(result)
	if final.WinnerID == nil || *final.WinnerID != "b" || update.Scores["a"] != 99 {
		t.Fatalf("eliminated score changed the winner: %+v", update)
	}
}
