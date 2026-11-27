package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/emount4/udav-back/internal/core/apperror"
	"github.com/emount4/udav-back/internal/features/auth/domain"
	"github.com/google/uuid"
)

const accessHeader = "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9"

var ErrInvalidAccess = apperror.New(apperror.Unauthenticated, "INVALID_ACCESS_TOKEN", "Нужен действующий access-токен")

type accessClaims struct {
	Subject   string `json:"sub"`
	SessionID string `json:"sid"`
	IssuedAt  int64  `json:"iat"`
	ExpiresAt int64  `json:"exp"`
}

func (g *Guests) VerifyAccess(ctx context.Context, token string) (string, error) {
	identity, err := g.VerifyIdentity(ctx, token)
	return identity.UserID, err
}

func (g *Guests) VerifyIdentity(ctx context.Context, token string) (domain.SessionIdentity, error) {
	if len(token) > 1024 {
		return domain.SessionIdentity{}, ErrInvalidAccess
	}
	header, remainder, ok := strings.Cut(token, ".")
	if !ok || header != accessHeader {
		return domain.SessionIdentity{}, ErrInvalidAccess
	}
	payload, encodedSignature, ok := strings.Cut(remainder, ".")
	signature, err := base64.RawURLEncoding.Strict().DecodeString(encodedSignature)
	if !ok || err != nil || !hmac.Equal(signature, g.accessSignature(header+"."+payload)) {
		return domain.SessionIdentity{}, ErrInvalidAccess
	}

	body, err := base64.RawURLEncoding.Strict().DecodeString(payload)
	if err != nil {
		return domain.SessionIdentity{}, ErrInvalidAccess
	}
	var claims accessClaims
	now := g.now().Unix()
	if err := json.Unmarshal(body, &claims); err != nil || claims.ExpiresAt <= now ||
		claims.IssuedAt <= 0 || claims.IssuedAt > now {
		return domain.SessionIdentity{}, ErrInvalidAccess
	}
	userID, userErr := uuid.Parse(claims.Subject)
	sessionID, sessionErr := uuid.Parse(claims.SessionID)
	if userErr != nil || sessionErr != nil || userID == uuid.Nil || sessionID == uuid.Nil {
		return domain.SessionIdentity{}, ErrInvalidAccess
	}
	identity := domain.SessionIdentity{UserID: userID.String(), SessionID: sessionID.String()}
	if err := g.VerifySession(ctx, identity); err != nil {
		return domain.SessionIdentity{}, err
	}
	return identity, nil
}

func (g *Guests) VerifySession(ctx context.Context, identity domain.SessionIdentity) error {
	active, err := g.repo.SessionActive(ctx, identity.SessionID, identity.UserID)
	if err != nil {
		return fmt.Errorf("verify access token session: %w", err)
	}
	if !active {
		return ErrInvalidAccess
	}
	return nil
}

func (g *Guests) accessSignature(message string) []byte {
	mac := hmac.New(sha256.New, []byte(g.cfg.key))
	_, _ = mac.Write([]byte(message))
	return mac.Sum(nil)
}
