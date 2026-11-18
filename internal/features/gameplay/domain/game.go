package domain

import (
	"encoding/json"
	"time"
)

type Definition struct {
	ID         string
	MinPlayers int
	MaxPlayers int
	Duration   time.Duration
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
type Update struct {
	Players    map[string]any
	Result     any
	NextUpdate time.Duration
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
