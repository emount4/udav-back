package service

import (
	"time"

	"github.com/emount4/udav-back/internal/features/achievements/domain"
)

func observe(activity domain.Activity, progress domain.Progress, facts domain.MatchFacts, zone *time.Location) domain.Activity {
	if activity.Milestones == nil {
		activity.Milestones = make(map[string]bool)
	}
	if facts.FirstOnBoard && progress.RankedPlayed > 0 {
		activity.Milestones["leaderboard-first"] = true
	}
	if !facts.Played {
		return activity
	}
	recordStreaks(&activity, facts)
	recordDay(&activity, facts.FinishedAt.In(zone))
	if facts.Won && facts.RatingGap >= 300 {
		activity.Milestones["higher-rating-win-300"] = true
	}
	recordShake(activity.Milestones, facts)
	return activity
}

func recordStreaks(a *domain.Activity, facts domain.MatchFacts) {
	switch {
	case facts.Won:
		if a.LossStreak >= 3 {
			a.Milestones["win-after-3-losses"] = true
		}
		a.WinStreak++
		a.BestWins = max(a.BestWins, a.WinStreak)
		a.LossStreak = 0
	case facts.Lost:
		a.LossStreak++
		a.BestLosses = max(a.BestLosses, a.LossStreak)
		a.WinStreak = 0
	default:
		// Ничья прерывает обе серии. Отменённые партии не попадают в очередь.
		a.WinStreak, a.LossStreak = 0, 0
	}
}

func recordDay(a *domain.Activity, at time.Time) {
	year, month, day := at.Date()
	// Номер календарного дня не зависит от длины суток в выбранном часовом поясе.
	dayNumber := time.Date(year, month, day, 0, 0, 0, 0, time.UTC).Unix() / (24 * 60 * 60)
	if a.LastBattle.IsZero() || dayNumber > a.LastDay {
		if !a.LastBattle.IsZero() && dayNumber == a.LastDay+1 {
			a.DayStreak++
		} else {
			a.DayStreak = 1
		}
		a.LastDay, a.DayBattles = dayNumber, 0
	}
	if dayNumber == a.LastDay {
		a.DayBattles++
		a.BestDay = max(a.BestDay, a.DayBattles)
		a.BestDays = max(a.BestDays, a.DayStreak)
	}
	if !a.LastBattle.IsZero() && at.Sub(a.LastBattle) >= 7*24*time.Hour {
		a.Milestones["week-away"] = true
	}
	if at.After(a.LastBattle) {
		a.LastBattle = at.UTC()
	}
	if at.Hour() < 5 {
		a.NightBattles++
	}
	if at.Hour() >= 23 {
		a.Milestones["late-night-battle"] = true
	}
}

func recordShake(milestones map[string]bool, facts domain.MatchFacts) {
	shake := facts.Shake
	if shake == nil {
		return
	}
	if facts.Won && shake.AcceptedStrokes == 0 && (facts.FinishReason == "player_left" || facts.FinishReason == "reconnect_timeout") {
		milestones["shake-win-no-strokes"] = true
	}
	if facts.FinishReason != "completed" {
		return
	}
	if shake.FullAtMS != nil && *shake.FullAtMS <= 10000 {
		milestones["shake-fill-in-10s"] = true
	}
	if facts.Won {
		if shake.ElapsedMS <= 5000 && shake.FullAtMS != nil {
			milestones["shake-win-in-5s"] = true
		}
		if shake.MaxDeficit >= 50 {
			milestones["shake-comeback-50"] = true
		}
		if shake.MaxDeficit >= 70 {
			milestones["shake-comeback-70"] = true
		}
	}
	if facts.Lost {
		if shake.PeakProgress < 50 {
			milestones["shake-loss-under-half"] = true
		}
		if shake.PeakProgress >= 85 {
			milestones["shake-loss-85"] = true
		}
	}
}
