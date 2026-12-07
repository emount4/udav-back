package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/emount4/udav-back/internal/core/db"
	"github.com/emount4/udav-back/internal/features/gameplay/domain"
)

type BattleStore struct {
	query     db.DBTX
	runtimeID string
}

// Для записей передаётся DBTX внешней транзакции, которая хранит и ответ на запрос.
func NewBattleStore(query db.DBTX, runtimeID string) *BattleStore {
	return &BattleStore{query: query, runtimeID: runtimeID}
}

const battleRoomColumns = `r.id::text, r.code, r.expires_at, r.game, r.mode, r.rules_version, r.capacity`
const battleRoster = `ARRAY(SELECT user_id::text FROM battle_participants WHERE battle_id = r.id ORDER BY seat)`

func (s *BattleStore) CreateRoom(ctx context.Context, hostID, code string, spec domain.RoomSpec) (domain.Room, error) {
	if err := removeExpiredDemoRooms(ctx, s.query); err != nil {
		return domain.Room{}, err
	}
	const insert = `
		WITH room AS (
			INSERT INTO battle_rooms (host_id, code, expires_at, runtime_id, game, mode, rules_version, capacity)
			VALUES ($1::uuid, $2, now() + $3::bigint * interval '1 second', $4::uuid, $5, $6, $7, $8)
			ON CONFLICT (code) DO NOTHING RETURNING *
		), seated AS (
			INSERT INTO battle_participants (battle_id, user_id, seat)
			SELECT id, host_id, 1 FROM room RETURNING user_id
		)
		SELECT ` + battleRoomColumns + `, ARRAY(SELECT user_id::text FROM seated) FROM room r`
	room, err := scanBattleRoom(s.query.QueryRow(ctx, insert, hostID, code, int64(spec.TTL/time.Second), s.runtimeID, spec.Game, spec.Mode, spec.RulesVersion, spec.Capacity))
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Room{}, domain.ErrCodeTaken
	}
	if err != nil {
		return domain.Room{}, fmt.Errorf("insert battle room with host: %w", err)
	}
	return room, nil
}

func (s *BattleStore) JoinRoom(ctx context.Context, userID, code string) (domain.Room, error) {
	const lock = `
		SELECT id::text FROM battle_rooms
		WHERE code = $1 AND runtime_id = $2::uuid FOR UPDATE`
	var id string
	if err := s.query.QueryRow(ctx, lock, code, s.runtimeID).Scan(&id); errors.Is(err, sql.ErrNoRows) {
		return domain.Room{}, domain.ErrRoomNotFound
	} else if err != nil {
		return domain.Room{}, fmt.Errorf("lock battle room for join: %w", err)
	}

	// После блокировки новый запрос видит состав, который успел записать предыдущий вход.
	const read = `
		SELECT ` + battleRoomColumns + `, ` + battleRoster + `, r.status
		FROM battle_rooms r
		WHERE r.id = $1::uuid AND r.expires_at > clock_timestamp() AND r.status IN ('waiting', 'active')`
	var status string
	room, err := scanBattleRoom(s.query.QueryRow(ctx, read, id), &status)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Room{}, domain.ErrRoomNotFound
	}
	if err != nil {
		return domain.Room{}, fmt.Errorf("read locked battle room: %w", err)
	}
	if slices.Contains(room.PlayerIDs, userID) {
		return room, nil
	}
	if status != "waiting" || len(room.PlayerIDs) >= room.Capacity {
		return domain.Room{}, domain.ErrRoomFull
	}

	// Второе место также зеркалируется в guest_id для чтения финалов прежней версией API после отката.
	const seat = `
		WITH seated AS (
			INSERT INTO battle_participants (battle_id, user_id, seat)
			SELECT $1::uuid, $2::uuid, slot.seat
			FROM generate_series(1, $3::integer) AS slot(seat)
			WHERE NOT EXISTS (
				SELECT 1 FROM battle_participants p WHERE p.battle_id = $1::uuid AND p.seat = slot.seat
			)
			ORDER BY slot.seat LIMIT 1
			RETURNING user_id, seat
		), mirror AS (
			UPDATE battle_rooms r SET guest_id = seated.user_id
			FROM seated WHERE r.id = $1::uuid AND seated.seat = 2
		)
		SELECT ARRAY(
			SELECT roster.user_id::text FROM (
				SELECT user_id, seat FROM battle_participants WHERE battle_id = $1::uuid
				UNION ALL SELECT user_id, seat FROM seated
			) roster ORDER BY roster.seat
		) FROM seated`
	if err := s.query.QueryRow(ctx, seat, id, userID, room.Capacity).Scan(&room.PlayerIDs); err != nil {
		return domain.Room{}, fmt.Errorf("occupy battle participant seat: %w", err)
	}
	return room, nil
}

func (s *BattleStore) FindRoom(ctx context.Context, userID, id string) (domain.Room, error) {
	const find = `
		SELECT ` + battleRoomColumns + `, ` + battleRoster + `, result.payload, ` + battleProfiles + `
		FROM battle_rooms r LEFT JOIN battle_results result ON result.battle_id = r.id
		WHERE r.id = $2::uuid AND r.runtime_id IS NOT NULL
		  AND EXISTS (SELECT 1 FROM battle_participants p WHERE p.battle_id = r.id AND p.user_id = $1::uuid)
		  AND (result.battle_id IS NOT NULL OR (
			r.runtime_id = $3::uuid AND r.expires_at > clock_timestamp() AND r.status IN ('waiting', 'active')
		  ))`
	var result, profiles []byte
	room, err := scanBattleRoom(s.query.QueryRow(ctx, find, userID, id, s.runtimeID), &result, &profiles)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Room{}, domain.ErrRoomNotFound
	}
	if err != nil {
		return domain.Room{}, fmt.Errorf("select battle room: %w", err)
	}
	room.PlayerProfiles, err = decodePlayerProfiles(profiles)
	if err != nil {
		return domain.Room{}, err
	}
	if len(result) != 0 {
		room.Result = new(domain.BattleResult)
		if err := json.Unmarshal(result, room.Result); err != nil {
			return domain.Room{}, fmt.Errorf("decode saved battle: %w", err)
		}
	}
	return room, nil
}

func scanBattleRoom(row db.Row, extra ...any) (domain.Room, error) {
	var room domain.Room
	fields := []any{&room.ID, &room.Code, &room.ExpiresAt, &room.Game, &room.Mode, &room.RulesVersion, &room.Capacity, &room.PlayerIDs}
	if err := row.Scan(append(fields, extra...)...); err != nil {
		return domain.Room{}, fmt.Errorf("scan battle room: %w", err)
	}
	room.ExpiresAt = room.ExpiresAt.UTC()
	return room, nil
}
