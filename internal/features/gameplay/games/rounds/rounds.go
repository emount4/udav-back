package rounds

import (
	"fmt"
	"slices"
	"time"

	"github.com/emount4/udav-back/internal/features/gameplay/domain"
)

const Break = 1150 * time.Millisecond

type Match struct {
	Number int
	Phase  string
	Due    time.Duration
	Result *domain.Outcome
	Events []domain.GameEvent

	players     []participant
	group       bool
	snapshotNow bool
}

type participant struct {
	id         string
	score      int
	blocked    bool
	eliminated bool
}

func New(players []string, maxPlayers int) (Match, error) {
	if len(players) < 1 || len(players) > maxPlayers {
		return Match{}, fmt.Errorf("create round game: invalid players")
	}
	match := Match{players: make([]participant, len(players)), group: maxPlayers > domain.DefaultRoomCapacity}
	for i, id := range players {
		if id == "" || slices.Contains(players[:i], id) {
			return Match{}, fmt.Errorf("create round game: invalid player at seat %d", i+1)
		}
		match.players[i].id = id
	}
	return match, nil
}

func (m *Match) PlayerCount() int { return len(m.players) }

func (m *Match) PlayerIndex(id string) int {
	return slices.IndexFunc(m.players, func(player participant) bool { return player.id == id })
}

func (m *Match) ActiveCount() int {
	count := 0
	for _, player := range m.players {
		if !player.eliminated {
			count++
		}
	}
	return count
}

func (m *Match) CanPlay(index int) bool {
	return index >= 0 && !m.players[index].blocked && !m.players[index].eliminated
}

func (m *Match) StartRound() {
	m.Number++
	for i := range m.players {
		m.players[i].blocked = false
	}
}

func (m *Match) Eliminate(id string) {
	if index := m.PlayerIndex(id); index >= 0 {
		m.players[index].eliminated = true
	}
}

func (m *Match) Eliminated(id string) bool {
	index := m.PlayerIndex(id)
	return index >= 0 && m.players[index].eliminated
}

func (m *Match) FailAttempt(index int, reason string, elapsed time.Duration) {
	if !m.group {
		m.Resolve(1-index, reason, elapsed)
		return
	}
	m.players[index].blocked = true
	m.snapshotNow = true
	m.ResolveIfNoEligible(elapsed)
}

func (m *Match) ResolveIfNoEligible(elapsed time.Duration) {
	// При одном оставшемся игроке итог определяет сервис матча с учётом переподключения.
	if !m.group || m.Result != nil || m.Phase == "resolved" || m.ActiveCount() < 2 {
		return
	}
	for i := range m.players {
		if m.CanPlay(i) {
			return
		}
	}
	m.Resolve(-1, "no_eligible_players", elapsed)
}

func (m *Match) Resolve(winner int, reason string, elapsed time.Duration) {
	var id *string
	if winner >= 0 {
		m.players[winner].score++
		id = &m.players[winner].id
	}
	scores := make(map[string]int, len(m.players))
	for _, player := range m.players {
		scores[player.id] = player.score
	}
	m.Events = append(m.Events, domain.GameEvent{
		Type:    "battle.round.finished",
		Payload: map[string]any{"round": m.Number, "winnerId": id, "reason": reason, "scores": scores},
	})
	m.Phase, m.Due = "resolved", elapsed+Break
	if m.Number < 3 && (winner < 0 || m.players[winner].score < 2) {
		return
	}
	leader, highest := -1, -1
	for i, player := range m.players {
		if player.eliminated {
			continue
		}
		if player.score > highest {
			leader, highest = i, player.score
		} else if player.score == highest {
			leader = -1
		}
	}
	result := domain.Outcome{Outcome: "draw"}
	if leader >= 0 {
		result = domain.Outcome{Outcome: "win", WinnerID: &m.players[leader].id}
	}
	m.Result = &result
}

func (m *Match) Snapshot(elapsed time.Duration, entered []int) domain.Update {
	update := domain.Update{
		Players:     make(map[string]any, len(m.players)),
		Round:       &domain.RoundState{Number: m.Number, Phase: m.Phase, EndsAt: m.Due},
		Events:      m.Events,
		SnapshotNow: m.snapshotNow,
	}
	m.Events = nil
	m.snapshotNow = false
	for i, player := range m.players {
		fields := map[string]any{"score": player.score}
		if entered != nil {
			fields["entered"] = entered[i]
		}
		if m.group {
			fields["roundEligible"] = m.CanPlay(i)
		}
		update.Players[player.id] = fields
	}
	if m.Result != nil {
		update.Result = *m.Result
		update.Scores = make(map[string]float64, len(m.players))
		for _, player := range m.players {
			update.Scores[player.id] = float64(player.score)
		}
	} else if m.ActiveCount() >= 2 {
		update.NextUpdate = max(time.Nanosecond, m.Due-elapsed)
	}
	return update
}

func (m *Match) Cancel() {
	if m.Result == nil {
		m.Result = &domain.Outcome{Outcome: "canceled"}
	}
}
