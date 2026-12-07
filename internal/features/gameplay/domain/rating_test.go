package domain

import "testing"

func TestTransferRatingUsesActualBalancesAndRoomOrder(t *testing.T) {
	for _, tc := range []struct {
		name     string
		balances []int
		winner   int
		want     []int
	}{
		{"duel", []int{100, 100}, 1, []int{-25, 25}},
		{"floor", []int{100, 8}, 0, []int{8, -8}},
		{"three seats", []int{100, 100, 100}, 0, []int{25, -13, -12}},
		{"four seats", []int{100, 100, 100, 100}, 1, []int{-9, 25, -8, -8}},
		{"group with empty balance", []int{100, 0, 100, 5}, 0, []int{13, 0, -8, -5}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ids := []string{"host", "second", "third", "fourth"}
			players := make([]BattleScore, len(tc.balances))
			for i, balance := range tc.balances {
				players[i] = BattleScore{UserID: ids[i], RatingBefore: balance, RatingAfter: balance}
			}
			TransferRating(players, ids[tc.winner])
			for i, player := range players {
				if player.RatingDelta != tc.want[i] || player.RatingAfter != tc.balances[i]+tc.want[i] {
					t.Fatalf("seat %d: %+v, want delta %d", i+1, player, tc.want[i])
				}
			}
		})
	}
}
