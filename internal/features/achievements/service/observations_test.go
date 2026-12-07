package service

import (
	"testing"
	"time"

	"github.com/emount4/udav-back/internal/features/achievements/domain"
	gameplay "github.com/emount4/udav-back/internal/features/gameplay/domain"
)

func TestObserveStreaksAndMoscowCalendar(t *testing.T) {
	zone, err := time.LoadLocation("Europe/Moscow")
	if err != nil {
		t.Fatal(err)
	}
	late := time.Date(2026, 12, 1, 20, 59, 0, 0, time.UTC)
	var activity domain.Activity
	record := func(at time.Time, won, lost bool) {
		t.Helper()
		activity = observe(activity, domain.Progress{}, domain.MatchFacts{
			Played: true, Won: won, Lost: lost, FinishedAt: at,
		}, zone)
	}
	for range 10 {
		record(late, true, false)
	}
	record(late.Add(time.Minute), false, false)
	for day := 1; day <= 3; day++ {
		record(late.Add(time.Minute+time.Duration(day)*24*time.Hour), false, true)
	}
	record(late.Add(time.Minute+4*24*time.Hour), true, false)
	for day := 5; day <= 12; day++ {
		record(late.Add(time.Minute+time.Duration(day)*24*time.Hour), true, false)
	}
	if activity.BestWins != 10 || activity.BestLosses != 3 || !activity.Milestones["win-after-3-losses"] {
		t.Fatalf("unexpected battle streaks: %+v", activity)
	}
	if activity.BestDays != 14 || activity.NightBattles != 13 || activity.BestDay != 10 || !activity.Milestones["late-night-battle"] {
		t.Fatalf("unexpected calendar progress: %+v", activity)
	}
	record(late.Add(time.Minute+19*24*time.Hour), true, false)
	if !activity.Milestones["week-away"] || activity.DayStreak != 1 || activity.BestDays != 14 {
		t.Fatalf("weekly break did not reset the current calendar streak: %+v", activity)
	}
}

func TestObserveShakeFinishConditions(t *testing.T) {
	fullAt := int64(5000)
	shake := &gameplay.ShakeMetrics{FullAtMS: &fullAt, ElapsedMS: fullAt, PeakProgress: 100, MaxDeficit: 70, AcceptedStrokes: 20}
	milestones := make(map[string]bool)
	recordShake(milestones, domain.MatchFacts{Won: true, FinishReason: "completed", Shake: shake})
	for _, id := range []string{"shake-win-in-5s", "shake-fill-in-10s", "shake-comeback-50", "shake-comeback-70"} {
		if !milestones[id] {
			t.Errorf("missing milestone %s", id)
		}
	}
	milestones = make(map[string]bool)
	recordShake(milestones, domain.MatchFacts{Won: true, FinishReason: "reconnect_timeout", Shake: &gameplay.ShakeMetrics{}})
	if len(milestones) != 1 || !milestones["shake-win-no-strokes"] {
		t.Fatalf("unexpected technical victory milestones: %v", milestones)
	}
	milestones = make(map[string]bool)
	recordShake(milestones, domain.MatchFacts{Lost: true, FinishReason: "completed", Shake: &gameplay.ShakeMetrics{PeakProgress: 50}})
	if len(milestones) != 0 {
		t.Fatalf("exactly halfway should not award a defeat milestone: %v", milestones)
	}
	recordShake(milestones, domain.MatchFacts{Lost: true, FinishReason: "completed", Shake: &gameplay.ShakeMetrics{PeakProgress: 85}})
	if len(milestones) != 1 || !milestones["shake-loss-85"] {
		t.Fatalf("unexpected defeat milestones: %v", milestones)
	}
}
