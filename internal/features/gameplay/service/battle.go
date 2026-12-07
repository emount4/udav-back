package service

import (
	"context"
	"crypto/sha256"
	"maps"
	"slices"
	"time"

	"github.com/emount4/udav-back/internal/features/gameplay/domain"
	"github.com/google/uuid"
)

const reconnectGrace = 10 * time.Second
const maxActionsPerPlayer = 4096

type playerInput struct {
	latest  uint64
	actions map[uuid.UUID]recordedAction
}

type recordedAction struct {
	receipt     actionReceipt
	kind        string
	payloadHash [sha256.Size]byte
}

type actionReceipt struct {
	ID       string `json:"actionId"`
	Sequence uint64 `json:"seq"`
	Code     string `json:"code,omitempty"`
}

func newLobby(room domain.Room, definition domain.Definition, modern bool) *lobby {
	l := &lobby{peers: make(map[string]*subscription), capacity: room.Capacity, mode: room.Mode, expiresAt: room.ExpiresAt, definition: definition, modern: modern}
	if modern {
		l.inputs = make(map[string]*playerInput)
		l.absent = make(map[string]time.Time)
	}
	return l
}

func (p *subscription) stop() {
	select {
	case <-p.done:
	default:
		close(p.done)
		close(p.states)
	}
}

func (p *subscription) enqueue(state domain.RoomState, critical bool) {
	// Оставляем часть очереди для сигналов раундов, подтверждений и финала.
	if !critical && len(p.states) >= cap(p.states)/2 {
		return
	}
	select {
	case <-p.done:
		return
	default:
	}
	select {
	case p.states <- state:
	default:
		p.stop()
	}
}

