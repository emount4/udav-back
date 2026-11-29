package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/emount4/udav-back/internal/core/db"
	"github.com/emount4/udav-back/internal/features/gameplay/domain"
)

type RoomStore struct {
	query db.DBTX
}

func NewRoomStore(query db.DBTX) *RoomStore {
	return &RoomStore{query: query}
}

const legacyRoomColumns = `id::text, code, host_id::text, COALESCE(guest_id::text, ''), expires_at, game, rules_version`

func removeExpiredDemoRooms(ctx context.Context, query db.DBTX) error {
	const cleanup = `DELETE FROM battle_rooms WHERE runtime_id IS NULL AND status = 'waiting' AND expires_at <= statement_timestamp()`
	if _, err := query.Exec(ctx, cleanup); err != nil {
		return fmt.Errorf("remove expired demo rooms: %w", err)
	}
	return nil
}

func (s *RoomStore) CreateRoom(ctx context.Context, hostID, code string, spec domain.RoomSpec) (domain.Room, error) {
	if err := removeExpiredDemoRooms(ctx, s.query); err != nil {
		return domain.Room{}, err
	}
	const insert = `
		INSERT INTO battle_rooms (host_id, code, expires_at, game, rules_version)
		VALUES ($1::uuid, $2, now() + $3::bigint * interval '1 second', $4, $5)
		ON CONFLICT (code) DO NOTHING RETURNING ` + legacyRoomColumns
	room, err := scanDemoRoom(s.query.QueryRow(ctx, insert, hostID, code, int64(spec.TTL/time.Second), spec.Game, spec.RulesVersion))
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Room{}, domain.ErrCodeTaken
	}
	if err != nil {
		return domain.Room{}, fmt.Errorf("insert battle room: %w", err)
	}
	return room, nil
}

func (s *RoomStore) JoinRoom(ctx context.Context, userID, code string) (domain.Room, error) {
	// Условие UPDATE проверяется на актуальной строке после конкурентной записи.
	const join = `
		UPDATE battle_rooms
		SET guest_id = CASE WHEN host_id = $1::uuid THEN guest_id ELSE $1::uuid END
		WHERE code = $2 AND runtime_id IS NULL AND status = 'waiting' AND expires_at > clock_timestamp()
		  AND (guest_id IS NULL OR guest_id = $1::uuid OR host_id = $1::uuid)
		RETURNING ` + legacyRoomColumns
	room, err := scanDemoRoom(s.query.QueryRow(ctx, join, userID, code))
	if err == nil {
		return room, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return domain.Room{}, fmt.Errorf("occupy battle room seat: %w", err)
	}
	const findFull = `
		SELECT EXISTS (
			SELECT 1 FROM battle_rooms
			WHERE code = $2 AND runtime_id IS NULL AND status = 'waiting' AND expires_at > clock_timestamp()
			  AND host_id <> $1::uuid AND guest_id <> $1::uuid
		)`
	var full bool
	if err := s.query.QueryRow(ctx, findFull, userID, code).Scan(&full); err != nil {
		return domain.Room{}, fmt.Errorf("check battle room by code: %w", err)
	}
	if full {
		return domain.Room{}, domain.ErrRoomFull
	}
	return domain.Room{}, domain.ErrRoomNotFound
}

func (s *RoomStore) FindRoom(ctx context.Context, userID, id string) (domain.Room, error) {
	const find = `
		SELECT ` + legacyRoomColumns + ` FROM battle_rooms
		WHERE id = $2::uuid AND (host_id = $1::uuid OR guest_id = $1::uuid)
		  AND runtime_id IS NULL AND status = 'waiting' AND expires_at > clock_timestamp()`
	room, err := scanDemoRoom(s.query.QueryRow(ctx, find, userID, id))
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Room{}, domain.ErrRoomNotFound
	}
	if err != nil {
		return domain.Room{}, fmt.Errorf("select battle room: %w", err)
	}
	return room, nil
}

func scanDemoRoom(row db.Row) (domain.Room, error) {
	room := domain.Room{Capacity: domain.DefaultRoomCapacity}
	var host, guest string
	if err := row.Scan(&room.ID, &room.Code, &host, &guest, &room.ExpiresAt, &room.Game, &room.RulesVersion); err != nil {
		return domain.Room{}, fmt.Errorf("scan demo room: %w", err)
	}
	room.ExpiresAt = room.ExpiresAt.UTC()
	room.PlayerIDs = []string{host}
	if guest != "" {
		room.PlayerIDs = append(room.PlayerIDs, guest)
	}
	return room, nil
}
