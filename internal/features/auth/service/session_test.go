package service

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/emount4/udav-back/internal/features/auth/domain"
	"github.com/google/uuid"
)

type memorySessions struct {
	domain.GuestRepository
	mu           sync.Mutex
	now          *time.Time
	registration domain.Registration
	client       string
	tokens       map[string]bool
	rotations    map[string]rotationAttempt
	commitError  error
}

type rotationAttempt struct {
	source []byte
	usedAt time.Time
}

func (m *memorySessions) FindGuest(_ context.Context, _ []byte) (domain.Registration, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for hash, used := range m.tokens {
		if !used {
			m.registration.RefreshHash = []byte(hash)
		}
	}
	return m.registration, nil
}

func (m *memorySessions) SessionActive(_ context.Context, id, user string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return id == m.registration.SessionID && user == m.registration.UserID &&
		!m.registration.Revoked && m.now.Before(m.registration.SessionExpiresAt), nil
}

func (m *memorySessions) MutateRefresh(_ context.Context, hash, key []byte, decide func(domain.RefreshSession) (domain.SessionChange, error)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	used, exists := m.tokens[string(hash)]
	if !exists {
		return sql.ErrNoRows
	}
	r := m.registration
	state := domain.RefreshSession{
		ID: r.SessionID, UserID: r.UserID, Name: r.Name, Rating: r.Rating, Client: m.client,
		ExpiresAt: r.SessionExpiresAt, Used: used, Revoked: r.Revoked,
	}
	for token, used := range m.tokens {
		if !used {
			state.CurrentHash = []byte(token)
		}
	}
	if attempt, ok := m.rotations[string(key)]; ok {
		state.AttemptSourceHash = attempt.source
		state.AttemptAt = &attempt.usedAt
	}
	change, err := decide(state)
	if err != nil {
		return err
	}
	if m.commitError != nil {
		return m.commitError
	}
	if change.Revoke {
		m.registration.Revoked = true
	}
	if change.NewTokenHash != nil {
		m.tokens[string(hash)] = true
		m.tokens[string(change.NewTokenHash)] = false
		m.rotations[string(key)] = rotationAttempt{source: bytes.Clone(hash), usedAt: *m.now}
		m.client = change.Client
	}
	return nil
}

func newTestSession(client string) (*Guests, *memorySessions, string) {
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	repo := &memorySessions{
		now: &now,
		registration: domain.Registration{
			UserID: uuid.NewString(), SessionID: uuid.NewString(), Name: "Удав", Rating: 1000,
			SessionExpiresAt: now.Add(time.Hour), ReplayUntil: now.Add(guestReplayTTL),
		},
		tokens:    make(map[string]bool),
		rotations: make(map[string]rotationAttempt),
	}
	guests := NewGuests(repo, Config{key: "test-key-long-enough-for-auth-tests", accessTTL: 15 * time.Minute, sessionTTL: time.Hour}, nil)
	guests.now = func() time.Time { return now }
	token, hash := guests.refresh(repo.registration.SessionID, client)
	repo.tokens[string(hash[:])] = false
	return guests, repo, token
}

func TestRefreshKeepsGuestAndReplaysOneRotation(t *testing.T) {
	s, repo, token := newTestSession("web")
	ctx := t.Context()
	first, err := s.Register(ctx, uuid.NewString(), "web")
	if err != nil || first.RefreshToken != token {
		t.Fatalf("legacy guest replay: %v", err)
	}
	key := uuid.NewString()
	rotated, err := s.Refresh(ctx, "web", token, key)
	if err != nil || rotated.UserID != first.UserID || rotated.RefreshToken == token || repo.client != "web" {
		t.Fatalf("rotation changed guest identity or failed: %v", err)
	}
	for _, presented := range []string{token, rotated.RefreshToken} {
		replay, err := s.Refresh(ctx, "web", presented, key)
		if err != nil || replay.RefreshToken != rotated.RefreshToken {
			t.Fatalf("single rotation replay: %v", err)
		}
	}
	*repo.now = repo.now.Add(refreshRetryTTL)
	if _, err := s.Refresh(ctx, "web", token, key); !errors.Is(err, errRefreshRetryUnavailable) {
		t.Fatalf("wanted expired replay conflict: %v", err)
	}
	if _, err := s.Refresh(ctx, "web", rotated.RefreshToken, uuid.NewString()); err != nil {
		t.Fatalf("expired same-key retry revoked later refresh: %v", err)
	}
}

