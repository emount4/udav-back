package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/emount4/udav-back/internal/core/db"
	"github.com/emount4/udav-back/internal/features/avatars/domain"
)

type Uploads struct {
	query db.DBTX
	tx    db.Transactor
}

func NewUploads(query db.DBTX, tx db.Transactor) *Uploads {
	return &Uploads{query: query, tx: tx}
}

func (s *Uploads) Create(ctx context.Context, ownerID string, upload domain.Upload, maxPending, maxPerHour int) error {
	err := s.tx.WithinTx(ctx, func(tx db.DBTX) error {
		// Блокировка владельца не даёт параллельным запросам обойти квоту.
		const lock = `SELECT id::text FROM users WHERE id = $1::uuid FOR UPDATE`
		var userID string
		if err := tx.QueryRow(ctx, lock, ownerID).Scan(&userID); err != nil {
			return fmt.Errorf("lock avatar upload owner: %w", err)
		}
		const count = `SELECT count(*) FILTER (WHERE confirmed_at IS NULL AND expires_at > clock_timestamp()),
			count(*) FILTER (WHERE created_at > clock_timestamp() - interval '1 hour')
			FROM avatar_uploads WHERE user_id = $1::uuid AND
			(created_at > clock_timestamp() - interval '1 hour' OR (confirmed_at IS NULL AND expires_at > clock_timestamp()))`
		var pending, recent int
		if err := tx.QueryRow(ctx, count, userID).Scan(&pending, &recent); err != nil {
			return fmt.Errorf("read avatar upload quota: %w", err)
		}
		if pending >= maxPending || recent >= maxPerHour {
			return domain.ErrQuota
		}
		const insert = `INSERT INTO avatar_uploads (id, user_id, content_type, size_bytes, expires_at)
			VALUES ($1::uuid, $2::uuid, $3, $4, $5)`
		if _, err := tx.Exec(ctx, insert, upload.ID, userID, upload.ContentType, upload.SizeBytes, upload.ExpiresAt); err != nil {
			return fmt.Errorf("insert avatar upload: %w", err)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("create avatar upload: %w", err)
	}
	return nil
}

const uploadColumns = `a.id::text, a.content_type, a.size_bytes, a.expires_at, a.confirmed_at IS NOT NULL,
	COALESCE(a.width, 0), COALESCE(a.height, 0), COALESCE(a.sha256, '')`

func (s *Uploads) Confirm(ctx context.Context, ownerID, id string, verify func(domain.Upload) (domain.Image, error)) (domain.Upload, error) {
	var upload domain.Upload
	err := s.tx.WithinTx(ctx, func(tx db.DBTX) error {
		const find = `SELECT ` + uploadColumns + ` FROM avatar_uploads a WHERE a.id = $1::uuid AND a.user_id = $2::uuid FOR UPDATE SKIP LOCKED`
		var err error
		upload, err = scanUpload(tx.QueryRow(ctx, find, id, ownerID))
		if errors.Is(err, sql.ErrNoRows) {
			// Параллельное подтверждение не должно ждать проверки изображения, удерживая соединение.
			const exists = `SELECT EXISTS (SELECT 1 FROM avatar_uploads WHERE id = $1::uuid AND user_id = $2::uuid)`
			var locked bool
			if err := tx.QueryRow(ctx, exists, id, ownerID).Scan(&locked); err != nil {
				return fmt.Errorf("check locked avatar upload: %w", err)
			}
			if locked {
				return domain.ErrBusy
			}
		}
		if err != nil {
			return fmt.Errorf("read avatar upload for confirmation: %w", err)
		}
		if upload.Confirmed {
			return nil
		}

		image, err := verify(upload)
		if err != nil {
			return err
		}
		const update = `UPDATE avatar_uploads SET confirmed_at = clock_timestamp(), width = $2, height = $3, sha256 = $4 WHERE id = $1::uuid`
		if _, err := tx.Exec(ctx, update, upload.ID, image.Width, image.Height, image.SHA256); err != nil {
			return fmt.Errorf("mark avatar upload confirmed: %w", err)
		}
		upload.Confirmed, upload.Image = true, image
		return nil
	})
	if err != nil {
		return domain.Upload{}, fmt.Errorf("confirm avatar upload: %w", err)
	}
	return upload, nil
}

func (s *Uploads) Owns(ctx context.Context, ownerID, id string) (bool, error) {
	const query = `SELECT EXISTS (SELECT 1 FROM avatar_uploads WHERE id = $1::uuid AND user_id = $2::uuid AND confirmed_at IS NOT NULL)`
	var owned bool
	if err := s.query.QueryRow(ctx, query, id, ownerID).Scan(&owned); err != nil {
		return false, fmt.Errorf("check avatar ownership: %w", err)
	}
	return owned, nil
}

func (s *Uploads) Published(ctx context.Context, id string) (domain.Upload, error) {
	const query = `SELECT ` + uploadColumns + ` FROM avatar_uploads a JOIN users u ON u.id = a.user_id AND u.avatar_asset_id = a.id
		WHERE a.id = $1::uuid AND a.confirmed_at IS NOT NULL`
	upload, err := scanUpload(s.query.QueryRow(ctx, query, id))
	if err != nil {
		return domain.Upload{}, fmt.Errorf("find published avatar: %w", err)
	}
	return upload, nil
}

func (s *Uploads) Expired(ctx context.Context, cutoff time.Time, limit int) ([]domain.Upload, error) {
	const query = `SELECT ` + uploadColumns + ` FROM avatar_uploads a
		WHERE a.expires_at < $1 AND a.cleaned_at IS NULL ORDER BY a.expires_at LIMIT $2`
	rows, err := s.query.Query(ctx, query, cutoff, limit)
	if err != nil {
		return nil, fmt.Errorf("find expired avatar uploads: %w", err)
	}
	defer rows.Close()
	var uploads []domain.Upload
	for rows.Next() {
		upload, err := scanUpload(rows)
		if err != nil {
			return nil, fmt.Errorf("read expired avatar upload: %w", err)
		}
		uploads = append(uploads, upload)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate expired avatar uploads: %w", err)
	}
	return uploads, nil
}

func (s *Uploads) MarkCleaned(ctx context.Context, id string, confirmed bool) error {
	query := `DELETE FROM avatar_uploads WHERE id = $1::uuid AND confirmed_at IS NULL`
	if confirmed {
		query = `UPDATE avatar_uploads SET cleaned_at = clock_timestamp() WHERE id = $1::uuid AND cleaned_at IS NULL`
	}
	if _, err := s.query.Exec(ctx, query, id); err != nil {
		return fmt.Errorf("record avatar upload cleanup: %w", err)
	}
	return nil
}

func scanUpload(row db.Row) (domain.Upload, error) {
	var upload domain.Upload
	err := row.Scan(&upload.ID, &upload.ContentType, &upload.SizeBytes, &upload.ExpiresAt, &upload.Confirmed,
		&upload.Image.Width, &upload.Image.Height, &upload.Image.SHA256)
	return upload, err
}
