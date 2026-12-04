package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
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
	h.writeTicket(w, r, userID, false)
}

func (h *LiveHandler) battleTicket(w http.ResponseWriter, r *http.Request, userID string) {
	h.writeTicket(w, r, userID, true)
}

func (h *LiveHandler) writeTicket(w http.ResponseWriter, r *http.Request, userID string, modern bool) {
	ticket, expiry, err := h.live.IssueTicket(r.Context(), userID, r.PathValue("id"))
	if err != nil {
		response.WriteError(w, r, h.log, err)
		return
	}
	expiresAt := expiry.Format(time.RFC3339Nano)
	if modern {
		expiresAt = response.UTCMillis(expiry)
	}
	writeTicketResponse(w, ticket, expiresAt)
}

func writeTicketResponse(w http.ResponseWriter, ticket, expiresAt string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(struct {
		Ticket    string `json:"ticket"`
		ExpiresAt string `json:"expiresAt"`
	}{ticket, expiresAt})
}

type clientEvent struct {
	Version  int             `json:"v"`
	Type     string          `json:"type"`
	BattleID string          `json:"battleId"`
	ID       string          `json:"id"`
	Seq      uint64          `json:"seq"`
	Payload  json.RawMessage `json:"payload"`
}

func (e clientEvent) action() domain.Action {
	return domain.Action{Type: e.Type, ID: e.ID, Sequence: e.Seq, Payload: e.Payload}
}

func (h *LiveHandler) connect(w http.ResponseWriter, r *http.Request) {
	h.serveSocket(w, r, false)
}

func (h *LiveHandler) connectBattle(w http.ResponseWriter, r *http.Request) {
	h.serveSocket(w, r, true)
}

func (h *LiveHandler) serveSocket(w http.ResponseWriter, r *http.Request, modern bool) {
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
		writeStates(ctx, socket, peer.Updates(), peer.Done())
	}()
	readEvents(ctx, socket, room.ID, peer, modern)
	cancel()
	<-written
}

func readEvents(ctx context.Context, socket websocket.Socket, roomID string, peer domain.LiveSession, modern bool) {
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
		var event clientEvent
		if err := json.Unmarshal(body, &event); err != nil || event.Version != 1 || event.BattleID != roomID {
			return
		}
		action := event.action()
		if modern {
			if err := peer.Handle(action); err != nil {
				return
			}
			continue
		}
		switch event.Type {
		case "battle.ready":
			peer.Ready()
		case "battle.leave":
			return
		default:
			if err := peer.Handle(action); err != nil {
				return
			}
		}
	}
}

func writeStates(ctx context.Context, socket websocket.Socket, states <-chan domain.RoomState, done <-chan struct{}) {
	ping := time.NewTicker(10 * time.Second)
	defer ping.Stop()
	for {
		var err error
		select {
		case <-ctx.Done():
			return
		case <-done:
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
	if p.player.Eliminated {
		fields["eliminated"] = json.RawMessage("true")
	}
	if p.player.Profile.Name != "" {
		profile, err := json.Marshal(p.player.Profile)
		if err != nil {
			return nil, fmt.Errorf("encode player profile: %w", err)
		}
		if err := json.Unmarshal(profile, &fields); err != nil {
			return nil, fmt.Errorf("merge player profile: %w", err)
		}
	}
	body, err := json.Marshal(fields)
	if err != nil {
		return nil, fmt.Errorf("encode player state: %w", err)
	}
	return body, nil
}

func writeState(ctx context.Context, socket websocket.Socket, state domain.RoomState) error {
	if state.EventType != "" {
		if state.EventType == "battle.memory.flash" {
			if payload, ok := state.EventPayload.(map[string]any); ok {
				if hideAt, ok := payload["hideAt"].(time.Time); ok && !time.Now().Before(hideAt) {
					return nil
				}
			}
		}
		payload := state.EventPayload
		if fields, ok := payload.(map[string]any); ok {
			formatted := maps.Clone(fields)
			for key, field := range fields {
				if at, ok := field.(time.Time); ok {
					formatted[key] = response.UTCMillis(at)
				}
			}
			payload = formatted
		}
		return writeEvent(ctx, socket, state, state.EventType, payload)
	}
	if state.Result != nil {
		return writeEvent(ctx, socket, state, "battle.finished", formatBattleResult(state.Result))
	}
	if state.Game != "" {
		return writeEvent(ctx, socket, state, "battle.state", newBattleSnapshot(state, time.Now()))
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
	serverTime := state.ServerTime.Format(time.RFC3339Nano)
	if state.Game != "" || state.EventType != "" {
		serverTime = response.UTCMillis(state.ServerTime)
	}
	event := struct {
		Version    int    `json:"v"`
		Type       string `json:"type"`
		BattleID   string `json:"battleId"`
		ServerSeq  uint64 `json:"serverSeq"`
		ServerTime string `json:"serverTime"`
		Payload    any    `json:"payload"`
	}{
		Version: 1, Type: kind, BattleID: state.RoomID, ServerSeq: state.Sequence, ServerTime: serverTime, Payload: payload,
	}
	body, err := json.Marshal(event)
	if err != nil {
		return err
	}
	writeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return socket.Write(writeCtx, body)
}
