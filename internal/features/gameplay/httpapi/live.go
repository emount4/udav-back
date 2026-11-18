package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/emount4/udav-back/internal/app/http/response"
	"github.com/emount4/udav-back/internal/app/http/router"
	"github.com/emount4/udav-back/internal/core/logger"
	"github.com/emount4/udav-back/internal/core/websocket"
	authhttp "github.com/emount4/udav-back/internal/features/auth/httpapi"
	"github.com/emount4/udav-back/internal/features/gameplay/domain"
)

type LiveRoomService interface {
	IssueTicket(context.Context, string, string) (string, time.Time, error)
	RedeemTicket(context.Context, string) (domain.Room, string, error)
	Attach(domain.Room, string) (domain.LiveSession, error)
}

type LiveHandler struct {
	live    LiveRoomService
	sockets websocket.Upgrader
	log     logger.Logger
}

func NewLiveHandler(live LiveRoomService, sockets websocket.Upgrader, log logger.Logger) *LiveHandler {
	return &LiveHandler{live: live, sockets: sockets, log: log}
}

func RegisterLiveRoutes(routes router.Registrar, handler *LiveHandler, access authhttp.AccessVerifier) {
	routes.Handle(http.MethodPost, "/rooms/{id}/ticket", authhttp.RequireAccess(access, handler.log, handler.ticket))
	routes.Handle(http.MethodGet, "/ws", http.HandlerFunc(handler.connect))
}

func (h *LiveHandler) ticket(w http.ResponseWriter, r *http.Request, userID string) {
	ticket, expiry, err := h.live.IssueTicket(r.Context(), userID, r.PathValue("id"))
	if err != nil {
		response.WriteError(w, r, h.log, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(struct {
		Ticket    string    `json:"ticket"`
		ExpiresAt time.Time `json:"expiresAt"`
	}{ticket, expiry})
}

func (h *LiveHandler) connect(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	room, userID, err := h.live.RedeemTicket(r.Context(), r.URL.Query().Get("ticket"))
	if err != nil {
		response.WriteError(w, r, h.log, err)
		return
	}
	socket, err := h.sockets.Accept(w, r)
	if err != nil {
		return
	}
	defer socket.Close()
	peer, err := h.live.Attach(room, userID)
	if err != nil {
		return
	}
	defer peer.Close()
	ctx, cancel := context.WithDeadline(context.WithoutCancel(r.Context()), room.ExpiresAt)
	defer cancel()

	written := make(chan struct{})
	go func() {
		defer close(written)
		defer cancel()
		writeStates(ctx, socket, peer.Updates())
	}()
	readEvents(ctx, socket, room.ID, peer)
	cancel()
	<-written
}

func readEvents(ctx context.Context, socket websocket.Socket, roomID string, peer domain.LiveSession) {
	window := time.Now()
	count := 0
	for {
		body, err := socket.Read(ctx)
		if err != nil {
			return
		}
		if now := time.Now(); now.Sub(window) >= time.Second {
			window, count = now, 0
		}
		count++
		if count > 20 {
			return
		}
		var event struct {
			Version  int             `json:"v"`
			Type     string          `json:"type"`
			BattleID string          `json:"battleId"`
			ID       string          `json:"id"`
			Seq      uint64          `json:"seq"`
			Payload  json.RawMessage `json:"payload"`
		}
		if err := json.Unmarshal(body, &event); err != nil || event.Version != 1 || event.BattleID != roomID {
			return
		}
		switch event.Type {
		case "battle.ready":
			peer.Ready()
		case "battle.leave":
			return
		default:
			if err := peer.Handle(domain.Action{Type: event.Type, ID: event.ID, Sequence: event.Seq, Payload: event.Payload}); err != nil {
				return
			}
		}
	}
}

func writeStates(ctx context.Context, socket websocket.Socket, states <-chan domain.RoomState) {
	ping := time.NewTicker(10 * time.Second)
	defer ping.Stop()
	for {
		var err error
		select {
		case <-ctx.Done():
			return
		case state, ok := <-states:
			if !ok {
				return
			}
			err = writeState(ctx, socket, state)
		case <-ping.C:
			pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err = socket.Ping(pingCtx)
			cancel()
		}
		if err != nil {
			return
		}
	}
}

type playerState struct {
	player domain.PlayerState
}

func (p playerState) MarshalJSON() ([]byte, error) {
	fields := make(map[string]json.RawMessage)
	if p.player.Data != nil {
		body, err := json.Marshal(p.player.Data)
		if err != nil {
			return nil, fmt.Errorf("encode player data: %w", err)
		}
		if err := json.Unmarshal(body, &fields); err != nil {
			return nil, fmt.Errorf("decode player fields: %w", err)
		}
		if fields == nil {
			fields = make(map[string]json.RawMessage)
		}
	}
	// Поля участника задаёт общий слой, игровые данные не могут изменить его личность или готовность.
	userID, err := json.Marshal(p.player.UserID)
	if err != nil {
		return nil, fmt.Errorf("encode player ID: %w", err)
	}
	fields["userId"] = userID
	fields["connected"] = json.RawMessage(strconv.FormatBool(p.player.Connected))
	fields["ready"] = json.RawMessage(strconv.FormatBool(p.player.Ready))
	body, err := json.Marshal(fields)
	if err != nil {
		return nil, fmt.Errorf("encode player state: %w", err)
	}
	return body, nil
}

func writeState(ctx context.Context, socket websocket.Socket, state domain.RoomState) error {
	if state.Result != nil {
		return writeEvent(ctx, socket, state, "battle.finished", state.Result)
	}
	payload := struct {
		Phase    domain.RoomPhase `json:"phase"`
		StartsAt *time.Time       `json:"startsAt,omitempty"`
		Players  []playerState    `json:"players"`
	}{Phase: state.Phase, StartsAt: state.StartsAt}
	for _, player := range state.Players {
		payload.Players = append(payload.Players, playerState{player: player})
	}
	return writeEvent(ctx, socket, state, "battle.state", payload)
}

func writeEvent(ctx context.Context, socket websocket.Socket, state domain.RoomState, kind string, payload any) error {
	event := struct {
		Version    int       `json:"v"`
		Type       string    `json:"type"`
		BattleID   string    `json:"battleId"`
		ServerSeq  uint64    `json:"serverSeq"`
		ServerTime time.Time `json:"serverTime"`
		Payload    any       `json:"payload"`
	}{
		Version: 1, Type: kind, BattleID: state.RoomID, ServerSeq: state.Sequence, ServerTime: state.ServerTime, Payload: payload,
	}
	body, err := json.Marshal(event)
	if err != nil {
		return err
	}
	writeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return socket.Write(writeCtx, body)
}
