package memory

import (
	"encoding/json"
	"math/rand/v2"
	"time"

	"github.com/emount4/udav-back/internal/features/gameplay/domain"
	"github.com/emount4/udav-back/internal/features/gameplay/games/rounds"
)

const (
	firstFlash    = 500 * time.Millisecond
	flashInterval = 650 * time.Millisecond
	flashDuration = 460 * time.Millisecond
	inputDuration = 10 * time.Second
)

type Module struct{ group bool }

func New() *Module { return &Module{} }

func NewGroup() *Module { return &Module{group: true} }

func (m *Module) Definition() domain.Definition {
	definition := domain.Definition{ID: "memory", MinPlayers: 2, MaxPlayers: 2, Duration: 45 * time.Second, RulesVersion: 1}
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
	return &game{Match: match, entered: make([]int, len(players)), digit: func() int { return 1 + rand.IntN(4) }}, nil
}

type game struct {
	rounds.Match
	digit     func() int
	sequence  []int
	entered   []int
	flash     *domain.Flash
	watchEnds time.Duration
	nextFlash int
}

func (*game) AdvanceOnAction() {}

func (g *game) start(at time.Duration) {
	g.StartRound()
	g.sequence = make([]int, g.Number+2)
	for i := range g.sequence {
		g.sequence[i] = g.digit()
	}
	g.entered = make([]int, g.PlayerCount())
	g.flash = nil
	g.nextFlash = 0
	g.Phase, g.Due = "watch", at+firstFlash
	g.watchEnds = g.Due + time.Duration(len(g.sequence))*flashInterval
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
		case "watch":
			switch {
			case g.flash != nil:
				g.flash = nil
				g.Due = at + flashInterval - flashDuration
			case g.nextFlash == len(g.sequence):
				g.Phase, g.Due = "input", at+inputDuration
			default:
				index := g.nextFlash
				g.nextFlash++
				g.flash = &domain.Flash{Round: g.Number, Index: index, Value: g.sequence[index], ShowAt: at, HideAt: at + flashDuration}
				g.Due = g.flash.HideAt
				if elapsed < g.flash.HideAt {
					g.Events = append(g.Events, domain.GameEvent{
						Type:    "battle.memory.flash",
						Payload: map[string]any{"round": g.Number, "index": index, "value": g.flash.Value},
						Times:   map[string]time.Duration{"showAt": at, "hideAt": g.flash.HideAt},
					})
				}
			}
		case "input":
			g.Resolve(-1, "timeout", at)
		case "resolved":
			g.start(at)
		}
	}
}

func (g *game) Handle(player string, action domain.Action, elapsed time.Duration) error {
	var input struct {
		Round int  `json:"round"`
		Index *int `json:"index"`
		Value int  `json:"value"`
	}
	index := g.PlayerIndex(player)
	if index < 0 || g.ActiveCount() < 2 || action.Type != "battle.memory.press" ||
		json.Unmarshal(action.Payload, &input) != nil || input.Index == nil || input.Value < 1 || input.Value > 4 {
		return domain.ErrInvalidAction
	}
	g.advance(elapsed)
	if !g.CanPlay(index) || g.Result != nil || g.Phase != "input" || input.Round != g.Number ||
		*input.Index != g.entered[index] || *input.Index >= len(g.sequence) {
		return domain.ErrInvalidAction
	}
	if g.sequence[*input.Index] != input.Value {
		g.FailAttempt(index, "wrong_digit", elapsed)
		return nil
	}
	g.entered[index]++
	if g.entered[index] == len(g.sequence) {
		g.Resolve(index, "completed", elapsed)
	}
	return nil
}

func (g *game) Advance(elapsed time.Duration) domain.Update {
	g.advance(elapsed)
	update := g.Snapshot(elapsed, g.entered)
	update.Round.Length = len(g.sequence)
	if g.Phase == "watch" {
		update.Round.EndsAt = g.watchEnds
		update.Round.Flash = g.flash
	}
	return update
}

func (g *game) Cancel() domain.Update {
	g.Match.Cancel()
	return g.Snapshot(0, g.entered)
}
