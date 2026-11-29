package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/emount4/udav-back/internal/app/http/request"
	"github.com/emount4/udav-back/internal/app/http/response"
	"github.com/emount4/udav-back/internal/app/http/router"
	"github.com/emount4/udav-back/internal/core/apperror"
	"github.com/emount4/udav-back/internal/core/db"
	"github.com/emount4/udav-back/internal/core/idempotency"
	"github.com/emount4/udav-back/internal/core/logger"
	"github.com/emount4/udav-back/internal/core/websocket"
	authhttp "github.com/emount4/udav-back/internal/features/auth/httpapi"
	"github.com/emount4/udav-back/internal/features/gameplay/domain"
)

type BattleCodes interface {
	CreateForGame(ctx context.Context, userID, game string, capacity int) (domain.Room, error)
	Join(ctx context.Context, userID, code string) (domain.Room, error)
}

type Battles interface {
	LiveRoomService
	Snapshot(ctx context.Context, userID, id string) (domain.Room, domain.RoomState, error)
}

type BattleHandler struct {
	codes   func(db.DBTX) BattleCodes
	writes  idempotency.Executor
	battles Battles
	live    *LiveHandler
	log     logger.Logger
}

func NewBattleHandler(codes func(db.DBTX) BattleCodes, writes idempotency.Executor, battles Battles, sockets websocket.Upgrader, log logger.Logger) *BattleHandler {
	return &BattleHandler{codes: codes, writes: writes, battles: battles, live: NewLiveHandler(battles, sockets, log), log: log}
}

func RegisterBattleRoutes(routes router.Registrar, h *BattleHandler, access authhttp.AccessVerifier) {
	routes.Handle(http.MethodPost, "/battle-codes", authhttp.RequireAccess(access, h.log, h.create))
	routes.Handle(http.MethodPost, "/battle-codes/join", authhttp.RequireAccess(access, h.log, h.join))
	routes.Handle(http.MethodGet, "/battles/{id}", authhttp.RequireAccess(access, h.log, h.snapshot))
	routes.Handle(http.MethodPost, "/battles/{id}/ticket", authhttp.RequireAccess(access, h.log, h.live.battleTicket))
	routes.Handle(http.MethodGet, "/battles/ws", http.HandlerFunc(h.live.connectBattle))
}

var errBattleGame = apperror.New(apperror.InvalidInput, "INVALID_BATTLE_GAME", "Передайте JSON с идентификатором игры")
var errBattleCapacity = apperror.New(apperror.InvalidInput, "INVALID_ROOM_CAPACITY", "Выберите доступный для игры размер комнаты")

func (h *BattleHandler) create(w http.ResponseWriter, r *http.Request, userID string) {
	var input struct {
		Game     string          `json:"game"`
		Capacity json.RawMessage `json:"capacity"`
	}
	if !decodeRoomRequest(w, r, &input) || input.Game == "" || strings.ContainsRune(input.Game, 0) {
		response.WriteError(w, r, h.log, errBattleGame)
		return
	}
	capacity := domain.DefaultRoomCapacity
	if input.Capacity != nil {
		var requested int
		if err := json.Unmarshal(input.Capacity, &requested); err != nil || requested < domain.DefaultRoomCapacity {
			response.WriteError(w, r, h.log, errBattleCapacity)
			return
		}
		capacity = requested
	}
	fingerprint := input.Game
	if capacity != domain.DefaultRoomCapacity {
		// Сохраняем прежний отпечаток для двухместного контракта и его записанных повторов.
		fingerprint += "\x00" + strconv.Itoa(capacity)
	}
	h.writeCode(w, r, userID, fingerprint, http.StatusCreated, func(codes BattleCodes) (domain.Room, error) {
		room, err := codes.CreateForGame(r.Context(), userID, input.Game, capacity)
		if errors.Is(err, domain.ErrCapacity) {
			return domain.Room{}, errBattleCapacity
		}
		return room, err
	})
}

func (h *BattleHandler) join(w http.ResponseWriter, r *http.Request, userID string) {
	code, ok := decodeRoomCode(w, r)
	if !ok {
		response.WriteError(w, r, h.log, errRoomCode)
		return
	}
	h.writeCode(w, r, userID, code, http.StatusOK, func(codes BattleCodes) (domain.Room, error) {
		return codes.Join(r.Context(), userID, code)
	})
}

