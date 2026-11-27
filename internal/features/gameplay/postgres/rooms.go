package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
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
const roomScope = ` AND runtime_id IS NOT DISTINCT FROM NULLIF($3, '')::uuid`

func (s *RoomStore) CreateRoom(ctx context.Context, hostID, code, game string, rulesVersion int, ttl time.Duration) (domain.Room, error) {
	const cleanup = `DELETE FROM battle_rooms WHERE runtime_id IS NULL AND status = 'waiting' AND expires_at <= statement_timestamp()`
	if _, err := s.query.Exec(ctx, cleanup); err != nil {
		return domain.Room{}, fmt.Errorf("remove expired battle rooms: %w", err)
	}
	const insert = `
		WITH room AS (
			INSERT INTO battle_rooms (host_id, code, expires_at, runtime_id, game, rules_version)
			VALUES ($1::uuid, $2, now() + $3::bigint * interval '1 second', NULLIF($4, '')::uuid, $5, $6)
			ON CONFLICT (code) DO NOTHING RETURNING *
		), seated AS (
			INSERT INTO battle_participants (battle_id, user_id, seat)
			SELECT id, host_id, 1 FROM room WHERE runtime_id IS NOT NULL
		)
		SELECT ` + roomColumns + ` FROM room`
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
		WITH room AS (
			UPDATE battle_rooms
			SET guest_id = CASE WHEN host_id = $1::uuid THEN guest_id ELSE $1::uuid END
			WHERE code = $2 AND expires_at > clock_timestamp()` + roomScope + `
			  AND (status = 'waiting' OR (runtime_id IS NOT NULL AND status = 'active'))
			  AND ((status = 'waiting' AND guest_id IS NULL) OR guest_id = $1::uuid OR host_id = $1::uuid)
			RETURNING *
		), seated AS (
			INSERT INTO battle_participants (battle_id, user_id, seat)
			SELECT id, guest_id, 2 FROM room WHERE runtime_id IS NOT NULL AND guest_id IS NOT NULL
			ON CONFLICT (battle_id, user_id) DO NOTHING
		)
		SELECT ` + roomColumns + ` FROM room`
	room, err := scanRoom(s.query.QueryRow(ctx, join, userID, code, s.runtimeID))
	if err == nil {
		return room, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return domain.Room{}, fmt.Errorf("occupy battle room seat: %w", err)
	}
	const findFull = `
		SELECT EXISTS (
			SELECT 1 FROM battle_rooms WHERE code = $2 AND expires_at > clock_timestamp()` + roomScope + `
			  AND (status = 'waiting' OR (runtime_id IS NOT NULL AND status = 'active'))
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
		SELECT ` + roomColumns + `, battle_results.payload
		FROM battle_rooms LEFT JOIN battle_results ON battle_results.battle_id = battle_rooms.id
		WHERE id = $2::uuid AND (host_id = $1::uuid OR guest_id = $1::uuid)
		  AND (
			(expires_at > clock_timestamp()` + roomScope + `
			 AND (status = 'waiting' OR (runtime_id IS NOT NULL AND status = 'active')))
			OR (NULLIF($3, '')::uuid IS NOT NULL AND runtime_id IS NOT NULL AND battle_results.battle_id IS NOT NULL)
		  )`
	var result []byte
	room, err := scanRoom(s.query.QueryRow(ctx, find, userID, id, s.runtimeID), &result)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Room{}, domain.ErrRoomNotFound
	}
	if err != nil {
		return domain.Room{}, fmt.Errorf("select battle room: %w", err)
	}
	if len(result) != 0 {
		room.Result = new(domain.BattleResult)
		if err := json.Unmarshal(result, room.Result); err != nil {
			return domain.Room{}, fmt.Errorf("decode saved battle: %w", err)
		}
	}
	return room, nil
}

func scanRoom(row db.Row, additional ...any) (domain.Room, error) {
	var room domain.Room
	var host, guest string
	fields := []any{&room.ID, &room.Code, &host, &guest, &room.ExpiresAt, &room.Game, &room.RulesVersion}
	if err := row.Scan(append(fields, additional...)...); err != nil {
		return domain.Room{}, fmt.Errorf("scan battle room: %w", err)
	}
	room.ExpiresAt = room.ExpiresAt.UTC()
	room.PlayerIDs = []string{host}
	if guest != "" {
		room.PlayerIDs = append(room.PlayerIDs, guest)
	}
	return room, nil
}
