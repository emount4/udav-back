package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/emount4/udav-back/internal/app/http/request"
	"github.com/emount4/udav-back/internal/app/http/response"
	"github.com/emount4/udav-back/internal/app/http/router"
	"github.com/emount4/udav-back/internal/core/apperror"
	"github.com/emount4/udav-back/internal/core/logger"
	"github.com/emount4/udav-back/internal/core/websocket"
	auth "github.com/emount4/udav-back/internal/features/auth/domain"
	authhttp "github.com/emount4/udav-back/internal/features/auth/httpapi"
	"github.com/emount4/udav-back/internal/features/gameplay/domain"
	realtime "github.com/emount4/udav-back/internal/features/realtime/domain"
)

type AccountRealtime interface {
	IssueTicket(auth.SessionIdentity) (string, time.Time, error)
	RedeemTicket(context.Context, string) (auth.SessionIdentity, error)
	Connect(auth.SessionIdentity) (realtime.Connection, error)
	VerifySession(context.Context, auth.SessionIdentity) error
}

type AccountBattles interface {
	ActiveBattle(context.Context, string) (string, error)
	Subscribe(context.Context, string, string) (domain.BattleSubscription, error)
}

type RealtimeHandler struct {
	accounts AccountRealtime
	battles  AccountBattles
	sockets  websocket.Upgrader
	origins  request.Origins
	log      logger.Logger
}

func NewRealtimeHandler(accounts AccountRealtime, battles AccountBattles, sockets websocket.Upgrader, origins []string, log logger.Logger) *RealtimeHandler {
	return &RealtimeHandler{accounts: accounts, battles: battles, sockets: sockets, origins: request.AllowedOrigins(origins), log: log}
}

func RegisterRealtimeRoutes(routes router.Registrar, h *RealtimeHandler, access authhttp.IdentityVerifier) {
	routes.Handle(http.MethodPost, "/realtime-ticket", authhttp.RequireIdentity(access, h.log, h.ticket))
	routes.Handle(http.MethodGet, "/realtime", http.HandlerFunc(h.connect))
}

var errRealtimeOrigin = apperror.New(apperror.Forbidden, "INVALID_REALTIME_ORIGIN", "Канал аккаунта недоступен для этого Origin")

func (h *RealtimeHandler) ticket(w http.ResponseWriter, r *http.Request, identity auth.SessionIdentity) {
	raw, expires, err := h.accounts.IssueTicket(identity)
	if err != nil {
		response.WriteError(w, r, h.log, err)
		return
	}
	writeTicketResponse(w, raw, response.UTCMillis(expires))
}

func (h *RealtimeHandler) connect(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if len(r.Header.Values("Origin")) != 0 && !h.origins.Allows(r) {
		response.WriteError(w, r, h.log, errRealtimeOrigin)
		return
	}
	identity, err := h.accounts.RedeemTicket(r.Context(), r.URL.Query().Get("ticket"))
	if err != nil {
		response.WriteError(w, r, h.log, err)
		return
	}
	socket, err := h.sockets.Accept(w, r)
	if err != nil {
		return
	}
	defer socket.Close()
	ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
	defer cancel()
	account, err := h.accounts.Connect(identity)
	if err != nil {
		_ = h.writeRealtimeError(ctx, socket, "", err)
		return
	}
	defer account.Close()

	var target atomic.Pointer[realtimeCommandTarget]
	frames := make(chan realtimeControl)
	go func() { defer cancel(); readRealtimeFrames(ctx, socket, account, &target, frames) }()
	go func() { defer cancel(); h.heartbeat(ctx, socket, account, identity) }()
	h.serveAccount(ctx, socket, account, identity, &target, frames)
}

type realtimeControl struct {
	event clientEvent
	done  chan struct{}
}

type realtimeCommandTarget struct {
	id      string
	peer    domain.LiveSession
	expires time.Time
}

func (t *realtimeCommandTarget) accepts(event clientEvent, now time.Time) bool {
	if t == nil || t.id != event.BattleID || !now.Before(t.expires) {
		return false
	}
	select {
	case <-t.peer.Done():
		return false
	default:
		return true
	}
}

func readRealtimeFrames(ctx context.Context, socket websocket.Socket, account realtime.Connection, target *atomic.Pointer[realtimeCommandTarget], frames chan<- realtimeControl) {
	window := time.Now()
	count := 0
	for {
		body, err := socket.Read(ctx)
		if err != nil {
			return
		}
		now := time.Now()
		if now.Sub(window) >= time.Second {
			window, count = now, 0
		}
		count++
		var event clientEvent
		if count > 20 || json.Unmarshal(body, &event) != nil || event.Version != 1 || !account.Alive() {
			return
		}
		// Команды текущего матча поступают напрямую, даже если запись в сокет задержалась.
		if battle := target.Load(); battle.accepts(event, now) {
			if battle.peer.Handle(event.action()) != nil {
				return
			}
			continue
		}
		control := realtimeControl{event: event, done: make(chan struct{})}
		select {
		case frames <- control:
		case <-ctx.Done():
			return
		}
		select {
		case <-control.done:
		case <-ctx.Done():
			return
		}
	}
}

