package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"github.com/emount4/udav-back/internal/core/apperror"
	"github.com/emount4/udav-back/internal/features/auth/domain"
)

const refreshRetryTTL = time.Minute

var (
	errInvalidRefresh          = apperror.New(apperror.Unauthenticated, "INVALID_REFRESH_TOKEN", "Нужен действующий refresh-токен")
	errRefreshReused           = apperror.New(apperror.Unauthenticated, "REFRESH_TOKEN_REUSED", "Сессия отозвана после повторного использования токена")
	errRefreshRetryUnavailable = apperror.New(apperror.Conflict, "REFRESH_RETRY_UNAVAILABLE", "Эту попытку обновления уже нельзя повторить")
)

func (g *Guests) Refresh(ctx context.Context, client, token, key string) (domain.GuestSession, error) {
	hash, valid := refreshHash(token)
	if !valid || !validClient(client) {
		return domain.GuestSession{}, errInvalidRefresh
	}
	keyHash := sha256.Sum256([]byte(key))
	var reply domain.GuestSession
	var revoked bool
	err := g.repo.MutateRefresh(ctx, hash[:], keyHash[:], func(state domain.RefreshSession) (domain.SessionChange, error) {
		now := g.now().UTC()
		if state.Revoked || !now.Before(state.ExpiresAt) || !g.acceptsClient(state, client, hash[:]) {
			return domain.SessionChange{}, errInvalidRefresh
		}
		change, next, err := g.planRotation(state, client, hash[:], keyHash[:], now)
		if err != nil {
			return domain.SessionChange{}, err
		}
		if change.Revoke {
			// Отказ клиенту отправляется только после фиксации отзыва.
			revoked = true
			return change, nil
		}
		reply, err = g.issue(state.UserID, state.ID, state.Name, state.Rating, next, now, state.ExpiresAt, errInvalidRefresh)
		return change, err
	})
	if errors.Is(err, sql.ErrNoRows) {
		return domain.GuestSession{}, errInvalidRefresh
	}
	if err != nil {
		return domain.GuestSession{}, fmt.Errorf("refresh authentication: %w", err)
	}
	if revoked {
		return domain.GuestSession{}, errRefreshReused
	}
	return reply, nil
}

func (g *Guests) planRotation(state domain.RefreshSession, client string, tokenHash, keyHash []byte, now time.Time) (domain.SessionChange, string, error) {
	if state.AttemptAt != nil {
		next, nextHash := g.rotatedToken(state.ID, client, state.AttemptSourceHash, keyHash)
		// Браузер мог сохранить новую cookie ещё до того, как клиент получил ответ.
		if hmac.Equal(tokenHash, state.AttemptSourceHash) || hmac.Equal(tokenHash, nextHash[:]) {
			if now.Before(state.AttemptAt.Add(refreshRetryTTL)) && hmac.Equal(nextHash[:], state.CurrentHash) {
				return domain.SessionChange{}, next, nil
			}
			return domain.SessionChange{}, "", errRefreshRetryUnavailable
		}
		if !state.Used {
			return domain.SessionChange{}, "", errRefreshRetryUnavailable
		}
	}
	if state.Used {
		return domain.SessionChange{Revoke: true}, "", nil
	}
	next, nextHash := g.rotatedToken(state.ID, client, tokenHash, keyHash)
	return domain.SessionChange{NewTokenHash: nextHash[:], Client: client}, next, nil
}

func (g *Guests) Logout(ctx context.Context, client, token string) error {
	hash, valid := refreshHash(token)
	if !valid || !validClient(client) {
		return errInvalidRefresh
	}
	err := g.repo.MutateRefresh(ctx, hash[:], nil, func(state domain.RefreshSession) (domain.SessionChange, error) {
		if !g.acceptsClient(state, client, hash[:]) {
			return domain.SessionChange{}, errInvalidRefresh
		}
		return domain.SessionChange{Revoke: !state.Revoked && g.now().Before(state.ExpiresAt)}, nil
	})
	if errors.Is(err, sql.ErrNoRows) {
		return errInvalidRefresh
	}
	if err != nil {
		return fmt.Errorf("logout session: %w", err)
	}
	return nil
}

func (g *Guests) Profile(ctx context.Context, userID string) (domain.Profile, error) {
	profile, err := g.repo.FindProfile(ctx, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Profile{}, ErrInvalidAccess
	}
	if err != nil {
		return domain.Profile{}, fmt.Errorf("read profile: %w", err)
	}
	return profile, nil
}

func (g *Guests) acceptsClient(state domain.RefreshSession, client string, hash []byte) bool {
	if state.Client != "" {
		return state.Client == client
	}
	// У старых сессий тип клиента зашит только в подписи первоначального токена.
	_, originalHash := g.refresh(state.ID, client)
	return hmac.Equal(hash, originalHash[:])
}

func (g *Guests) rotatedToken(sessionID, client string, sourceHash, keyHash []byte) (string, [sha256.Size]byte) {
	mac := hmac.New(sha256.New, []byte(g.cfg.key))
	_, _ = mac.Write([]byte("udav:rotate-refresh:v1\x00" + client + "\x00" + sessionID + "\x00"))
	_, _ = mac.Write(sourceHash)
	_, _ = mac.Write(keyHash)
	token := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return token, sha256.Sum256([]byte(token))
}

func refreshHash(token string) ([sha256.Size]byte, bool) {
	if len(token) != base64.RawURLEncoding.EncodedLen(sha256.Size) {
		return [sha256.Size]byte{}, false
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(decoded) != sha256.Size {
		return [sha256.Size]byte{}, false
	}
	return sha256.Sum256([]byte(token)), true
}

func validClient(client string) bool {
	return client == "android" || client == "web"
}
