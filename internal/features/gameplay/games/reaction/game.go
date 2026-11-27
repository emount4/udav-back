package reaction

import (
	"encoding/json"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/emount4/udav-back/internal/features/gameplay/domain"
	"github.com/emount4/udav-back/internal/features/gameplay/games/rounds"
)

type Module struct{}

func New() *Module { return &Module{} }

func (*Module) Definition() domain.Definition {
	return domain.Definition{ID: "reaction", MinPlayers: 2, MaxPlayers: 2, Duration: 22 * time.Second, RulesVersion: 1}
}

func (*Module) New(players []string) (domain.Game, error) {
	match, err := rounds.New(players)
	if err != nil {
		return nil, err
	}
	return &game{match: match, delay: func() time.Duration {
		return time.Duration(1200+rand.IntN(2101)) * time.Millisecond
	}}, nil
}

type game struct {
	match rounds.Match
	delay func() time.Duration
}

func (*game) AdvanceOnAction() {}

func (g *game) start(at time.Duration) {
	g.match.Number++
	g.match.Phase, g.match.Due = "wait", at+g.delay()
}

func (g *game) advance(elapsed time.Duration) {
	if len(g.match.Players) < 2 {
		return
	}
	if g.match.Number == 0 {
		g.start(0)
	}
	for g.match.Result == nil && elapsed >= g.match.Due {
		at := g.match.Due
		switch g.match.Phase {
		case "wait":
			g.match.Phase, g.match.Due = "signal", at+3*time.Second
			g.match.Events = append(g.match.Events, domain.GameEvent{
				Type:    "battle.reaction.signal",
				Payload: map[string]any{"round": g.match.Number},
				Times:   map[string]time.Duration{"signalAt": at, "deadlineAt": g.match.Due},
			})
		case "signal":
			g.match.Resolve(-1, "timeout", at)
		case "resolved":
			g.start(at)
		}
	}
}

func (g *game) Handle(player string, action domain.Action, elapsed time.Duration) error {
	var input struct {
		Round int `json:"round"`
	}
	index := slices.Index(g.match.Players, player)
	if index < 0 || len(g.match.Players) != 2 || action.Type != "battle.reaction.tap" || json.Unmarshal(action.Payload, &input) != nil {
		return domain.ErrInvalidAction
	}
	g.advance(elapsed)
	if g.match.Result != nil || input.Round != g.match.Number || g.match.Phase == "resolved" {
		return domain.ErrInvalidAction
	}
	if g.match.Phase == "wait" {
		g.match.Resolve(1-index, "false_start", elapsed)
	} else {
		g.match.Resolve(index, "tap", elapsed)
	}
	return nil
}

func (g *game) Advance(elapsed time.Duration) domain.Update {
	g.advance(elapsed)
	update := g.match.Snapshot(elapsed, nil)
	if update.Round.Phase == "wait" {
		update.Round.EndsAt = 0
	}
	return update
}

func (g *game) Cancel() domain.Update {
	g.match.Cancel()
	return g.match.Snapshot(0, nil)
}
