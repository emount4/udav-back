package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/emount4/udav-back/internal/core/apperror"
	auth "github.com/emount4/udav-back/internal/features/auth/domain"
	"github.com/emount4/udav-back/internal/features/realtime/domain"
)

const ticketTTL = 30 * time.Second
const maxTickets = 2048
const maxAccountConnections = 4

var (
	errInvalidTicket = apperror.New(apperror.Unauthenticated, "INVALID_REALTIME_TICKET", "Нужен действующий билет аккаунта")
	errUnavailable   = apperror.New(apperror.Unavailable, "REALTIME_UNAVAILABLE", "Сейчас нельзя открыть канал аккаунта")
)

type Sessions interface {
	VerifySession(context.Context, auth.SessionIdentity) error
}

type Accounts struct {
	sessions Sessions
	now      func() time.Time
	mu       sync.Mutex
	tickets  map[[sha256.Size]byte]ticket
	peers    map[string]map[*connection]struct{}
	count    int
	closed   bool
}

type ticket struct {
	identity  auth.SessionIdentity
	expiresAt time.Time
}

type connection struct {
	accounts  *Accounts
	userID    string
	expiresAt time.Time
	events    chan domain.Event
	done      chan struct{}
	closed    bool
}

func NewAccounts(sessions Sessions) *Accounts {
	return &Accounts{sessions: sessions, now: time.Now, tickets: make(map[[sha256.Size]byte]ticket), peers: make(map[string]map[*connection]struct{})}
}

func (s *Accounts) IssueTicket(identity auth.SessionIdentity) (string, time.Time, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for key, value := range s.tickets {
		if !now.Before(value.expiresAt) {
			delete(s.tickets, key)
		}
	}
	if s.closed || len(s.tickets) >= maxTickets {
		return "", time.Time{}, errUnavailable
	}
	raw := rand.Text()
	expires := now.Add(ticketTTL)
	s.tickets[sha256.Sum256([]byte(raw))] = ticket{identity: identity, expiresAt: expires}
	return raw, expires, nil
}

func (s *Accounts) RedeemTicket(ctx context.Context, raw string) (auth.SessionIdentity, error) {
	if raw == "" || len(raw) > 128 {
		return auth.SessionIdentity{}, errInvalidTicket
	}
	key := sha256.Sum256([]byte(raw))
	// Даже при одновременном Upgrade билет погашает только один запрос.
	s.mu.Lock()
	value, ok := s.tickets[key]
	delete(s.tickets, key)
	s.mu.Unlock()
	if !ok || !s.now().Before(value.expiresAt) {
		return auth.SessionIdentity{}, errInvalidTicket
	}
	if err := s.VerifySession(ctx, value.identity); err != nil {
		var application *apperror.Error
		if errors.As(err, &application) && application.Kind() == apperror.Unauthenticated {
			return auth.SessionIdentity{}, errInvalidTicket
		}
		return auth.SessionIdentity{}, fmt.Errorf("redeem realtime ticket: %w", err)
	}
	return value.identity, nil
}

func (s *Accounts) VerifySession(ctx context.Context, identity auth.SessionIdentity) error {
	return s.sessions.VerifySession(ctx, identity)
}

func (s *Accounts) Connect(identity auth.SessionIdentity) (domain.Connection, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for peer := range s.peers[identity.UserID] {
		if !now.Before(peer.expiresAt) {
			peer.closeLocked()
		}
	}
	if s.closed || s.count >= maxTickets || len(s.peers[identity.UserID]) >= maxAccountConnections {
		return nil, errUnavailable
	}
	peer := &connection{accounts: s, userID: identity.UserID, expiresAt: now.Add(domain.PresenceTTL), events: make(chan domain.Event, 32), done: make(chan struct{})}
	if s.peers[identity.UserID] == nil {
		s.peers[identity.UserID] = make(map[*connection]struct{})
	}
	s.peers[identity.UserID][peer] = struct{}{}
	s.count++
	peer.events <- domain.NewEvent("presence.state", now, domain.Presence{Online: true})
	return peer, nil
}

func (s *Accounts) Online(userID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for peer := range s.peers[userID] {
		if now.Before(peer.expiresAt) {
			return true
		}
	}
	return false
}

func (s *Accounts) Publish(userID, kind string, payload any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	event := domain.NewEvent(kind, now, payload)
	for peer := range s.peers[userID] {
		if !now.Before(peer.expiresAt) {
			peer.closeLocked()
			continue
		}
		select {
		case peer.events <- event:
		default:
			peer.closeLocked()
		}
	}
}

func (s *Accounts) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	for _, peers := range s.peers {
		for peer := range peers {
			peer.closeLocked()
		}
	}
	clear(s.tickets)
	return nil
}

func (p *connection) Events() <-chan domain.Event { return p.events }
func (p *connection) Done() <-chan struct{}       { return p.done }

func (p *connection) Alive() bool {
	s := p.accounts
	s.mu.Lock()
	defer s.mu.Unlock()
	return !p.closed && s.now().Before(p.expiresAt)
}

func (p *connection) Pong() {
	s := p.accounts
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if !p.closed && now.Before(p.expiresAt) {
		p.expiresAt = now.Add(domain.PresenceTTL)
	}
}

func (p *connection) Close() {
	p.accounts.mu.Lock()
	defer p.accounts.mu.Unlock()
	p.closeLocked()
}

func (p *connection) closeLocked() {
	if p.closed {
		return
	}
	p.closed = true
	s := p.accounts
	delete(s.peers[p.userID], p)
	if len(s.peers[p.userID]) == 0 {
		delete(s.peers, p.userID)
	}
	s.count--
	close(p.done)
	close(p.events)
}
