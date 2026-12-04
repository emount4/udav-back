package service

import (
	"context"
	"fmt"
	"time"

	"github.com/emount4/udav-back/internal/core/logger"
)

func (s *Service) Close() error {
	s.stopCleanup()
	<-s.cleanupDone
	return nil
}

func (s *Service) runCleanup(ctx context.Context, log logger.Logger) {
	defer close(s.cleanupDone)
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		s.cleanExpired(ctx, log)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Service) cleanExpired(ctx context.Context, log logger.Logger) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	// Запас после истечения формы даёт завершиться запросам, начатым до дедлайна.
	uploads, err := s.repo.Expired(ctx, time.Now().Add(-time.Hour), 50)
	if err != nil {
		if ctx.Err() == nil {
			log.Error(ctx, "List expired avatar uploads", logger.Field{Key: "error", Value: err})
		}
		return
	}
	for _, upload := range uploads {
		if ctx.Err() != nil {
			return
		}
		if err := s.removeExpired(ctx, upload.ID, upload.Confirmed); err != nil {
			log.Warn(ctx, "Clean expired avatar upload", logger.Field{Key: "uploadId", Value: upload.ID}, logger.Field{Key: "error", Value: err})
		}
	}
}

func (s *Service) removeExpired(ctx context.Context, id string, confirmed bool) error {
	if err := s.uploads.Delete(ctx, pendingKey(id)); err != nil {
		return fmt.Errorf("delete temporary avatar: %w", err)
	}
	if !confirmed {
		// Копия могла попасть в S3 до сбоя при фиксации подтверждения в базе.
		if err := s.assets.Delete(ctx, assetKey(id)); err != nil {
			return fmt.Errorf("delete unconfirmed avatar copy: %w", err)
		}
	}
	if err := s.repo.MarkCleaned(ctx, id, confirmed); err != nil {
		return fmt.Errorf("record cleanup of expired avatar: %w", err)
	}
	return nil
}
