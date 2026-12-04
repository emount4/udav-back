package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"

	"github.com/emount4/udav-back/internal/core/objectstorage"
	"github.com/emount4/udav-back/internal/features/avatars/domain"
	_ "golang.org/x/image/webp"
)

const maxImageSide = 2048

func (s *Service) verifyAndCopy(ctx context.Context, upload domain.Upload) (domain.Image, error) {
	key := pendingKey(upload.ID)
	body, metadata, err := s.uploads.Get(ctx, key)
	if errors.Is(err, objectstorage.ErrNotFound) {
		return domain.Image{}, errUploadPending
	}
	if err != nil {
		return domain.Image{}, fmt.Errorf("read pending avatar: %w", err)
	}
	defer body.Close()
	if upload.SizeBytes < 1 || upload.SizeBytes > maxUploadBytes || metadata.Size != upload.SizeBytes || metadata.ContentType != upload.ContentType {
		return domain.Image{}, errImage
	}
	data, err := io.ReadAll(io.LimitReader(body, upload.SizeBytes+1))
	if err != nil {
		return domain.Image{}, fmt.Errorf("read avatar data: %w", err)
	}
	if int64(len(data)) != upload.SizeBytes {
		return domain.Image{}, errImage
	}
	info, err := verifyImage(data, upload.ContentType)
	if err != nil {
		return domain.Image{}, err
	}
	// Метаданные взяты из того же GET, что и байты. Подмена временного объекта сорвёт копирование.
	err = s.transfer.CopyUpload(ctx, objectstorage.CopyUploadRequest{
		SourceKey: key, SourceETag: metadata.ETag, SourceVersionID: metadata.VersionID,
		DestinationKey: assetKey(upload.ID), ContentType: upload.ContentType,
	})
	if errors.Is(err, objectstorage.ErrObjectChanged) || errors.Is(err, objectstorage.ErrNotFound) {
		return domain.Image{}, errUploadChanged
	}
	if err != nil {
		return domain.Image{}, fmt.Errorf("copy verified avatar: %w", err)
	}
	return info, nil
}

func verifyImage(data []byte, contentType string) (domain.Image, error) {
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || mimeForFormat(format) != contentType || config.Width < 1 || config.Height < 1 ||
		config.Width > maxImageSide || config.Height > maxImageSide {
		return domain.Image{}, errImage
	}
	// Проверяем заголовок до декодирования, чтобы ограничить выделение памяти.
	decoded, _, err := image.Decode(bytes.NewReader(data))
	if err != nil || decoded.Bounds().Dx() != config.Width || decoded.Bounds().Dy() != config.Height {
		return domain.Image{}, errImage
	}
	digest := sha256.Sum256(data)
	return domain.Image{Width: config.Width, Height: config.Height, SHA256: hex.EncodeToString(digest[:])}, nil
}

func mimeForFormat(format string) string {
	switch format {
	case "jpeg", "png", "webp":
		return "image/" + format
	default:
		return ""
	}
}
