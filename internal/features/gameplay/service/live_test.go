package service

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/emount4/udav-back/internal/features/gameplay/domain"
	"github.com/emount4/udav-back/internal/features/gameplay/games/tryasi"
)

type fixedRoom struct{ room domain.Room }

func (f fixedRoom) Get(context.Context, string, string) (domain.Room, error) {
	return f.room, nil
}

func TestLiveRoomTicketAndCountdown(t *testing.T) {
	room := domain.Room{ID: "room", PlayerIDs: []string{"host", "guest"}, ExpiresAt: time.Now().Add(5 * time.Minute)}
	games, err := NewRegistry(tryasi.New())
	if err != nil {
		t.Fatal(err)
	}
	live, err := NewLiveRooms(fixedRoom{room}, games, tryasi.ID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = live.Close() })
	ticket, _, err := live.IssueTicket(t.Context(), "host", room.ID)
	if err != nil {
		t.Fatal(err)
	}
	opened, user, err := live.RedeemTicket(t.Context(), ticket)
	if err != nil || user != "host" || opened.ID != room.ID {
		t.Fatalf("redeem ticket: room %q, user %q, error %v", opened.ID, user, err)
	}
	if _, _, err := live.RedeemTicket(t.Context(), ticket); !errors.Is(err, errTicketInvalid) {
		t.Fatalf("redeem ticket twice: %v", err)
	}
	a, err := live.Attach(opened, user)
	if err != nil {
		t.Fatal(err)
	}
	b, err := live.Attach(room, "guest")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := live.Attach(room, "guest"); !errors.Is(err, errAlreadyConnected) {
		t.Fatalf("duplicate connection: %v", err)
	}
	var group sync.WaitGroup
	group.Go(a.Ready)
	group.Go(b.Ready)
	group.Wait()
	first, second := <-a.Updates(), <-b.Updates()
	if first.StartsAt == nil || second.StartsAt == nil || !first.StartsAt.Equal(*second.StartsAt) ||
		first.Sequence != second.Sequence || first.StartsAt.Sub(first.ServerTime) != 3*time.Second {
		t.Fatalf("countdown differs: %+v and %+v", first, second)
	}
	b.Ready()
	select {
	case state := <-a.Updates():
		t.Fatalf("duplicate ready sent a snapshot: %+v", state)
	default:
	}
	b.Close()
	reset := <-a.Updates()
	if reset.StartsAt != nil || reset.Players[0].Ready || reset.Players[1].Connected {
		t.Fatalf("disconnect did not reset readiness: %+v", reset)
	}
}