func (h *RealtimeHandler) heartbeat(ctx context.Context, socket websocket.Socket, account realtime.Connection, identity auth.SessionIdentity) {
	beat := time.NewTicker(realtime.HeartbeatInterval)
	defer beat.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-account.Done():
			return
		case <-beat.C:
			if !account.Alive() {
				return
			}
			check, cancel := context.WithTimeout(ctx, 2*time.Second)
			err := h.accounts.VerifySession(check, identity)
			cancel()
			if err != nil {
				return
			}
			ping, cancel := context.WithTimeout(ctx, 5*time.Second)
			err = socket.Ping(ping)
			cancel()
			if err == nil {
				account.Pong()
			} else if !errors.Is(err, context.DeadlineExceeded) {
				return
			}
		}
	}
}

func (h *RealtimeHandler) serveAccount(ctx context.Context, socket websocket.Socket, account realtime.Connection, identity auth.SessionIdentity, target *atomic.Pointer[realtimeCommandTarget], frames <-chan realtimeControl) {
	selected := realtimeBattle{target: target}
	defer selected.close()
	select {
	case <-ctx.Done():
		return
	case first, ok := <-account.Events():
		if !ok || writeAccountEvent(ctx, socket, first) != nil {
			return
		}
	}
	query, cancel := context.WithTimeout(ctx, 2*time.Second)
	active, err := h.battles.ActiveBattle(query, identity.UserID)
	cancel()
	if err != nil {
		if h.writeRealtimeError(ctx, socket, "", err) != nil {
			return
		}
	}
	if active != "" && h.resume(ctx, socket, identity.UserID, active, &selected) != nil {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-account.Done():
			return
		case event, ok := <-account.Events():
			if !ok || writeAccountEvent(ctx, socket, event) != nil {
				return
			}
		case state, ok := <-selected.states:
			if !ok {
				selected.close()
				continue
			}
			if writeState(ctx, socket, state) != nil {
				return
			}
		case <-selected.done:
			selected.close()
		case <-selected.expired:
			selected.close()
		case frame := <-frames:
			if ctx.Err() != nil || !account.Alive() || h.handleRealtimeFrame(ctx, socket, identity, frame.event, &selected) != nil {
				return
			}
			close(frame.done)
		}
	}
}

func (h *RealtimeHandler) handleRealtimeFrame(ctx context.Context, socket websocket.Socket, identity auth.SessionIdentity, frame clientEvent, selected *realtimeBattle) error {
	select {
	case <-selected.done:
		selected.close()
	case <-selected.expired:
		selected.close()
	default:
	}
	if frame.Type == "battle.resume" && (selected.peer == nil || frame.BattleID != selected.id) {
		verify, cancel := context.WithTimeout(ctx, 2*time.Second)
		err := h.accounts.VerifySession(verify, identity)
		cancel()
		if err != nil {
			return err
		}
		return h.resume(ctx, socket, identity.UserID, frame.BattleID, selected)
	}
	if selected.peer == nil || frame.BattleID != selected.id {
		return writeAccountError(ctx, socket, "BATTLE_SUBSCRIPTION_REQUIRED", frame.BattleID)
	}
	return selected.peer.Handle(frame.action())
}

func (h *RealtimeHandler) resume(ctx context.Context, socket websocket.Socket, userID, id string, selected *realtimeBattle) error {
	query, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	sub, err := h.battles.Subscribe(query, userID, id)
	if err != nil {
		return h.writeRealtimeError(ctx, socket, id, err)
	}
	if sub.Final != nil {
		return writeState(ctx, socket, *sub.Final)
	}
	selected.close()
	selected.id, selected.peer = id, sub.Peer
	selected.states, selected.done = sub.Peer.Updates(), sub.Peer.Done()
	selected.timer = time.NewTimer(time.Until(sub.EndsAt))
	selected.expired = selected.timer.C
	selected.target.Store(&realtimeCommandTarget{id: id, peer: sub.Peer, expires: sub.EndsAt})
	return nil
}

type realtimeBattle struct {
	target  *atomic.Pointer[realtimeCommandTarget]
	id      string
	peer    domain.LiveSession
	states  <-chan domain.RoomState
	done    <-chan struct{}
	timer   *time.Timer
	expired <-chan time.Time
}

func (b *realtimeBattle) close() {
	b.target.Store(nil)
	if b.peer != nil {
		b.peer.Close()
	}
	if b.timer != nil {
		b.timer.Stop()
	}
	*b = realtimeBattle{target: b.target}
}

func (h *RealtimeHandler) writeRealtimeError(ctx context.Context, socket websocket.Socket, id string, err error) error {
	code := "INTERNAL_ERROR"
	var known *apperror.Error
	if errors.As(err, &known) {
		code = known.Code()
	} else {
		h.log.Error(ctx, "realtime battle subscription failed", logger.Field{Key: "error", Value: err})
	}
	return writeAccountError(ctx, socket, code, id)
}

func writeAccountError(ctx context.Context, socket websocket.Socket, code, id string) error {
	return writeAccountEvent(ctx, socket, realtime.NewEvent("realtime.error", time.Now(), struct {
		Code           string `json:"code"`
		TargetBattleID string `json:"targetBattleId,omitempty"`
	}{code, id}))
}

func writeAccountEvent(ctx context.Context, socket websocket.Socket, event realtime.Event) error {
	body, err := json.Marshal(struct {
		Version    int    `json:"v"`
		Type       string `json:"type"`
		EventID    string `json:"eventId"`
		ServerTime string `json:"serverTime"`
		Payload    any    `json:"payload"`
	}{1, event.Type, event.ID, response.UTCMillis(event.Time), event.Payload})
	if err != nil {
		return err
	}
	write, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return socket.Write(write, body)
}
