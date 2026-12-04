package reaction

import (
	"encoding/json"
	"math/rand/v2"
	"time"

	"github.com/emount4/udav-back/internal/features/gameplay/domain"
	"github.com/emount4/udav-back/internal/features/gameplay/games/rounds"
)

type Module struct{ group bool }

func New() *Module { return &Module{} }

func NewGroup() *Module { return &Module{group: true} }

func (m *Module) Definition() domain.Definition {
	definition := domain.Definition{ID: "reaction", MinPlayers: 2, MaxPlayers: 2, Duration: 22 * time.Second, RulesVersion: 1}
	if m.group {
		definition.MinPlayers, definition.MaxPlayers, definition.RulesVersion = 3, 4, 2
	}
	return definition
}

func (m *Module) New(players []string) (domain.Game, error) {
	match, err := rounds.New(players, m.Definition().MaxPlayers)
	if err != nil {
		return nil, err
	}
	return &game{Match: match, delay: func() time.Duration {
		return time.Duration(1200+rand.IntN(2101)) * time.Millisecond
	}}, nil
}

type game struct {
	rounds.Match
	delay func() time.Duration
}

func (*game) AdvanceOnAction() {}

func (g *game) start(at time.Duration) {
	g.StartRound()
	g.Phase, g.Due = "wait", at+g.delay()
}

func (g *game) advance(elapsed time.Duration) {
	if g.ActiveCount() < 2 {
		return
	}
	if g.Number == 0 {
		g.start(0)
	}
	g.ResolveIfNoEligible(elapsed)
	for g.Result == nil && elapsed >= g.Due {
		at := g.Due
		switch g.Phase {
		case "wait":
			g.Phase, g.Due = "signal", at+3*time.Second
			g.Events = append(g.Events, domain.GameEvent{
				Type:    "battle.reaction.signal",
				Payload: map[string]any{"round": g.Number},
				Times:   map[string]time.Duration{"signalAt": at, "deadlineAt": g.Due},
			})
		case "signal":
			g.Resolve(-1, "timeout", at)
		case "resolved":
			g.start(at)
		}
	}
}

func (g *game) Handle(player string, action domain.Action, elapsed time.Duration) error {
	var input struct {
		Round int `json:"round"`
	}
	index := g.PlayerIndex(player)
	if index < 0 || g.ActiveCount() < 2 || action.Type != "battle.reaction.tap" || json.Unmarshal(action.Payload, &input) != nil {
		return domain.ErrInvalidAction
	}
	g.advance(elapsed)
	if !g.CanPlay(index) || g.Result != nil || input.Round != g.Number || g.Phase == "resolved" {
		return domain.ErrInvalidAction
	}
	if g.Phase == "wait" {
		g.FailAttempt(index, "false_start", elapsed)
	} else {
		g.Resolve(index, "tap", elapsed)
	}
	return nil
}

func (g *game) Advance(elapsed time.Duration) domain.Update {
	g.advance(elapsed)
	update := g.Snapshot(elapsed, nil)
	if update.Round.Phase == "wait" {
		update.Round.EndsAt = 0
	}
	return update
}

func (g *game) Cancel() domain.Update {
	g.Match.Cancel()
	return g.Snapshot(0, nil)
}
