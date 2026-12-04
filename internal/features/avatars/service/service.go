package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/emount4/udav-back/internal/core/apperror"
	"github.com/emount4/udav-back/internal/core/logger"
	"github.com/emount4/udav-back/internal/core/objectstorage"
	"github.com/emount4/udav-back/internal/features/avatars/domain"
	"github.com/google/uuid"
)

const (
	maxUploadBytes = 5 * 1024 * 1024
	uploadTTL      = 10 * time.Minute
	maxPending     = 3
	maxPerHour     = 10
)

var (
	errUploadType    = apperror.New(apperror.InvalidInput, "INVALID_AVATAR_CONTENT_TYPE", "Доступные форматы аватара: JPEG, PNG и WebP")
	errUploadSize    = apperror.New(apperror.InvalidInput, "INVALID_AVATAR_SIZE", "Укажите размер изображения от 1 байта до 5 МиБ")
	errUploadMissing = apperror.New(apperror.NotFound, "AVATAR_UPLOAD_NOT_FOUND", "Загрузка аватара не найдена")
	errUploadExpired = apperror.New(apperror.Conflict, "AVATAR_UPLOAD_EXPIRED", "Срок загрузки аватара истёк")
	errUploadPending = apperror.New(apperror.Conflict, "AVATAR_UPLOAD_INCOMPLETE", "Дождитесь загрузки файла в хранилище")
	errUploadChanged = apperror.New(apperror.Conflict, "AVATAR_UPLOAD_CHANGED", "Файл изменился во время проверки. Повторите подтверждение")
	errUploadBusy    = apperror.New(apperror.Conflict, "AVATAR_UPLOAD_CONFIRMING", "Загрузка уже подтверждается")
	errUploadQuota   = apperror.New(apperror.RateLimited, "AVATAR_UPLOAD_LIMIT", "Лимит загрузок аватаров исчерпан")
	errValidatorBusy = apperror.New(apperror.Unavailable, "AVATAR_VALIDATION_BUSY", "Проверка аватаров занята. Повторите подтверждение позже")
	errImage         = apperror.New(apperror.InvalidInput, "INVALID_AVATAR_IMAGE", "Файл не соответствует указанному формату, размеру или допустимым размерам изображения")
	errAvatarMissing = apperror.New(apperror.NotFound, "AVATAR_NOT_FOUND", "Аватар не найден")
)

type Transfer interface {
	objectstorage.UploadSigner
	objectstorage.UploadCopier
}

type Service struct {
	repo        domain.Repository
	uploads     objectstorage.Store
	assets      objectstorage.Store
	transfer    Transfer
	validators  chan struct{}
	stopCleanup context.CancelFunc
	cleanupDone chan struct{}
}

func Open(repo domain.Repository, uploads, assets objectstorage.Store, transfer Transfer, log logger.Logger) *Service {
	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{
		repo: repo, uploads: uploads, assets: assets, transfer: transfer,
		validators: make(chan struct{}, 4), stopCleanup: cancel, cleanupDone: make(chan struct{}),
	}
	go s.runCleanup(ctx, log)
	return s
}

func (s *Service) Create(ctx context.Context, ownerID, contentType string, size int64) (domain.SignedUpload, error) {
	switch contentType {
	case "image/jpeg", "image/png", "image/webp":
	default:
		return domain.SignedUpload{}, errUploadType
	}
	if size < 1 || size > maxUploadBytes {
		return domain.SignedUpload{}, errUploadSize
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	id, err := uuid.NewRandom()
	if err != nil {
		return domain.SignedUpload{}, fmt.Errorf("generate avatar upload ID: %w", err)
	}
	upload := domain.Upload{
		ID: id.String(), ContentType: contentType, SizeBytes: size,
		ExpiresAt: time.Now().UTC().Truncate(time.Second).Add(uploadTTL),
	}
	form, err := s.transfer.PresignUpload(ctx, objectstorage.UploadRequest{
		Key: pendingKey(upload.ID), ContentType: contentType, MaxBytes: size, ExpiresAt: upload.ExpiresAt,
	})
	if err != nil {
		return domain.SignedUpload{}, fmt.Errorf("sign avatar upload: %w", err)
	}
	if err := s.repo.Create(ctx, ownerID, upload, maxPending, maxPerHour); err != nil {
		if errors.Is(err, domain.ErrQuota) {
			return domain.SignedUpload{}, errUploadQuota
		}
		return domain.SignedUpload{}, fmt.Errorf("save avatar upload: %w", err)
	}
	return domain.SignedUpload{ID: upload.ID, ExpiresAt: upload.ExpiresAt, URL: form.URL, Fields: form.Fields}, nil
}

func (s *Service) Confirm(ctx context.Context, ownerID, rawID string) (domain.Upload, error) {
	id, err := uuid.Parse(rawID)
	if err != nil || len(rawID) != 36 {
		return domain.Upload{}, errUploadMissing
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	upload, err := s.repo.Confirm(ctx, ownerID, id.String(), func(upload domain.Upload) (domain.Image, error) {
		if !time.Now().Before(upload.ExpiresAt) {
			return domain.Image{}, errUploadExpired
		}
		select {
		case s.validators <- struct{}{}:
			defer func() { <-s.validators }()
		default:
			return domain.Image{}, errValidatorBusy
		}
		return s.verifyAndCopy(ctx, upload)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Upload{}, errUploadMissing
	}
	if errors.Is(err, domain.ErrBusy) {
		return domain.Upload{}, errUploadBusy
	}
	if err != nil {
		return domain.Upload{}, fmt.Errorf("complete avatar upload: %w", err)
	}
	return upload, nil
}

func (s *Service) OwnsAvatar(ctx context.Context, ownerID, id string) (bool, error) {
	owned, err := s.repo.Owns(ctx, ownerID, id)
	if err != nil {
		return false, fmt.Errorf("check available avatar: %w", err)
	}
	return owned, nil
}

func (*Service) AvatarURL(id string) string { return domain.PublicURL(id) }

func (s *Service) Read(ctx context.Context, rawID string) (io.ReadCloser, domain.Upload, error) {
	id, err := uuid.Parse(rawID)
	if err != nil || len(rawID) != 36 {
		return nil, domain.Upload{}, errAvatarMissing
	}
	upload, err := s.repo.Published(ctx, id.String())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.Upload{}, errAvatarMissing
	}
	if err != nil {
		return nil, domain.Upload{}, fmt.Errorf("read published avatar record: %w", err)
	}
	body, metadata, err := s.assets.Get(ctx, assetKey(upload.ID))
	if err != nil {
		return nil, domain.Upload{}, fmt.Errorf("read published avatar object: %w", err)
	}
	if metadata.Size != upload.SizeBytes || metadata.ContentType != upload.ContentType {
		return nil, domain.Upload{}, errors.Join(fmt.Errorf("published avatar metadata differs from record"), body.Close())
	}
	return body, upload, nil
}

func pendingKey(id string) string { return "pending/" + id }
func assetKey(id string) string   { return "avatars/" + id }
