package postgres

import (
	"bytes"
	"context"
	"fmt"

	"github.com/emount4/udav-back/internal/core/db"
	"github.com/emount4/udav-back/internal/core/idempotency"
)

type WriteReplays struct {
	tx db.Transactor
}

func NewWriteReplays(tx db.Transactor) *WriteReplays {
	return &WriteReplays{tx: tx}
}

func (s *WriteReplays) Execute(ctx context.Context, req idempotency.Request, write func(db.DBTX) (idempotency.Response, error)) (idempotency.Response, error) {
	var response idempotency.Response
	err := s.tx.WithinTx(ctx, func(tx db.DBTX) error {
		var err error
		if req.Key == "" {
			response, err = write(tx)
			return err
		}

		// Уникальная запись сериализует одинаковые запросы. Конкурент ждёт фиксации ответа.
		const reserve = `
			INSERT INTO api_write_replays (user_id, method, route, key, fingerprint, expires_at)
			VALUES ($1::uuid, $2, $3, $4::uuid, $5, clock_timestamp() + interval '24 hours')
			ON CONFLICT (user_id, method, route, key) DO UPDATE
			SET fingerprint = EXCLUDED.fingerprint, http_status = NULL, response_body = NULL,
			    expires_at = EXCLUDED.expires_at
			WHERE api_write_replays.expires_at <= clock_timestamp()`
		result, err := tx.Exec(ctx, reserve, req.UserID, req.Method, req.Route, req.Key, req.Fingerprint[:])
		if err != nil {
			return fmt.Errorf("reserve API write replay: %w", err)
		}
		if result.RowsAffected() == 0 {
			response, err = readWriteReplay(ctx, tx, req)
			return err
		}

		response, err = write(tx)
		if err != nil {
			return err
		}
		if err := saveWriteReplay(ctx, tx, req, response); err != nil {
			return err
		}
		return pruneWriteReplays(ctx, tx)
	})
	if err != nil {
		return idempotency.Response{}, fmt.Errorf("execute API write: %w", err)
	}
	return response, nil
}

func readWriteReplay(ctx context.Context, tx db.DBTX, req idempotency.Request) (idempotency.Response, error) {
	const query = `
		SELECT fingerprint, http_status, response_body FROM api_write_replays
		WHERE user_id = $1::uuid AND method = $2 AND route = $3 AND key = $4::uuid`
	var fingerprint []byte
	var response idempotency.Response
	if err := tx.QueryRow(ctx, query, req.UserID, req.Method, req.Route, req.Key).Scan(&fingerprint, &response.Status, &response.Body); err != nil {
		return idempotency.Response{}, fmt.Errorf("read API write replay: %w", err)
	}
	if !bytes.Equal(fingerprint, req.Fingerprint[:]) {
		return idempotency.Response{}, idempotency.ErrConflict
	}
	return response, nil
}

func saveWriteReplay(ctx context.Context, tx db.DBTX, req idempotency.Request, response idempotency.Response) error {
	const query = `
		UPDATE api_write_replays
		SET http_status = $5, response_body = COALESCE($6::bytea, ''::bytea), expires_at = clock_timestamp() + interval '24 hours'
		WHERE user_id = $1::uuid AND method = $2 AND route = $3 AND key = $4::uuid`
	result, err := tx.Exec(ctx, query, req.UserID, req.Method, req.Route, req.Key, response.Status, response.Body)
	if err != nil {
		return fmt.Errorf("save API write replay: %w", err)
	}
	if result.RowsAffected() != 1 {
		return fmt.Errorf("save API write replay: expected one reservation")
	}
	return nil
}

func pruneWriteReplays(ctx context.Context, tx db.DBTX) error {
	const query = `
		WITH expired AS (
			SELECT user_id, method, route, key FROM api_write_replays
			WHERE expires_at <= statement_timestamp()
			ORDER BY expires_at LIMIT 100 FOR UPDATE SKIP LOCKED
		)
		DELETE FROM api_write_replays r USING expired e
		WHERE (r.user_id, r.method, r.route, r.key) = (e.user_id, e.method, e.route, e.key)`
	if _, err := tx.Exec(ctx, query); err != nil {
		return fmt.Errorf("prune expired API write replays: %w", err)
	}
	return nil
}
