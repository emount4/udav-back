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
	Data      any
}

type RoomState struct {
	RoomID     string
	Phase      RoomPhase
	Sequence   uint64
	ServerTime time.Time
	StartsAt   *time.Time
	Players    []PlayerState
	Result     any
}

type LiveSession interface {
	Updates() <-chan RoomState
	Ready()
	Handle(Action) error
	Close()
}
