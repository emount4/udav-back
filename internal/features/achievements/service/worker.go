package service

import (
	"context"
	"time"

	"github.com/emount4/udav-back/internal/core/logger"
)

func (a *Achievements) run(ctx context.Context, log logger.Logger) {
	defer close(a.done)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		for i := 0; i < 32 && ctx.Err() == nil; i++ {
			attempt, cancel := context.WithTimeout(ctx, 3*time.Second)
			processed, err := a.repo.ProcessNext(attempt, a.evaluate)
			cancel()
			if err != nil && ctx.Err() == nil {
				log.Error(ctx, "Process battle achievements", logger.Field{Key: "error", Value: err})
			}
			if err != nil || !processed {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
