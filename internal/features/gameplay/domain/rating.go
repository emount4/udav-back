package domain

import "math"

const ratingBank = 25

// TransferRating получает участников в порядке мест. Остаток при делении списывается с первых проигравших мест.
func TransferRating(players []BattleScore, winnerID string) {
	winner := -1
	for i, player := range players {
		if player.UserID == winnerID {
			winner = i
			break
		}
	}
	if winner < 0 || len(players) < 2 {
		return
	}
	// Рейтинг в PostgreSQL хранится как integer. Ограничиваем банк и по верхней границе победителя.
	bank := min(ratingBank, math.MaxInt32-players[winner].RatingBefore)
	share, remainder := bank/(len(players)-1), bank%(len(players)-1)
	for i := range players {
		if i == winner {
			continue
		}
		loss := share
		if remainder > 0 {
			loss++
			remainder--
		}
		player := &players[i]
		paid := min(player.RatingBefore, loss)
		player.RatingAfter = player.RatingBefore - paid
		player.RatingDelta = -paid
		players[winner].RatingDelta += paid
	}
	players[winner].RatingAfter = players[winner].RatingBefore + players[winner].RatingDelta
}
