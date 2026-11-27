package domain

import (
	"time"

	"github.com/google/uuid"
)

const HeartbeatInterval = 10 * time.Second
const PresenceTTL = 30 * time.Second

type Event struct {
	ID      string
	Type    string
	Time    time.Time
	Payload any
}

func NewEvent(kind string, now time.Time, payload any) Event {
	return Event{ID: uuid.NewString(), Type: kind, Time: now, Payload: payload}
}

type Presence struct {
	Online bool `json:"online"`
}

type Connection interface {
	Events() <-chan Event
	Done() <-chan struct{}
	Alive() bool
	Pong()
	Close()
}
