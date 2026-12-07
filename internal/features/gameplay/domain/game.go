package domain

import (
	"encoding/json"
	"errors"
	"time"
)

type Definition struct {
	ID           string
	MinPlayers   int
	MaxPlayers   int
	Duration     time.Duration
	RulesVersion int
}

type Action struct {
	Type     string
	ID       string
	Sequence uint64
	Payload  json.RawMessage
}

// Update содержит новый снимок. Игровые поля и итог принадлежат модулю.
// Players содержит JSON-объекты дополнительных полей. После публикации снимок не изменяется.
// Result равен nil до завершения, NextUpdate равен нулю при ожидании следующего действия.
// SnapshotNow запрашивает немедленный снимок при изменении состояния без смены фазы.
type Update struct {
	Players     map[string]any
	Result      any
	NextUpdate  time.Duration
	Round       *RoundState
	Events      []GameEvent
	Scores      map[string]float64
	Shake       map[string]ShakeMetrics
	SnapshotNow bool
}

// ShakeMetrics хранит факты завершённой партии для проверки достижений.
type ShakeMetrics struct {
	ElapsedMS       int64
	PeakProgress    float64
	MaxDeficit      float64
	FullAtMS        *int64
	AcceptedStrokes int
}

type RoundState struct {
	Number int
	Phase  string
	EndsAt time.Duration
	Length int
	Flash  *Flash
}

type Flash struct {
	Round, Index, Value int
	ShowAt, HideAt      time.Duration
}

// GameEvent holds an immutable payload. Time fields are offsets from the server start.
type GameEvent struct {
	Type    string
	Payload map[string]any
	Times   map[string]time.Duration
}

type Outcome struct {
	Outcome  string  `json:"outcome"`
	WinnerID *string `json:"winnerId"`
}

var ErrInvalidAction = errors.New("invalid game action")

type ActionDriven interface {
	Game
	AdvanceOnAction()
}

type EliminationGame interface {
	Game
	Eliminate(userID string)
	Eliminated(userID string) bool
}

type Module interface {
	Definition() Definition
	// New создаёт изолированную игру. Состав может быть неполным, пока комната собирает участников.
	New(players []string) (Game, error)
}

// Game принадлежит одной сессии. Сервис последовательно передаёт действия и время от старта.
type Game interface {
	Handle(userID string, action Action, elapsed time.Duration) error
	Advance(elapsed time.Duration) Update
	Cancel() Update
}
