package service

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/emount4/udav-back/internal/core/apperror"
	"github.com/emount4/udav-back/internal/features/auth/domain"
	"github.com/google/uuid"
)

const guestReplayTTL = 10 * time.Minute

var errReplay = apperror.New(apperror.Conflict, "GUEST_REPLAY_UNAVAILABLE", "Гостевую регистрацию больше нельзя повторить")

type Guests struct {
	repo    domain.GuestRepository
	avatars domain.AvatarCatalog
	cfg     Config
	now     func() time.Time
}

func NewGuests(repo domain.GuestRepository, cfg Config, avatars domain.AvatarCatalog) *Guests {
	return &Guests{repo: repo, avatars: avatars, cfg: cfg, now: time.Now}
}

func (g *Guests) Register(ctx context.Context, key, client string) (domain.GuestSession, error) {
	keyHash := sha256.Sum256([]byte(key))
	record, err := g.repo.FindGuest(ctx, keyHash[:])
	if errors.Is(err, sql.ErrNoRows) {
		record, err = g.create(ctx, keyHash[:], client)
		if errors.Is(err, domain.ErrRegistrationExists) {
			record, err = g.repo.FindGuest(ctx, keyHash[:])
		}
	}
	if err != nil {
		return domain.GuestSession{}, fmt.Errorf("register guest: %w", err)
	}

	now := g.now().UTC()
	refresh, hash := g.refresh(record.SessionID, client)
	if record.Revoked || !now.Before(record.ReplayUntil) || !now.Before(record.SessionExpiresAt) ||
		!hmac.Equal(hash[:], record.RefreshHash) {
		return domain.GuestSession{}, errReplay
	}
	return g.issue(record.UserID, record.SessionID, record.Name, record.Rating, refresh, now, record.SessionExpiresAt, errReplay)
}

func (g *Guests) create(ctx context.Context, keyHash []byte, client string) (domain.Registration, error) {
	id, err := uuid.NewRandom()
	if err != nil {
		return domain.Registration{}, fmt.Errorf("generate guest session ID: %w", err)
	}
	now := g.now().UTC()
	expiry := now.Add(g.cfg.sessionTTL)
	_, hash := g.refresh(id.String(), client)
	return g.repo.CreateGuest(ctx, domain.NewGuest{
		KeyHash: keyHash, RefreshHash: hash[:], SessionID: id.String(),
		Name: "Удав-" + rand.Text()[:6], Rating: g.cfg.rating,
		Client:           client,
		SessionExpiresAt: expiry, ReplayUntil: now.Add(min(guestReplayTTL, g.cfg.sessionTTL)),
	})
}

func (g *Guests) refresh(sessionID, client string) (string, [sha256.Size]byte) {
	// Отдельный контекст подписи позволяет восстановить первый токен из ID сессии.
	mac := hmac.New(sha256.New, []byte(g.cfg.key))
	_, _ = mac.Write([]byte("udav:guest-refresh:v1\x00" + client + "\x00" + sessionID))
	token := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return token, sha256.Sum256([]byte(token))
}

func (g *Guests) issue(userID, sessionID, name string, rating int, refresh string, now, sessionExpiresAt time.Time, expired error) (domain.GuestSession, error) {
	expiry := now.Add(min(g.cfg.accessTTL, sessionExpiresAt.Sub(now))).Truncate(time.Second)
	if !expiry.After(now) {
		return domain.GuestSession{}, expired
	}
	access, err := g.access(userID, sessionID, now, expiry)
	if err != nil {
		return domain.GuestSession{}, fmt.Errorf("issue access token: %w", err)
	}
	return domain.GuestSession{
		UserID: userID, Name: name, Rating: rating, AccessToken: access, RefreshToken: refresh,
		AccessExpiresAt: expiry, SessionExpiresAt: sessionExpiresAt.UTC(),
	}, nil
}

func (g *Guests) access(userID, sessionID string, now, expiry time.Time) (string, error) {
	claims, err := json.Marshal(accessClaims{userID, sessionID, now.Unix(), expiry.Unix()})
	if err != nil {
		return "", fmt.Errorf("encode access token claims: %w", err)
	}
	message := accessHeader + "." + base64.RawURLEncoding.EncodeToString(claims)
	return message + "." + base64.RawURLEncoding.EncodeToString(g.accessSignature(message)), nil
}
