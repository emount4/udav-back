package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/emount4/udav-back/internal/core/db"
	"github.com/emount4/udav-back/internal/features/auth/domain"
)

type Guests struct {
	query db.DBTX
	tx    db.Transactor
}

func NewGuests(query db.DBTX, tx db.Transactor) *Guests {
	return &Guests{query: query, tx: tx}
}

func (g *Guests) SessionActive(ctx context.Context, sessionID, userID string) (bool, error) {
	const query = `
		SELECT EXISTS (
		    SELECT 1 FROM sessions
		    WHERE id = $1::uuid AND user_id = $2::uuid AND revoked_at IS NULL AND expires_at > now()
		)`
	var active bool
	if err := g.query.QueryRow(ctx, query, sessionID, userID).Scan(&active); err != nil {
		return false, fmt.Errorf("check access session: %w", err)
	}
	return active, nil
}

func (g *Guests) FindGuest(ctx context.Context, keyHash []byte) (domain.Registration, error) {
	const query = `
		SELECT u.id::text, s.id::text, u.name, u.rating, s.expires_at, r.expires_at,
		       t.token_hash, s.revoked_at IS NOT NULL
		FROM guest_registrations r
		JOIN sessions s ON s.id = r.session_id
		JOIN users u ON u.id = s.user_id
		LEFT JOIN session_refresh_tokens t ON t.session_id = s.id AND t.used_at IS NULL
		WHERE r.key_hash = $1`
	var result domain.Registration
	err := g.query.QueryRow(ctx, query, keyHash).Scan(
		&result.UserID, &result.SessionID, &result.Name, &result.Rating,
		&result.SessionExpiresAt, &result.ReplayUntil, &result.RefreshHash, &result.Revoked,
	)
	if err != nil {
		return domain.Registration{}, fmt.Errorf("find guest registration: %w", err)
	}
	return result, nil
}

func (g *Guests) CreateGuest(ctx context.Context, guest domain.NewGuest) (domain.Registration, error) {
	const query = `
		WITH guest AS (
		    INSERT INTO users (name, rating) VALUES ($1, $2)
		    RETURNING id, name, rating
		), session AS (
		    INSERT INTO sessions (id, user_id, expires_at, client)
		    SELECT $3::uuid, id, $4, $8 FROM guest RETURNING id, expires_at
		), token AS (
		    INSERT INTO session_refresh_tokens (session_id, token_hash)
		    SELECT id, $5 FROM session
		), registration AS (
		    INSERT INTO guest_registrations (key_hash, session_id, expires_at)
		    SELECT $6, id, $7 FROM session
		    ON CONFLICT (key_hash) DO NOTHING RETURNING expires_at
		)
		SELECT guest.id::text, session.id::text, guest.name, guest.rating,
		       session.expires_at, registration.expires_at
		FROM guest CROSS JOIN session CROSS JOIN registration`
	var result domain.Registration
	err := g.tx.WithinTx(ctx, func(tx db.DBTX) error {
		err := tx.QueryRow(ctx, query, guest.Name, guest.Rating, guest.SessionID,
			guest.SessionExpiresAt, guest.RefreshHash, guest.KeyHash, guest.ReplayUntil, guest.Client).Scan(
			&result.UserID, &result.SessionID, &result.Name, &result.Rating, &result.SessionExpiresAt, &result.ReplayUntil,
		)
		if errors.Is(err, sql.ErrNoRows) {
			// Проигравшая транзакция откатывает также профиль и сессию.
			return domain.ErrRegistrationExists
		}
		if err != nil {
			return fmt.Errorf("insert guest and session: %w", err)
		}
		return nil
	})
	if err != nil {
		return domain.Registration{}, fmt.Errorf("create guest registration: %w", err)
	}
	result.RefreshHash = guest.RefreshHash
	return result, nil
}
