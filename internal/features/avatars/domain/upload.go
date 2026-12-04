package domain

import (
	"context"
	"errors"
	"time"
)

var (
	ErrQuota = errors.New("avatar upload quota reached")
	ErrBusy  = errors.New("avatar upload is locked")
)

type Upload struct {
	ID          string
	ContentType string
	SizeBytes   int64
	ExpiresAt   time.Time
	Confirmed   bool
	Image       Image
}

type Image struct {
	Width, Height int
	SHA256        string
}

func PublicURL(id string) string { return "/v1/avatars/" + id }

type SignedUpload struct {
	ID        string
	ExpiresAt time.Time
	URL       string
	Fields    map[string]string
}

type Repository interface {
	Create(ctx context.Context, ownerID string, upload Upload, maxPending, maxPerHour int) error
	// Confirm блокирует заявку. Проверка файла выполняется только для ещё не подтверждённой заявки.
	Confirm(ctx context.Context, ownerID, id string, verify func(Upload) (Image, error)) (Upload, error)
	Owns(ctx context.Context, ownerID, id string) (bool, error)
	Published(ctx context.Context, id string) (Upload, error)
	Expired(ctx context.Context, cutoff time.Time, limit int) ([]Upload, error)
	MarkCleaned(ctx context.Context, id string, confirmed bool) error
}
