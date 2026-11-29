package tryasi

import "slices"

type groupGame struct{ *game }

func (g *groupGame) Eliminate(userID string) {
	if index := slices.Index(g.ids, userID); index >= 0 {
		g.players[index].eliminated = true
		g.players[index].bucket = nil
	}
}

func (g *groupGame) Eliminated(userID string) bool {
	index := slices.Index(g.ids, userID)
	return index >= 0 && g.players[index].eliminated
}
