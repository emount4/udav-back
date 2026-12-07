package service

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"time"
	_ "time/tzdata"

	"github.com/emount4/udav-back/internal/core/apperror"
	"github.com/emount4/udav-back/internal/core/logger"
	"github.com/emount4/udav-back/internal/features/achievements/domain"
)

//go:embed catalog.json
var catalog []byte

var (
	errShowcase        = apperror.New(apperror.InvalidInput, "INVALID_SHOWCASE", "Передайте version и до трёх разных achievementIds")
	errShowcaseLocked  = apperror.New(apperror.InvalidInput, "SHOWCASE_ACHIEVEMENT_LOCKED", "На витрину можно добавить только открытое достижение")
	errShowcaseVersion = apperror.New(apperror.Conflict, "SHOWCASE_VERSION_CONFLICT", "Витрина уже изменилась")
)

type definition struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Art         string `json:"art"`
	Rule        string `json:"rule"`
	Target      int64  `json:"target"`
}

type Achievements struct {
	repo        domain.Repository
	definitions []definition
	zone        *time.Location
	stop        context.CancelFunc
	done        chan struct{}
}

func Open(repo domain.Repository, log logger.Logger) (*Achievements, error) {
	var definitions []definition
	if err := json.Unmarshal(catalog, &definitions); err != nil {
		return nil, fmt.Errorf("decode achievement catalog: %w", err)
	}
	zone, err := time.LoadLocation("Europe/Moscow")
	if err != nil {
		return nil, fmt.Errorf("load achievement time zone: %w", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	a := &Achievements{repo: repo, definitions: definitions, zone: zone, stop: cancel, done: make(chan struct{})}
	go a.run(ctx, log)
	return a, nil
}

func (a *Achievements) Close() error {
	a.stop()
	<-a.done
	return nil
}

func (a *Achievements) Collection(ctx context.Context, userID string) (domain.View, error) {
	collection, err := a.repo.Collection(ctx, userID)
	if err != nil {
		return domain.View{}, fmt.Errorf("read achievement collection: %w", err)
	}
	view := domain.View{Items: make([]domain.Item, 0, len(a.definitions)), Showcase: collection.Showcase}
	for _, d := range a.definitions {
		item := domain.Item{AchievementID: d.ID, Name: d.Name, Description: d.Description, Art: d.Art, State: "unavailable", Target: d.Target}
		if d.Rule != "" {
			item.State = "locked"
			item.Current = min(d.Target, count(d.Rule, collection.Progress, collection.Activity))
		}
		switch d.ID {
		case domain.FullShowcase:
			item.Current = int64(len(collection.Showcase.AchievementIDs))
		case domain.UnlockedTen:
			count := len(collection.Unlocks)
			if _, ok := collection.Unlocks[d.ID]; ok {
				count--
			}
			item.Current = min(d.Target, int64(count))
		}
		if at, ok := collection.Unlocks[d.ID]; ok {
			unlockedAt := at.UTC().Truncate(time.Millisecond)
			item.State = "unlocked"
			item.Current = item.Target
			item.UnlockedAt = &unlockedAt
		}
		view.Items = append(view.Items, item)
	}
	return view, nil
}

func (a *Achievements) SaveShowcase(ctx context.Context, userID string, requested domain.Showcase) (domain.Showcase, error) {
	if requested.Version < 1 || requested.AchievementIDs == nil || len(requested.AchievementIDs) > 3 {
		return domain.Showcase{}, errShowcase
	}
	seen := make(map[string]bool, len(requested.AchievementIDs))
	for _, id := range requested.AchievementIDs {
		if id == "" || len(id) > 64 || seen[id] {
			return domain.Showcase{}, errShowcase
		}
		seen[id] = true
	}
	saved, err := a.repo.SaveShowcase(ctx, userID, requested)
	if errors.Is(err, domain.ErrShowcaseLocked) {
		return domain.Showcase{}, errShowcaseLocked
	}
	if errors.Is(err, domain.ErrShowcaseVersion) {
		return domain.Showcase{}, errShowcaseVersion
	}
	if err != nil {
		return domain.Showcase{}, fmt.Errorf("write achievement showcase: %w", err)
	}
	return saved, nil
}

func (a *Achievements) evaluate(progress domain.Progress, activity domain.Activity, facts domain.MatchFacts) (domain.Activity, []string) {
	activity = observe(activity, progress, facts, a.zone)
	var ids []string
	for _, d := range a.definitions {
		if d.Rule != "" && d.Target > 0 && count(d.Rule, progress, activity) >= d.Target {
			ids = append(ids, d.ID)
		}
	}
	return activity, ids
}

func count(rule string, p domain.Progress, a domain.Activity) int64 {
	switch rule {
	case "played":
		return p.Played
	case "ranked":
		return p.RankedPlayed
	case "wins":
		return p.Wins
	case "losses":
		return p.Losses
	case "opponents":
		return p.Opponents
	case "win-streak":
		return a.BestWins
	case "loss-streak":
		return a.BestLosses
	case "day-streak":
		return a.BestDays
	case "day-battles":
		return a.BestDay
	case "night":
		return a.NightBattles
	default:
		if a.Milestones[rule] {
			return 1
		}
		return 0
	}
}
