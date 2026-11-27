package service

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/emount4/udav-back/internal/core/apperror"
	auth "github.com/emount4/udav-back/internal/features/auth/domain"
	"github.com/emount4/udav-back/internal/features/realtime/domain"
)

type sessionVerifier func(context.Context, auth.SessionIdentity) error

func (v sessionVerifier) VerifySession(ctx context.Context, id auth.SessionIdentity) error {
	return v(ctx, id)
}

func TestAccountTicketsExpireAndAreRedeemedOnce(t *testing.T) {
	identity := auth.SessionIdentity{UserID: "player", SessionID: "session"}
	revoked := false
	s := NewAccounts(sessionVerifier(func(_ context.Context, got auth.SessionIdentity) error {
		if got != identity || revoked {
			return apperror.New(apperror.Unauthenticated, "INVALID_ACCESS_TOKEN", "Сессия недействительна")
		}
		return nil
	}))
	now := time.Now()
	s.now = func() time.Time { return now }
	t.Cleanup(func() { _ = s.Close() })
	issue := func() string {
		t.Helper()
		raw, expires, err := s.IssueTicket(identity)
		if err != nil || !expires.Equal(now.Add(30*time.Second)) {
			t.Fatalf("issue ticket: expiry %s, error %v", expires, err)
		}
		return raw
	}
	ticket := issue()
	results := make(chan error, 2)
	var start sync.WaitGroup
	start.Add(1)
	for range 2 {
		go func() {
			start.Wait()
			_, err := s.RedeemTicket(t.Context(), ticket)
			results <- err
		}()
	}
	start.Done()
	a, b := <-results, <-results
	if !(a == nil && errors.Is(b, errInvalidTicket) || b == nil && errors.Is(a, errInvalidTicket)) {
		t.Fatalf("same ticket redeemed twice or failed: %v / %v", a, b)
	}
	expired := issue()
	now = now.Add(30 * time.Second)
	if _, err := s.RedeemTicket(t.Context(), expired); !errors.Is(err, errInvalidTicket) {
		t.Fatalf("redeemed expired ticket: %v", err)
	}
	valid := issue()
	revoked = true
	if _, err := s.RedeemTicket(t.Context(), valid); !errors.Is(err, errInvalidTicket) {
		t.Fatalf("redeemed revoked session ticket: %v", err)
	}
}

func TestPresenceTracksActiveConnectionsAndExpires(t *testing.T) {
	s := NewAccounts(nil)
	now := time.Now()
	s.now = func() time.Time { return now }
	t.Cleanup(func() { _ = s.Close() })
	open := func(user string) domain.Connection {
		t.Helper()
		connection, err := s.Connect(auth.SessionIdentity{UserID: user})
		if err != nil {
			t.Fatal(err)
		}
		event := <-connection.Events()
		if event.Type != "presence.state" || event.ID == "" || !event.Payload.(domain.Presence).Online {
			t.Fatalf("invalid initial presence: %+v", event)
		}
		return connection
	}
	first, second, stranger := open("player"), open("player"), open("other")
	s.Publish("player", "friends.changed", nil)
	notice := <-first.Events()
	if other := <-second.Events(); notice.ID == "" || notice.ID != other.ID {
		t.Fatalf("same account notification must have a shared eventId: %+v / %+v", notice, other)
	}
	if len(stranger.Events()) != 0 {
		t.Fatal("account event leaked to another user")
	}
	first.Close()
	if !s.Online("player") {
		t.Fatal("closing one connection made another connection offline")
	}
	now = now.Add(20 * time.Second)
	second.Pong()
	now = now.Add(10 * time.Second)
	if !s.Online("player") || s.Online("other") || stranger.Alive() {
		t.Fatal("presence deadline did not follow the last pong")
	}
	now = now.Add(20 * time.Second)
	second.Pong()
	if s.Online("player") || second.Alive() {
		t.Fatal("presence was revived after its deadline")
	}
}
