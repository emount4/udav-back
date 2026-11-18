package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/emount4/udav-back/internal/app/http/response"
	"github.com/emount4/udav-back/internal/app/http/router"
	"github.com/emount4/udav-back/internal/core/apperror"
	"github.com/emount4/udav-back/internal/core/logger"
	authhttp "github.com/emount4/udav-back/internal/features/auth/httpapi"
	"github.com/emount4/udav-back/internal/features/gameplay/domain"
)

var roomCode = regexp.MustCompile("^[A-Z2-7]{6}$")
var errRoomCode = apperror.New(apperror.InvalidInput, "INVALID_ROOM_CODE", "Нужен код комнаты из шести символов")

type RoomService interface {
	Create(ctx context.Context, userID string) (domain.Room, error)
	Join(ctx context.Context, userID, code string) (domain.Room, error)
	Get(ctx context.Context, userID, id string) (domain.Room, error)
}

type RoomHandler struct {
	rooms RoomService
	log   logger.Logger
}

func NewRoomHandler(rooms RoomService, log logger.Logger) *RoomHandler {
	return &RoomHandler{rooms: rooms, log: log}
}

func RegisterRoutes(routes router.Registrar, handler *RoomHandler, access authhttp.AccessVerifier) {
	routes.Handle(http.MethodPost, "/rooms", authhttp.RequireAccess(access, handler.log, handler.create))
	routes.Handle(http.MethodPost, "/rooms/join", authhttp.RequireAccess(access, handler.log, handler.join))
	routes.Handle(http.MethodGet, "/rooms/{id}", authhttp.RequireAccess(access, handler.log, handler.get))
}

func (h *RoomHandler) create(w http.ResponseWriter, r *http.Request, userID string) {
	room, err := h.rooms.Create(r.Context(), userID)
	h.write(w, r, http.StatusCreated, room, err)
}

func (h *RoomHandler) join(w http.ResponseWriter, r *http.Request, userID string) {
	contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || contentType != "application/json" {
		response.WriteError(w, r, h.log, errRoomCode)
		return
	}
	var input struct {
		Code string `json:"code"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || decoder.Decode(new(any)) != io.EOF {
		response.WriteError(w, r, h.log, errRoomCode)
		return
	}
	code := strings.ToUpper(strings.TrimSpace(input.Code))
	if !roomCode.MatchString(code) {
		response.WriteError(w, r, h.log, errRoomCode)
		return
	}
	room, err := h.rooms.Join(r.Context(), userID, code)
	h.write(w, r, http.StatusOK, room, err)
}

func (h *RoomHandler) get(w http.ResponseWriter, r *http.Request, userID string) {
	room, err := h.rooms.Get(r.Context(), userID, r.PathValue("id"))
	h.write(w, r, http.StatusOK, room, err)
}

func (h *RoomHandler) write(w http.ResponseWriter, r *http.Request, status int, room domain.Room, err error) {
	if err != nil {
		response.WriteError(w, r, h.log, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(struct {
		ID        string    `json:"id"`
		Code      string    `json:"code"`
		PlayerIDs []string  `json:"playerIds"`
		ExpiresAt time.Time `json:"expiresAt"`
	}{room.ID, room.Code, room.PlayerIDs, room.ExpiresAt})
}