func (h *BattleHandler) writeCode(w http.ResponseWriter, r *http.Request, userID, normalizedInput string, status int, write func(BattleCodes) (domain.Room, error)) {
	key, valid := request.IdempotencyKey(r)
	if len(r.Header.Values("Idempotency-Key")) != 0 && !valid {
		response.WriteError(w, r, h.log, request.ErrIdempotencyKey)
		return
	}
	req := idempotency.Request{
		UserID: userID, Method: r.Method, Route: strings.TrimPrefix(r.Pattern, r.Method+" "), Key: key,
		Fingerprint: sha256.Sum256([]byte(r.URL.EscapedPath() + "\x00" + normalizedInput)),
	}
	result, err := h.writes.Execute(r.Context(), req, func(tx db.DBTX) (idempotency.Response, error) {
		room, err := write(h.codes(tx))
		if err != nil {
			return idempotency.Response{}, err
		}
		body, err := json.Marshal(battleCode(room))
		if err != nil {
			return idempotency.Response{}, fmt.Errorf("encode battle code response: %w", err)
		}
		return idempotency.Response{Status: status, Body: body}, nil
	})
	if err != nil {
		response.WriteError(w, r, h.log, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(result.Status)
	_, _ = w.Write(result.Body)
}

func decodeRoomRequest(w http.ResponseWriter, r *http.Request, input any) bool {
	contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || contentType != "application/json" {
		return false
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	decoder.DisallowUnknownFields()
	return decoder.Decode(input) == nil && decoder.Decode(new(any)) == io.EOF
}

func decodeRoomCode(w http.ResponseWriter, r *http.Request) (string, bool) {
	var input struct {
		Code string `json:"code"`
	}
	if !decodeRoomRequest(w, r, &input) {
		return "", false
	}
	code := strings.ToUpper(strings.TrimSpace(input.Code))
	return code, roomCode.MatchString(code)
}

func writeBattleJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

type codeResponse struct {
	BattleID     string   `json:"battleId"`
	Code         string   `json:"code"`
	ExpiresAt    string   `json:"expiresAt"`
	Game         string   `json:"game"`
	Mode         string   `json:"mode"`
	RulesVersion int      `json:"rulesVersion"`
	Capacity     int      `json:"capacity"`
	PlayerIDs    []string `json:"playerIds"`
}

func battleCode(room domain.Room) codeResponse {
	return codeResponse{BattleID: room.ID, Code: room.Code, ExpiresAt: response.UTCMillis(room.ExpiresAt), Game: room.Game, Mode: "friendly", RulesVersion: room.RulesVersion, Capacity: room.Capacity, PlayerIDs: room.PlayerIDs}
}

func (h *BattleHandler) snapshot(w http.ResponseWriter, r *http.Request, userID string) {
	room, state, err := h.battles.Snapshot(r.Context(), userID, r.PathValue("id"))
	if err != nil {
		response.WriteError(w, r, h.log, err)
		return
	}
	writeBattleJSON(w, http.StatusOK, struct {
		codeResponse
		State      battleSnapshot `json:"state"`
		Result     any            `json:"result,omitempty"`
		ServerSeq  uint64         `json:"serverSeq"`
		ServerTime string         `json:"serverTime"`
	}{battleCode(room), newBattleSnapshot(state, time.Now()), formatBattleResult(state.Result), state.Sequence, response.UTCMillis(state.ServerTime)})
}

type flashPayload struct {
	Round  int    `json:"round"`
	Index  int    `json:"index"`
	Value  int    `json:"value"`
	ShowAt string `json:"showAt"`
	HideAt string `json:"hideAt"`
}

type battleSnapshot struct {
	Game                  string           `json:"game"`
	Mode                  string           `json:"mode"`
	RulesVersion          int              `json:"rulesVersion"`
	Capacity              int              `json:"capacity,omitempty"`
	Phase                 domain.RoomPhase `json:"phase"`
	StartsAt              string           `json:"startsAt,omitempty"`
	Players               []playerState    `json:"players"`
	Round                 int              `json:"round,omitempty"`
	RoundPhase            string           `json:"roundPhase,omitempty"`
	PhaseEndsAt           string           `json:"phaseEndsAt,omitempty"`
	Length                int              `json:"length,omitempty"`
	Flash                 *flashPayload    `json:"flash,omitempty"`
	LastAcceptedClientSeq uint64           `json:"lastAcceptedClientSeq"`
}

func newBattleSnapshot(state domain.RoomState, now time.Time) battleSnapshot {
	snapshot := battleSnapshot{
		Game: state.Game, Mode: "friendly", RulesVersion: state.RulesVersion, Capacity: state.Capacity, Phase: state.Phase,
		Players: make([]playerState, 0, len(state.Players)), LastAcceptedClientSeq: state.LastAcceptedClientSeq,
	}
	if state.StartsAt != nil {
		snapshot.StartsAt = response.UTCMillis(*state.StartsAt)
	}
	for _, player := range state.Players {
		snapshot.Players = append(snapshot.Players, playerState{player: player})
	}
	if state.Round == nil || state.StartsAt == nil || state.Result != nil {
		return snapshot
	}
	round := state.Round
	snapshot.Round, snapshot.RoundPhase, snapshot.Length = round.Number, round.Phase, round.Length
	if round.EndsAt > 0 {
		snapshot.PhaseEndsAt = response.UTCMillis(state.StartsAt.Add(round.EndsAt))
	}
	if flash := round.Flash; flash != nil && !now.Before(state.StartsAt.Add(flash.ShowAt)) && now.Before(state.StartsAt.Add(flash.HideAt)) {
		snapshot.Flash = &flashPayload{Round: flash.Round, Index: flash.Index, Value: flash.Value, ShowAt: response.UTCMillis(state.StartsAt.Add(flash.ShowAt)), HideAt: response.UTCMillis(state.StartsAt.Add(flash.HideAt))}
	}
	return snapshot
}

func formatBattleResult(value any) any {
	result, ok := value.(domain.BattleResult)
	if !ok {
		return value
	}
	return struct {
		domain.BattleResult
		FinishedAt string `json:"finishedAt"`
	}{result, response.UTCMillis(result.FinishedAt)}
}
