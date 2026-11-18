package httpapi

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/emount4/udav-back/internal/features/gameplay/domain"
)

type recordingSocket struct{ body []byte }

func (*recordingSocket) Read(context.Context) ([]byte, error) { return nil, nil }
func (s *recordingSocket) Write(_ context.Context, body []byte) error {
	s.body = append([]byte(nil), body...)
	return nil
}
func (*recordingSocket) Ping(context.Context) error { return nil }
func (*recordingSocket) Close() error               { return nil }

func TestWriteStatePreservesPlayerFields(t *testing.T) {
	socket := &recordingSocket{}
	state := domain.RoomState{
		RoomID: "room", Phase: domain.PhaseActive, Sequence: 7, ServerTime: time.Now(),
		Players: []domain.PlayerState{{
			UserID: "host", Connected: true, Ready: true,
			Data: json.RawMessage(`{"progress":42,"userId":"forged","ready":false,"points":9007199254740993}`),
		}},
	}
	if err := writeState(t.Context(), socket, state); err != nil {
		t.Fatal(err)
	}
	var event struct {
		Type    string `json:"type"`
		Payload struct {
			Players []struct {
				UserID   string  `json:"userId"`
				Ready    bool    `json:"ready"`
				Progress float64 `json:"progress"`
				Points   int64   `json:"points"`
			} `json:"players"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(socket.body, &event); err != nil {
		t.Fatal(err)
	}
	if event.Type != "battle.state" || len(event.Payload.Players) != 1 {
		t.Fatalf("unexpected event: %s", socket.body)
	}
	player := event.Payload.Players[0]
	if player.UserID != "host" || !player.Ready || player.Progress != 42 || player.Points != 9007199254740993 {
		t.Fatalf("player fields changed: %+v", player)
	}
}

func TestWriteStatePassesModuleResult(t *testing.T) {
	socket := &recordingSocket{}
	state := domain.RoomState{RoomID: "room", Result: json.RawMessage(`{"outcome":"win","winnerId":"host"}`)}
	if err := writeState(t.Context(), socket, state); err != nil {
		t.Fatal(err)
	}
	var event struct {
		Type    string          `json:"type"`
		Payload json.RawMessage `json:"payload"`
	}
	if err := json.Unmarshal(socket.body, &event); err != nil {
		t.Fatal(err)
	}
	if event.Type != "battle.finished" || string(event.Payload) != string(state.Result.(json.RawMessage)) {
		t.Fatalf("unexpected result: %s", socket.body)
	}
}
