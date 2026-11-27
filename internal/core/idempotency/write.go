package idempotency

import (
	"context"
	"crypto/sha256"

	"github.com/emount4/udav-back/internal/core/apperror"
	"github.com/emount4/udav-back/internal/core/db"
)

var ErrConflict = apperror.New(apperror.Conflict, "IDEMPOTENCY_CONFLICT", "Этот ключ уже использован для другого запроса")

type Request struct {
	UserID      string
	Method      string
	Route       string
	Key         string
	Fingerprint [sha256.Size]byte
}

type Response struct {
	Status int
	Body   []byte
}

type Executor interface {
	// Execute сохраняет успешный ответ вместе с записью, выполненной через переданный DBTX.
	// Пустой ключ оставляет только транзакцию.
	Execute(context.Context, Request, func(db.DBTX) (Response, error)) (Response, error)
}
