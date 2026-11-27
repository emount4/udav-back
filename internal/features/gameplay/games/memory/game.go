package memory

import (
	"encoding/json"
	"math/rand/v2"
	"slices"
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

type Module struct{}

func New() *Module { return &Module{} }

func (*Module) Definition() domain.Definition {
	return domain.Definition{ID: "memory", MinPlayers: 2, MaxPlayers: 2, Duration: 45 * time.Second, RulesVersion: 1}
}

func (*Module) New(players []string) (domain.Game, error) {
	match, err := rounds.New(players)
	if err != nil {
		return nil, err
	}
	return &game{match: match, digit: func() int { return 1 + rand.IntN(4) }}, nil
}

type game struct {
	match     rounds.Match
	digit     func() int
	sequence  []int
	entered   [2]int
	flash     *domain.Flash
	watchEnds time.Duration
	nextFlash int
}

func (*game) AdvanceOnAction() {}

func (g *game) start(at time.Duration) {
	g.match.Number++
	g.sequence = make([]int, g.match.Number+2)
	for i := range g.sequence {
		g.sequence[i] = g.digit()
	}
	g.entered = [2]int{}
	g.flash = nil
	g.nextFlash = 0
	g.match.Phase, g.match.Due = "watch", at+firstFlash
	g.watchEnds = g.match.Due + time.Duration(len(g.sequence))*flashInterval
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
		case "watch":
			switch {
			case g.flash != nil:
				g.flash = nil
				g.match.Due = at + flashInterval - flashDuration
			case g.nextFlash == len(g.sequence):
				g.match.Phase, g.match.Due = "input", at+inputDuration
			default:
				index := g.nextFlash
				g.nextFlash++
				g.flash = &domain.Flash{Round: g.match.Number, Index: index, Value: g.sequence[index], ShowAt: at, HideAt: at + flashDuration}
				g.match.Due = g.flash.HideAt
				if elapsed < g.flash.HideAt {
					g.match.Events = append(g.match.Events, domain.GameEvent{
						Type:    "battle.memory.flash",
						Payload: map[string]any{"round": g.match.Number, "index": index, "value": g.flash.Value},
						Times:   map[string]time.Duration{"showAt": at, "hideAt": g.flash.HideAt},
					})
				}
			}
		case "input":
			g.match.Resolve(-1, "timeout", at)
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
	index := slices.Index(g.match.Players, player)
	if index < 0 || len(g.match.Players) != 2 || action.Type != "battle.memory.press" ||
		json.Unmarshal(action.Payload, &input) != nil || input.Index == nil || input.Value < 1 || input.Value > 4 {
		return domain.ErrInvalidAction
	}
	g.advance(elapsed)
	if g.match.Result != nil || g.match.Phase != "input" || input.Round != g.match.Number ||
		*input.Index != g.entered[index] || *input.Index >= len(g.sequence) {
		return domain.ErrInvalidAction
	}
	if g.sequence[*input.Index] != input.Value {
		g.match.Resolve(1-index, "wrong_digit", elapsed)
		return nil
	}
	g.entered[index]++
	if g.entered[index] == len(g.sequence) {
		g.match.Resolve(index, "completed", elapsed)
	}
	return nil
}

func (g *game) Advance(elapsed time.Duration) domain.Update {
	g.advance(elapsed)
	update := g.match.Snapshot(elapsed, g.entered[:])
	update.Round.Length = len(g.sequence)
	if g.match.Phase == "watch" {
		update.Round.EndsAt = g.watchEnds
		update.Round.Flash = g.flash
	}
	return update
}

func (g *game) Cancel() domain.Update {
	g.match.Cancel()
	return g.match.Snapshot(0, g.entered[:])
}
