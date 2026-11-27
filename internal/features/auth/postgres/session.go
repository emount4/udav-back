package postgres

import (
	"context"
	"fmt"

	"github.com/emount4/udav-back/internal/core/db"
	"github.com/emount4/udav-back/internal/features/auth/domain"
)

func (g *Guests) MutateRefresh(ctx context.Context, tokenHash, keyHash []byte, decide func(domain.RefreshSession) (domain.SessionChange, error)) error {
	err := g.tx.WithinTx(ctx, func(tx db.DBTX) error {
		const lockSession = `
			SELECT s.id::text
			FROM session_refresh_tokens t
			JOIN sessions s ON s.id = t.session_id
			WHERE t.token_hash = $1
			FOR UPDATE OF s`
		var sessionID string
		if err := tx.QueryRow(ctx, lockSession, tokenHash).Scan(&sessionID); err != nil {
			return fmt.Errorf("lock refresh session: %w", err)
		}

		// После ожидания блокировки новый запрос читает уже зафиксированную ротацию.
		const readSession = `
			SELECT s.user_id::text, COALESCE(s.client, ''), u.name, u.rating, s.expires_at,
			       s.revoked_at IS NOT NULL, t.used_at IS NOT NULL, current_token.token_hash,
			       attempt.token_hash, attempt.used_at
			FROM sessions s
			JOIN users u ON u.id = s.user_id
			JOIN session_refresh_tokens t ON t.session_id = s.id AND t.token_hash = $2
			LEFT JOIN session_refresh_tokens current_token ON current_token.session_id = s.id AND current_token.used_at IS NULL
			LEFT JOIN session_refresh_tokens attempt ON attempt.session_id = s.id AND attempt.rotation_key_hash = $3
			WHERE s.id = $1::uuid`
		state := domain.RefreshSession{ID: sessionID}
		if err := tx.QueryRow(ctx, readSession, sessionID, tokenHash, keyHash).Scan(
			&state.UserID, &state.Client, &state.Name, &state.Rating, &state.ExpiresAt,
			&state.Revoked, &state.Used, &state.CurrentHash, &state.AttemptSourceHash, &state.AttemptAt,
		); err != nil {
			return fmt.Errorf("read locked refresh session: %w", err)
		}

		change, err := decide(state)
		if err != nil {
			return err
		}
		if change.Revoke {
			const revoke = `UPDATE sessions SET revoked_at = clock_timestamp() WHERE id = $1::uuid AND revoked_at IS NULL`
			if _, err := tx.Exec(ctx, revoke, sessionID); err != nil {
				return fmt.Errorf("revoke refresh session: %w", err)
			}
		}
		if change.NewTokenHash != nil {
			return rotateRefresh(ctx, tx, sessionID, tokenHash, keyHash, change)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("mutate refresh session: %w", err)
	}
	return nil
}

func rotateRefresh(ctx context.Context, tx db.DBTX, sessionID string, tokenHash, keyHash []byte, change domain.SessionChange) error {
	const markUsed = `
		UPDATE session_refresh_tokens
		SET used_at = clock_timestamp(), rotation_key_hash = $2
		WHERE token_hash = $1 AND used_at IS NULL`
	result, err := tx.Exec(ctx, markUsed, tokenHash, keyHash)
	if err != nil {
		return fmt.Errorf("mark refresh token used: %w", err)
	}
	if result.RowsAffected() != 1 {
		return fmt.Errorf("mark refresh token used: expected one active token")
	}

	const insertNext = `INSERT INTO session_refresh_tokens (session_id, token_hash) VALUES ($1::uuid, $2)`
	if _, err := tx.Exec(ctx, insertNext, sessionID, change.NewTokenHash); err != nil {
		return fmt.Errorf("insert rotated refresh token: %w", err)
	}
	const bindClient = `UPDATE sessions SET client = $2 WHERE id = $1::uuid AND client IS NULL`
	if _, err := tx.Exec(ctx, bindClient, sessionID, change.Client); err != nil {
		return fmt.Errorf("bind refresh session client: %w", err)
	}
	return nil
}

func (g *Guests) FindProfile(ctx context.Context, userID string) (domain.Profile, error) {
	const query = `SELECT id::text, name, bio, avatar_asset_id::text, rating, version FROM users WHERE id = $1::uuid`
	var profile domain.Profile
	if err := g.query.QueryRow(ctx, query, userID).Scan(
		&profile.ID, &profile.Name, &profile.Bio, &profile.AvatarAssetID, &profile.Rating, &profile.Version,
	); err != nil {
		return domain.Profile{}, fmt.Errorf("find guest profile: %w", err)
	}
	return profile, nil
}