func (s *LiveRooms) Snapshot(ctx context.Context, userID, id string) (domain.Room, domain.RoomState, error) {
	room, err := s.rooms.Get(ctx, userID, id)
	if err != nil {
		return room, domain.RoomState{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	l := s.lobbies[room.ID]
	if l == nil {
		l = &lobby{
			modern:     true,
			capacity:   room.Capacity,
			mode:       room.Mode,
			definition: domain.Definition{ID: room.Game, RulesVersion: room.RulesVersion},
		}
	}
	if room.Result != nil {
		// База авторитетна для завершённого матча даже после удаления live-комнаты.
		if l.result == nil {
			l = &lobby{modern: true, definition: l.definition}
			l.loadResult(room)
		}
	} else {
		if len(room.PlayerIDs) >= len(l.players) {
			l.profiles = room.PlayerProfiles
		}
		now = s.drainCommands(l)
		s.expireGrace(id, l, now)
		s.refreshRound(id, l, now)
	}
	state := l.snapshot(id, now)
	for _, player := range room.PlayerIDs {
		if !slices.ContainsFunc(state.Players, func(p domain.PlayerState) bool { return p.UserID == player }) {
			state.Players = append(state.Players, domain.PlayerState{UserID: player, Profile: room.PlayerProfiles[player]})
		}
	}
	state.LastAcceptedClientSeq = l.lastAccepted(userID)
	return room, state, nil
}

func (l *lobby) lastAccepted(user string) uint64 {
	if input := l.inputs[user]; input != nil {
		return input.latest
	}
	return 0
}

func (s *LiveRooms) handleCommand(p *subscription, l *lobby, action domain.Action, now time.Time) {
	s.expireGrace(p.roomID, l, now)
	if action.Type == "battle.resume" {
		s.refreshRound(p.roomID, l, now)
		l.sequence++
		state := l.snapshot(p.roomID, now)
		state.LastAcceptedClientSeq = l.lastAccepted(p.userID)
		p.enqueue(state, true)
		return
	}
	receipt := actionReceipt{ID: action.ID, Sequence: action.Sequence}
	id, err := uuid.Parse(action.ID)
	hash := sha256.Sum256(action.Payload)
	input := l.inputs[p.userID]
	if input == nil {
		input = &playerInput{actions: make(map[uuid.UUID]recordedAction)}
		l.inputs[p.userID] = input
	}
	switch {
	case err != nil || id == uuid.Nil || action.Sequence == 0:
		receipt.Code = "INVALID_ACTION"
	case input.actions[id].receipt.ID != "":
		previous := input.actions[id]
		if previous.receipt.Sequence == action.Sequence && previous.kind == action.Type && previous.payloadHash == hash {
			receipt = previous.receipt
		} else {
			receipt.Code = "ACTION_ID_CONFLICT"
		}
	case action.Sequence <= input.latest:
		receipt.Code = "STALE_ACTION"
	case len(input.actions) >= maxActionsPerPlayer:
		receipt.Code = "ACTION_LIMIT"
	default:
		receipt.Code = s.applyCommand(p, l, action, now, input)
		input.actions[id] = recordedAction{receipt: receipt, kind: action.Type, payloadHash: hash}
	}
	kind := "battle.ack"
	if receipt.Code != "" {
		kind = "battle.action_rejected"
	}
	l.emit(p.roomID, now, kind, receipt, p)
}

func (s *LiveRooms) refreshRound(id string, l *lobby, now time.Time) {
	if _, roundGame := l.game.(domain.ActionDriven); roundGame && l.startsAt != nil && !now.Before(*l.startsAt) && l.update.Result == nil {
		s.tick(id, l, now)
	}
}

func (s *LiveRooms) applyCommand(p *subscription, l *lobby, action domain.Action, now time.Time, input *playerInput) string {
	if l.update.Result != nil {
		return "BATTLE_FINISHED"
	}
	if l.eliminated(p.userID) {
		return "INVALID_PHASE"
	}
	switch action.Type {
	case "battle.ready":
		if l.startsAt != nil {
			return "INVALID_PHASE"
		}
		if code := s.ready(p, l, now); code != "" {
			return code
		}
		input.latest = action.Sequence
	case "battle.leave":
		input.latest = action.Sequence
		if l.startsAt != nil && !now.Before(*l.startsAt) {
			s.forfeit(p.roomID, l, p.userID, now, "player_left")
		} else {
			l.update = l.game.Cancel()
			s.finish(p.roomID, l, now, "player_left")
		}
	default:
		if l.startsAt == nil || now.Before(*l.startsAt) {
			return "INVALID_PHASE"
		}
		if !l.active {
			s.tick(p.roomID, l, *l.startsAt)
		}
		err := l.game.Handle(p.userID, action, now.Sub(*l.startsAt))
		if err == nil {
			input.latest = action.Sequence
		}
		if _, immediate := l.game.(domain.ActionDriven); immediate || l.update.NextUpdate == 0 {
			s.tick(p.roomID, l, now)
		}
		if err != nil {
			return "INVALID_ACTION"
		}
	}
	return ""
}

func (l *lobby) emit(id string, now time.Time, kind string, payload any, to *subscription) {
	l.sequence++
	state := domain.RoomState{RoomID: id, Sequence: l.sequence, ServerTime: now.UTC(), EventType: kind, EventPayload: payload}
	if to != nil {
		to.enqueue(state, true)
		return
	}
	for _, peer := range l.peers {
		peer.enqueue(state, true)
	}
}

func (l *lobby) publishGameEvents(id string, now time.Time) {
	if !l.modern {
		return
	}
	for _, event := range l.update.Events {
		payload := maps.Clone(event.Payload)
		for field, elapsed := range event.Times {
			payload[field] = l.startsAt.Add(elapsed).UTC()
		}
		l.emit(id, now, event.Type, payload, nil)
	}
}

func (l *lobby) finalResult(id string, now time.Time, reason string) domain.BattleResult {
	if l.graceTimer != nil {
		l.graceTimer.Stop()
		l.graceTimer = nil
	}
	outcome, ok := l.update.Result.(domain.Outcome)
	if !ok {
		outcome = domain.Outcome{Outcome: "canceled"}
	}
	result := domain.BattleResult{
		Outcome: outcome, ResultID: id, Game: l.definition.ID, Mode: l.mode, RulesVersion: l.definition.RulesVersion,
		FinishReason: reason, FinishedAt: now.UTC(), Players: make([]domain.BattleScore, 0, len(l.players)),
		Shake: l.update.Shake,
	}
	for _, user := range l.players {
		result.Players = append(result.Players, domain.BattleScore{UserID: user, Score: l.update.Scores[user]})
	}
	return result
}
