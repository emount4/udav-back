package request

import (
	"net/http"

	"github.com/emount4/udav-back/internal/core/apperror"
	"github.com/google/uuid"
)

var ErrIdempotencyKey = apperror.New(apperror.InvalidInput, "INVALID_IDEMPOTENCY_KEY", "Передайте случайный UUIDv4 в Idempotency-Key")

func IdempotencyKey(r *http.Request) (string, bool) {
	keys := r.Header.Values("Idempotency-Key")
	if len(keys) != 1 || len(keys[0]) != 36 {
		return "", false
	}
	key, err := uuid.Parse(keys[0])
	if err != nil || key.Version() != 4 || key.Variant() != uuid.RFC4122 {
		return "", false
	}
	return key.String(), true
}
