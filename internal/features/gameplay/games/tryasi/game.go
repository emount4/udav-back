package tryasi

import (
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/emount4/udav-back/internal/features/gameplay/domain"
	"github.com/google/uuid"
)

const ID = "shake"
const LegacyVersion = 1
const AlternatingVersion = 2
const GroupVersion = 3
const maxGroupPlayers = 4

const (
	matchDuration   = 120 * time.Second
	matchTick       = 50 * time.Millisecond
	alternatingTick = 100 * time.Millisecond
	decayGrace      = 550 * time.Millisecond
	strokeGapMS     = 180
)

type Module struct{ version int }

func New() *Module { return &Module{version: LegacyVersion} }

func NewV2() *Module { return &Module{version: AlternatingVersion} }

func NewV3() *Module { return &Module{version: GroupVersion} }

func (m *Module) Definition() domain.Definition {
	definition := domain.Definition{ID: ID, MinPlayers: 2, MaxPlayers: 2, Duration: matchDuration, RulesVersion: m.version}
	if m.version == GroupVersion {
		definition.MinPlayers, definition.MaxPlayers = 3, maxGroupPlayers
	}
	return definition
}

func (m *Module) New(players []string) (domain.Game, error) {
	if len(players) < 1 || len(players) > m.Definition().MaxPlayers {
		return nil, fmt.Errorf("create tryasi game: invalid players")
	}
	for i, user := range players {
		if user == "" || slices.Contains(players[:i], user) {
			return nil, fmt.Errorf("create tryasi game: invalid player at seat %d", i+1)
		}
	}
	modern := m.version != LegacyVersion
	g := &game{ids: slices.Clone(players), players: make([]matchPlayer, len(players)), alternating: modern}
	if modern {
		return &eliminationGame{game: g}, nil
	}
	return g, nil
}

type game struct {
	ids         []string
	players     []matchPlayer
	elapsed     time.Duration
	result      *result
	alternating bool
}

type matchPlayer struct {
	progress        float64
	lastHit         time.Duration
	lastSeq         uint64
	lastN           uint64
	elapsedMS       int64
	direction       int
	pending         int
	bucket          []stroke
	eliminated      bool
	peakProgress    float64
	maxDeficit      float64
	fullAt          time.Duration
	acceptedStrokes int
}

type stroke struct {
	N         uint64 `json:"n"`
	ElapsedMS int64  `json:"elapsedMs"`
	Direction int    `json:"direction"`
}

type result = domain.Outcome

func (g *game) Handle(userID string, action domain.Action, elapsed time.Duration) error {
	if action.Type != "battle.strokes" {
		return fmt.Errorf("handle tryasi action: unknown type %q", action.Type)
	}
	var payload struct {
		Strokes []stroke `json:"strokes"`
	}
	if err := json.Unmarshal(action.Payload, &payload); err != nil {
		return fmt.Errorf("decode tryasi strokes: %w", err)
	}
	index := slices.Index(g.ids, userID)
	if index < 0 {
		return fmt.Errorf("handle tryasi action: unknown player")
	}
	id, err := uuid.Parse(action.ID)
	if err != nil || id == uuid.Nil || g.result != nil || elapsed < 0 || elapsed >= matchDuration || action.Sequence == 0 || len(payload.Strokes) > 2 {
		return nil
	}
	player := &g.players[index]
	if player.eliminated {
		return domain.ErrInvalidAction
	}
	if action.Sequence <= player.lastSeq {
		return nil
	}
	player.lastSeq = action.Sequence
	serverMS := elapsed.Milliseconds()
	var futureLimit int64 = 150
	if g.alternating {
		// Приём на границе тика относится к следующему окну.
		g.advanceTicks(elapsed)
		if g.result != nil {
			return nil
		}
		futureLimit = 100
		slices.SortStableFunc(payload.Strokes, compareStrokes)
	}
	var firstMS int64
	for i, stroke := range payload.Strokes {
		if i == 0 {
			firstMS = stroke.ElapsedMS
		}
		if stroke.N == 0 || stroke.N <= player.lastN || stroke.ElapsedMS < 0 ||
			stroke.ElapsedMS < serverMS-1000 || stroke.ElapsedMS > serverMS+futureLimit ||
			stroke.ElapsedMS < firstMS || stroke.ElapsedMS-firstMS > 200 ||
			(stroke.Direction != -1 && stroke.Direction != 1) {
			continue
		}
		if g.alternating {
			player.bucket = append(player.bucket, stroke)
			continue
		}
		player.accept(stroke, false)
	}
	return nil
}