func TestRefreshConcurrentSameKeyThenReuseRevokesAccess(t *testing.T) {
	s, repo, token := newTestSession("android")
	ctx := t.Context()
	key := uuid.NewString()
	type reply struct {
		session domain.GuestSession
		err     error
	}
	results := make(chan reply, 2)
	for range 2 {
		go func() {
			session, err := s.Refresh(ctx, "android", token, key)
			results <- reply{session, err}
		}()
	}
	first, second := <-results, <-results
	if first.err != nil || second.err != nil || first.session.RefreshToken == token || first.session.RefreshToken != second.session.RefreshToken {
		t.Fatalf("concurrent retries diverged: %v / %v", first.err, second.err)
	}
	if _, err := s.VerifyAccess(ctx, first.session.AccessToken); err != nil {
		t.Fatalf("access before revoke: %v", err)
	}
	if _, err := s.Refresh(ctx, "android", token, uuid.NewString()); !errors.Is(err, errRefreshReused) || !repo.registration.Revoked {
		t.Fatalf("used token did not revoke the session: %v", err)
	}
	if _, err := s.VerifyAccess(ctx, first.session.AccessToken); !errors.Is(err, ErrInvalidAccess) {
		t.Fatalf("access after revoke: %v", err)
	}
}

func TestLogoutBindsLegacyClientAndIsRepeatable(t *testing.T) {
	s, repo, token := newTestSession("android")
	ctx := t.Context()
	if err := s.Logout(ctx, "web", token); !errors.Is(err, errInvalidRefresh) || repo.registration.Revoked {
		t.Fatalf("wrong transport revoked the session: %v", err)
	}
	for range 2 {
		if err := s.Logout(ctx, "android", token); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Refresh(ctx, "android", token, uuid.NewString()); !errors.Is(err, errInvalidRefresh) {
		t.Fatalf("refresh after explicit logout: %v", err)
	}
}

func TestRefreshCommitFailureReturnsNoCredentials(t *testing.T) {
	s, repo, token := newTestSession("android")
	repo.commitError = errors.New("commit failed")
	got, err := s.Refresh(t.Context(), "android", token, uuid.NewString())
	if !errors.Is(err, repo.commitError) || got.AccessToken != "" || got.RefreshToken != "" {
		t.Fatalf("rotation must not disclose credentials before commit: %v", err)
	}
}

func TestRefreshAfterAccessExpiryRetainsAccount(t *testing.T) {
	s, repo, token := newTestSession("android")
	ctx := t.Context()
	first, err := s.Register(ctx, uuid.NewString(), "android")
	if err != nil {
		t.Fatal(err)
	}
	*repo.now = first.AccessExpiresAt
	if _, err := s.VerifyAccess(ctx, first.AccessToken); !errors.Is(err, ErrInvalidAccess) {
		t.Fatalf("access should be expired: %v", err)
	}
	next, err := s.Refresh(ctx, "android", token, uuid.NewString())
	if err != nil || next.UserID != first.UserID || !next.SessionExpiresAt.Equal(first.SessionExpiresAt) {
		t.Fatalf("refresh changed the account or session expiry: %v", err)
	}
	if id, err := s.VerifyAccess(ctx, next.AccessToken); err != nil || id != first.UserID {
		t.Fatalf("refreshed access should still resolve to the same guest: %v", err)
	}
}
