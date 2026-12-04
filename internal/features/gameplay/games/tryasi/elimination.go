package tryasi

import "slices"

type eliminationGame struct{ *game }

func (g *eliminationGame) Eliminate(userID string) {
	if index := slices.Index(g.ids, userID); index >= 0 {
		g.players[index].eliminated = true
		g.players[index].bucket = nil
	}
}

func (g *eliminationGame) Eliminated(userID string) bool {
	index := slices.Index(g.ids, userID)
	return index >= 0 && g.players[index].eliminated
}
