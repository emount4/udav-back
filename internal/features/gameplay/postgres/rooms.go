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
	query     db.DBTX
	runtimeID string
}

func NewRoomStore(query db.DBTX) *RoomStore {
	return &RoomStore{query: query}
}

// Новый процесс не открывает комнаты, состояние которых осталось в прежнем процессе.
func NewBattleStore(query db.DBTX, runtimeID string) *RoomStore {
	return &RoomStore{query: query, runtimeID: runtimeID}
}

const roomColumns = `id::text, code, host_id::text, COALESCE(guest_id::text, ''), expires_at, game, rules_version`
const roomWaiting = `status = 'waiting' AND expires_at > clock_timestamp()`
const roomScope = ` AND runtime_id IS NOT DISTINCT FROM NULLIF($3, '')::uuid`

func (s *RoomStore) CreateRoom(ctx context.Context, hostID, code, game string, rulesVersion int, ttl time.Duration) (domain.Room, error) {
	const cleanup = `DELETE FROM battle_rooms WHERE status = 'waiting' AND expires_at <= statement_timestamp()`
	if _, err := s.query.Exec(ctx, cleanup); err != nil {
		return domain.Room{}, fmt.Errorf("remove expired battle rooms: %w", err)
	}
	const insert = `
		INSERT INTO battle_rooms (host_id, code, expires_at, runtime_id, game, rules_version)
		VALUES ($1::uuid, $2, now() + $3::bigint * interval '1 second', NULLIF($4, '')::uuid, $5, $6)
		ON CONFLICT (code) DO NOTHING
		RETURNING ` + roomColumns
	room, err := scanRoom(s.query.QueryRow(ctx, insert, hostID, code, int64(ttl/time.Second), s.runtimeID, game, rulesVersion))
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
		WHERE code = $2 AND ` + roomWaiting + roomScope + `
		  AND (guest_id IS NULL OR guest_id = $1::uuid OR host_id = $1::uuid)
		RETURNING ` + roomColumns
	room, err := scanRoom(s.query.QueryRow(ctx, join, userID, code, s.runtimeID))
	if err == nil {
		return room, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return domain.Room{}, fmt.Errorf("occupy battle room seat: %w", err)
	}
	const findFull = `
		SELECT EXISTS (
			SELECT 1 FROM battle_rooms WHERE code = $2 AND ` + roomWaiting + roomScope + `
			  AND host_id <> $1::uuid AND guest_id <> $1::uuid
		)`
	var full bool
	if err := s.query.QueryRow(ctx, findFull, userID, code, s.runtimeID).Scan(&full); err != nil {
		return domain.Room{}, fmt.Errorf("check battle room by code: %w", err)
	}
	if full {
		return domain.Room{}, domain.ErrRoomFull
	}
	return domain.Room{}, domain.ErrRoomNotFound
}

func (s *RoomStore) FindRoom(ctx context.Context, userID, id string) (domain.Room, error) {
	const find = `
		SELECT ` + roomColumns + `
		FROM battle_rooms
		WHERE id = $2::uuid AND (host_id = $1::uuid OR guest_id = $1::uuid)
		  AND ` + roomWaiting + roomScope
	room, err := scanRoom(s.query.QueryRow(ctx, find, userID, id, s.runtimeID))
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Room{}, domain.ErrRoomNotFound
	}
	if err != nil {
		return domain.Room{}, fmt.Errorf("select battle room: %w", err)
	}
	return room, nil
}

func scanRoom(row db.Row) (domain.Room, error) {
	var room domain.Room
	var host, guest string
	if err := row.Scan(&room.ID, &room.Code, &host, &guest, &room.ExpiresAt, &room.Game, &room.RulesVersion); err != nil {
		return domain.Room{}, fmt.Errorf("scan battle room: %w", err)
	}
	room.ExpiresAt = room.ExpiresAt.UTC()
	room.PlayerIDs = []string{host}
	if guest != "" {
		room.PlayerIDs = append(room.PlayerIDs, guest)
	}
	return room, nil
}
