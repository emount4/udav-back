package domain

import "time"

type RoomPhase string

const (
	PhaseWaiting   RoomPhase = "waiting"
	PhaseCountdown RoomPhase = "countdown"
	PhaseActive    RoomPhase = "active"
	PhaseFinished  RoomPhase = "finished"
)

type PlayerState struct {
	UserID    string
	Connected bool
	Ready     bool
	Progress  float64
}

type Stroke struct {
	N         uint64 `json:"n"`
	ElapsedMS int64  `json:"elapsedMs"`
	Direction int    `json:"direction"`
}

type Result struct {
	Outcome  string  `json:"outcome"`
	WinnerID *string `json:"winnerId"`
}

type RoomState struct {
	RoomID     string
	Phase      RoomPhase
	Sequence   uint64
	ServerTime time.Time
	StartsAt   *time.Time
	Players    []PlayerState
	Result     *Result
}

type LiveSession interface {
	Updates() <-chan RoomState
	Ready()
	Strokes(uint64, []Stroke)
	Close()
}
