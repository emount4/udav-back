package domain

import (
	"context"
	"errors"
	"time"
)

var ErrRegistrationExists = errors.New("guest registration already exists")

type Registration struct {
	UserID, SessionID, Name string
	Rating                  int
	SessionExpiresAt        time.Time
	ReplayUntil             time.Time
	RefreshHash             []byte
	Revoked                 bool
}

type NewGuest struct {
	KeyHash, RefreshHash    []byte
	SessionID, Name, Client string
	Rating                  int
	SessionExpiresAt        time.Time
	ReplayUntil             time.Time
}

type GuestRepository interface {
	SessionRepository
	ProfileRepository
	FindGuest(context.Context, []byte) (Registration, error)
	CreateGuest(context.Context, NewGuest) (Registration, error)
	SessionActive(context.Context, string, string) (bool, error)
}

type GuestSession struct {
	UserID, Name, AccessToken, RefreshToken string
	Rating                                  int
	AccessExpiresAt, SessionExpiresAt       time.Time
}