func (g *game) Advance(elapsed time.Duration) domain.Update {
	if g.alternating {
		g.advanceTicks(elapsed)
		update := g.snapshot()
		if g.result == nil && g.elapsed < matchDuration {
			update.NextUpdate = g.elapsed + alternatingTick - max(elapsed, g.elapsed)
		} else {
			update.NextUpdate = 0
		}
		return update
	}
	if g.result != nil {
		return g.snapshot()
	}
	elapsed = max(g.elapsed, min(elapsed, matchDuration))
	g.applyTick(elapsed)
	return g.snapshot()
}

func (g *game) advanceTicks(elapsed time.Duration) {
	for g.result == nil && g.elapsed+alternatingTick <= min(elapsed, matchDuration) {
		g.applyTick(g.elapsed + alternatingTick)
	}
}

func (g *game) applyTick(elapsed time.Duration) {
	remaining := 0
	highest := 0.0
	for i := range g.players {
		player := &g.players[i]
		if player.eliminated {
			continue
		}
		remaining++
		if g.alternating && len(player.bucket) > 0 {
			slices.SortStableFunc(player.bucket, compareStrokes)
			for _, stroke := range player.bucket {
				player.accept(stroke, true)
			}
			player.bucket = player.bucket[:0]
		}
		player.advance(g.elapsed, elapsed)
		player.peakProgress = max(player.peakProgress, player.progress)
		if player.progress >= 100 && player.fullAt == 0 {
			player.fullAt = elapsed
		}
		highest = max(highest, player.progress)
	}
	// Сравниваем шкалы после обработки всех движений тика. Выбывшие больше не меняют метрики.
	for i := range g.players {
		player := &g.players[i]
		if !player.eliminated {
			player.maxDeficit = max(player.maxDeficit, highest-player.progress)
		}
	}
	g.elapsed = elapsed
	if remaining < 2 || (highest < 100 && elapsed < matchDuration) {
		return
	}
	winner := -1
	for i, player := range g.players {
		if player.eliminated || math.Abs(highest-player.progress) > 1e-9 {
			continue
		}
		if winner >= 0 {
			g.result = &result{Outcome: "draw"}
			return
		}
		winner = i
	}
	g.result = &result{Outcome: "win", WinnerID: &g.ids[winner]}
}

func (g *game) Cancel() domain.Update {
	if g.result == nil {
		g.result = &result{Outcome: "canceled"}
	}
	return g.snapshot()
}

func (g *game) snapshot() domain.Update {
	update := domain.Update{Players: make(map[string]any, len(g.ids))}
	for i, id := range g.ids {
		update.Players[id] = struct {
			Progress float64 `json:"progress"`
		}{g.players[i].progress}
	}
	if g.result != nil {
		update.Result = *g.result
		update.Scores = make(map[string]float64, len(g.ids))
		update.Shake = make(map[string]domain.ShakeMetrics, len(g.ids))
		for i, id := range g.ids {
			player := g.players[i]
			update.Scores[id] = player.progress
			metrics := domain.ShakeMetrics{ElapsedMS: g.elapsed.Milliseconds(), PeakProgress: player.peakProgress,
				MaxDeficit: player.maxDeficit, AcceptedStrokes: player.acceptedStrokes}
			if player.fullAt > 0 {
				fullAt := player.fullAt.Milliseconds()
				metrics.FullAtMS = &fullAt
			}
			update.Shake[id] = metrics
		}
	} else {
		update.NextUpdate = min(matchTick, matchDuration-g.elapsed)
	}
	return update
}

func compareStrokes(a, b stroke) int { return cmp.Compare(a.N, b.N) }

func (p *matchPlayer) accept(stroke stroke, alternating bool) {
	if stroke.N <= p.lastN || (p.lastN != 0 && stroke.ElapsedMS-p.elapsedMS < strokeGapMS) ||
		(alternating && stroke.Direction == p.direction) {
		return
	}
	p.lastN, p.elapsedMS, p.direction = stroke.N, stroke.ElapsedMS, stroke.Direction
	p.pending++
	p.acceptedStrokes++
}

func (p *matchPlayer) advance(previous, now time.Duration) {
	decayFrom := max(previous, p.lastHit+decayGrace)
	if now > decayFrom {
		p.progress = max(0, p.progress-7*(now-decayFrom).Seconds())
	}
	if p.pending > 0 {
		p.progress = min(100, p.progress+7*float64(p.pending))
		p.lastHit = now
		p.pending = 0
	}
}
