package websocket

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/coder/websocket"
	core "github.com/emount4/udav-back/internal/core/websocket"
)

type Upgrader struct {
	origins []string
}

func NewUpgrader(origins string) *Upgrader {
	u := &Upgrader{}
	for _, origin := range strings.Split(origins, ",") {
		origin = strings.TrimSpace(origin)
		if origin != "" && !strings.ContainsAny(origin, "*?[") {
			u.origins = append(u.origins, origin)
		}
	}
	return u
}

func (u *Upgrader) Accept(w http.ResponseWriter, r *http.Request) (core.Socket, error) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: u.origins})
	if err != nil {
		return nil, fmt.Errorf("accept websocket: %w", err)
	}
	conn.SetReadLimit(16 * 1024)
	return &socket{conn: conn}, nil
}

type socket struct {
	conn *websocket.Conn
}

func (s *socket) Read(ctx context.Context) ([]byte, error) {
	kind, body, err := s.conn.Read(ctx)
	if err != nil {
		return nil, fmt.Errorf("read websocket message: %w", err)
	}
	if kind != websocket.MessageText {
		return nil, errors.New("websocket message must be text")
	}
	return body, nil
}

func (s *socket) Write(ctx context.Context, body []byte) error {
	return s.conn.Write(ctx, websocket.MessageText, body)
}

func (s *socket) Ping(ctx context.Context) error {
	return s.conn.Ping(ctx)
}

func (s *socket) Close() error {
	return s.conn.CloseNow()
}
