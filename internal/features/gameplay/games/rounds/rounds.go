package rounds

import (
	"fmt"
	"time"

	"github.com/emount4/udav-back/internal/features/gameplay/domain"
)

const Break = 1150 * time.Millisecond

type Match struct {
	Players []string
	Scores  [2]int
	Number  int
	Phase   string
	Due     time.Duration
	Result  *domain.Outcome
	Events  []domain.GameEvent
}

func New(players []string) (Match, error) {
	if len(players) < 1 || len(players) > 2 || players[0] == "" ||
		(len(players) == 2 && (players[1] == "" || players[0] == players[1])) {
		return Match{}, fmt.Errorf("create round game: invalid players")
	}
	return Match{Players: append([]string(nil), players...)}, nil
}

func (m *Match) Resolve(winner int, reason string, elapsed time.Duration) {
	var id *string
	if winner >= 0 {
		m.Scores[winner]++
		id = &m.Players[winner]
	}
	scores := make(map[string]int, len(m.Players))
	for i, player := range m.Players {
		scores[player] = m.Scores[i]
	}
	m.Events = append(m.Events, domain.GameEvent{
		Type:    "battle.round.finished",
		Payload: map[string]any{"round": m.Number, "winnerId": id, "reason": reason, "scores": scores},
	})
	m.Phase, m.Due = "resolved", elapsed+Break
	if m.Number < 3 && m.Scores[0] < 2 && m.Scores[1] < 2 {
		return
	}
	result := domain.Outcome{Outcome: "draw"}
	if m.Scores[0] != m.Scores[1] {
		winner = 0
		if m.Scores[1] > m.Scores[0] {
			winner = 1
		}
		result = domain.Outcome{Outcome: "win", WinnerID: &m.Players[winner]}
	}
	m.Result = &result
}

func (m *Match) Snapshot(elapsed time.Duration, entered []int) domain.Update {
	update := domain.Update{
		Players: make(map[string]any, len(m.Players)),
		Round:   &domain.RoundState{Number: m.Number, Phase: m.Phase, EndsAt: m.Due},
		Events:  m.Events,
	}
	m.Events = nil
	for i, player := range m.Players {
		fields := map[string]any{"score": m.Scores[i]}
		if entered != nil {
			fields["entered"] = entered[i]
		}
		update.Players[player] = fields
	}
	if m.Result == nil {
		update.NextUpdate = max(time.Nanosecond, m.Due-elapsed)
	} else {
		update.Result = *m.Result
		update.Scores = make(map[string]float64, len(m.Players))
		for i, player := range m.Players {
			update.Scores[player] = float64(m.Scores[i])
		}
	}
	return update
}

func (m *Match) Cancel() {
	if m.Result == nil {
		m.Result = &domain.Outcome{Outcome: "canceled"}
	}
}
