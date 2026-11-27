package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/emount4/udav-back/internal/app/http/router"
	"github.com/emount4/udav-back/internal/app/http/testsupport"
	"github.com/emount4/udav-back/internal/features/gameplay/domain"
	"github.com/emount4/udav-back/internal/features/gameplay/service"
)

func TestBattleRoutesCoexistWithDemo(t *testing.T) {
	log := testsupport.Logger{}
	routes := router.New(log)
	live := service.NewBattleRooms(nil, nil)
	defer live.Close()
	RegisterBattleRoutes(routes.Group("/v1"), NewBattleHandler(nil, nil, live, nil, log), nil)
	demo := routes.Group("/v1/demo")
	RegisterRoutes(demo, NewRoomHandler(nil, log), nil)
	RegisterLiveRoutes(demo, NewLiveHandler(live, nil, log), nil)
	for _, test := range []struct{ method, path, code string }{
		{"POST", "/v1/battle-codes", "INVALID_ACCESS_TOKEN"},
		{"POST", "/v1/battle-codes/join", "INVALID_ACCESS_TOKEN"},
		{"GET", "/v1/battles/room", "INVALID_ACCESS_TOKEN"},
		{"POST", "/v1/battles/room/ticket", "INVALID_ACCESS_TOKEN"},
		{"GET", "/v1/battles/ws", "INVALID_BATTLE_TICKET"},
		{"POST", "/v1/demo/rooms", "INVALID_ACCESS_TOKEN"},
		{"GET", "/v1/demo/ws", "INVALID_BATTLE_TICKET"},
	} {
		w := httptest.NewRecorder()
		routes.ServeHTTP(w, httptest.NewRequest(test.method, test.path, nil))
		var body struct{ Error struct{ Code string } }
		err := json.Unmarshal(w.Body.Bytes(), &body)
		if err != nil || w.Code != http.StatusUnauthorized || body.Error.Code != test.code {
			t.Fatalf("%s %s: status %d, body %s", test.method, test.path, w.Code, w.Body)
		}
	}
}

func TestBattleSnapshotOmitsFlashOutsideVisibleWindow(t *testing.T) {
	start := time.Now()
	state := domain.RoomState{
		RoomID: "room", Game: "memory", RulesVersion: 1, Phase: domain.PhaseActive, StartsAt: &start,
		LastAcceptedClientSeq: 2,
		Round: &domain.RoundState{
			Number: 1, Phase: "watch", Length: 3, EndsAt: 2450 * time.Millisecond,
			Flash: &domain.Flash{Round: 1, Index: 0, Value: 4, ShowAt: 500 * time.Millisecond, HideAt: 960 * time.Millisecond},
		},
	}
	for _, test := range []struct {
		elapsed time.Duration
		visible bool
	}{{499 * time.Millisecond, false}, {500 * time.Millisecond, true}, {960 * time.Millisecond, false}} {
		snapshot := newBattleSnapshot(state, start.Add(test.elapsed))
		if (snapshot.Flash != nil) != test.visible || snapshot.LastAcceptedClientSeq != 2 {
			t.Fatalf("elapsed %s: %+v", test.elapsed, snapshot)
		}
	}
}

func TestModernBattleRoundEventKeepsEnvelope(t *testing.T) {
	socket := &recordingSocket{}
	at := time.Date(2026, 11, 27, 15, 0, 0, 123456789, time.FixedZone("MSK", 3*60*60))
	state := domain.RoomState{
		RoomID: "room", Sequence: 9, ServerTime: at, EventType: "battle.reaction.signal",
		EventPayload: map[string]any{"round": 1, "signalAt": at},
	}
	if err := writeState(t.Context(), socket, state); err != nil {
		t.Fatal(err)
	}
	var event struct {
		Type     string `json:"type"`
		BattleID string `json:"battleId"`
		Seq      uint64 `json:"serverSeq"`
		Payload  struct {
			Round int `json:"round"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(socket.body, &event); err != nil {
		t.Fatal(err)
	}
	if event.Type != "battle.reaction.signal" || event.BattleID != "room" || event.Seq != 9 || event.Payload.Round != 1 {
		t.Fatalf("invalid envelope: %s", socket.body)
	}
	if strings.Count(string(socket.body), `"2026-11-27T12:00:00.123Z"`) != 2 {
		t.Fatalf("expected UTC milliseconds on the envelope and signal: %s", socket.body)
	}
	state = domain.RoomState{
		RoomID: "room", Game: "shake", ServerTime: at,
		Result: domain.BattleResult{Outcome: domain.Outcome{Outcome: "draw"}, ResultID: "room", FinishedAt: at},
	}
	if err := writeState(t.Context(), socket, state); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(socket.body), `"finishedAt":"2026-11-27T12:00:00.123Z"`) ||
		!strings.Contains(string(socket.body), `"outcome":"draw"`) {
		t.Fatalf("expected formatted finish and preserved outcome: %s", socket.body)
	}
}
