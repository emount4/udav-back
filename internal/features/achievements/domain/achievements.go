package domain

import (
	"context"
	"errors"
	"time"

	"github.com/emount4/udav-back/internal/features/gameplay/domain"
)

const (
	FullShowcase = "full-showcase"
	UnlockedTen  = "unlocked-10"
)

var (
	ErrShowcaseVersion = errors.New("achievement showcase version conflict")
	ErrShowcaseLocked  = errors.New("showcase achievement not unlocked")
)

type Progress struct {
	Played, Wins, Losses, RankedPlayed, Opponents int64
}

type Activity struct {
	LastBattle   time.Time       `json:"lastBattle"`
	LastDay      int64           `json:"lastDay"`
	DayBattles   int64           `json:"dayBattles"`
	BestDay      int64           `json:"bestDay"`
	DayStreak    int64           `json:"dayStreak"`
	BestDays     int64           `json:"bestDays"`
	WinStreak    int64           `json:"winStreak"`
	BestWins     int64           `json:"bestWins"`
	LossStreak   int64           `json:"lossStreak"`
	BestLosses   int64           `json:"bestLosses"`
	NightBattles int64           `json:"nightBattles"`
	Milestones   map[string]bool `json:"milestones,omitempty"`
}

type MatchFacts struct {
	Played       bool
	Won, Lost    bool
	FinishedAt   time.Time
	FinishReason string
	FirstOnBoard bool
	RatingGap    int
	Shake        *domain.ShakeMetrics
}

type Showcase struct {
	AchievementIDs []string `json:"achievementIds"`
	Version        int64    `json:"version"`
}

type Collection struct {
	Progress Progress
	Activity Activity
	Unlocks  map[string]time.Time
	Showcase Showcase
}

type Item struct {
	AchievementID string     `json:"achievementId"`
	Name          string     `json:"name"`
	Description   string     `json:"description"`
	Art           string     `json:"art"`
	State         string     `json:"state"`
	Current       int64      `json:"current"`
	Target        int64      `json:"target"`
	UnlockedAt    *time.Time `json:"unlockedAt"`
}

type View struct {
	Items    []Item   `json:"items"`
	Showcase Showcase `json:"showcase"`
}

type Repository interface {
	Collection(ctx context.Context, userID string) (Collection, error)
	SaveShowcase(ctx context.Context, userID string, showcase Showcase) (Showcase, error)
	// ProcessNext фиксирует прогресс и отметку о завершении обработки одной транзакцией.
	ProcessNext(ctx context.Context, evaluate func(Progress, Activity, MatchFacts) (Activity, []string)) (bool, error)
}
