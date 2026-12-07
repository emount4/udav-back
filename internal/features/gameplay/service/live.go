package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/emount4/udav-back/internal/core/apperror"
	"github.com/emount4/udav-back/internal/core/logger"
	"github.com/emount4/udav-back/internal/features/gameplay/domain"
)

const ticketTTL = 30 * time.Second
const maxTickets = 2048
const countdown = 3 * time.Second

var (
	errTicketInvalid    = apperror.New(apperror.Unauthenticated, "INVALID_BATTLE_TICKET", "Нужен действующий билет на подключение")
	errLiveUnavailable  = apperror.New(apperror.Unavailable, "BATTLE_LIVE_UNAVAILABLE", "Сейчас нельзя подключиться к батлу")
	errAlreadyConnected = apperror.New(apperror.Conflict, "PLAYER_ALREADY_CONNECTED", "Игрок уже подключён к батлу")
)

type roomReader interface {
	Get(context.Context, string, string) (domain.Room, error)
}

type LiveRooms struct {
	rooms      roomReader
	module     domain.Module
	games      moduleFinder
	mu         sync.Mutex
	tickets    map[[sha256.Size]byte]connectionTicket
	lobbies    map[string]*lobby
	closed     bool
	matches    domain.MatchStore
	log        logger.Logger
	outboxWake chan struct{}
	outboxDone chan struct{}
	stopOutbox context.CancelFunc
}

type connectionTicket struct {
	roomID, userID string
	expiresAt      time.Time
}

type lobby struct {
	inbox                 commandInbox
	players               []string
	profiles              map[string]domain.PlayerProfile
	capacity              int
	mode                  string
	peers                 map[string]*subscription
	sequence              uint64
	startsAt              *time.Time
	expiresAt             time.Time
	timer                 *time.Timer
	game                  domain.Game
	definition            domain.Definition
	modern                bool
	update                domain.Update
	result                *domain.BattleResult
	pendingResult         *domain.BattleResult
	finalSent             bool
	releasePending        bool
	inputs                map[string]*playerInput
	absent                map[string]time.Time
	lastEliminationReason string
	graceTimer            *time.Timer
	active                bool
	lastSent              time.Time
}

type subscription struct {
	live           *LiveRooms
	lobby          *lobby
	roomID, userID string
	states         chan domain.RoomState
	done           chan struct{}
	ready          bool
}

type moduleFinder interface {
	Find(string, int) (domain.Module, error)
}

func NewLiveRooms(rooms roomReader, module domain.Module) *LiveRooms {
	return &LiveRooms{
		rooms: rooms, module: module, tickets: make(map[[sha256.Size]byte]connectionTicket), lobbies: make(map[string]*lobby),
	}
}

func NewBattleRooms(rooms roomReader, games moduleFinder) *LiveRooms {
	return &LiveRooms{
		rooms: rooms, games: games, tickets: make(map[[sha256.Size]byte]connectionTicket), lobbies: make(map[string]*lobby),
	}
}

func (s *LiveRooms) selectModule(room domain.Room) (domain.Module, error) {
	if s.games == nil {
		return s.module, nil
	}
	module, err := s.games.Find(room.Game, room.RulesVersion)
	if err != nil {
		return nil, fmt.Errorf("select room game: %w", err)
	}
	return module, nil
}

func (s *LiveRooms) IssueTicket(ctx context.Context, userID, roomID string) (string, time.Time, error) {
	room, err := s.rooms.Get(ctx, userID, roomID)
	if err != nil {
		return "", time.Time{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	for key, ticket := range s.tickets {
		if !now.Before(ticket.expiresAt) {
			delete(s.tickets, key)
		}
	}
	if s.closed || len(s.tickets) >= maxTickets || !now.Before(room.ExpiresAt) {
		return "", time.Time{}, errLiveUnavailable
	}
	raw := rand.Text()
	expiry := now.Add(min(ticketTTL, room.ExpiresAt.Sub(now)))
	s.tickets[sha256.Sum256([]byte(raw))] = connectionTicket{room.ID, userID, expiry}
	return raw, expiry, nil
}

func (s *LiveRooms) RedeemTicket(ctx context.Context, raw string) (domain.Room, string, error) {
	if raw == "" || len(raw) > 128 {
		return domain.Room{}, "", errTicketInvalid
	}
	key := sha256.Sum256([]byte(raw))
	s.mu.Lock()
	ticket, found := s.tickets[key]
	delete(s.tickets, key)
	s.mu.Unlock()
	if !found || !time.Now().Before(ticket.expiresAt) {
		return domain.Room{}, "", errTicketInvalid
	}
	room, err := s.rooms.Get(ctx, ticket.userID, ticket.roomID)
	return room, ticket.userID, err
}

func (s *LiveRooms) Attach(room domain.Room, userID string) (domain.LiveSession, error) {
	var module domain.Module
	definition := domain.Definition{ID: room.Game, RulesVersion: room.RulesVersion}
	modern := s.games != nil
	if room.Result == nil {
		var err error
		module, err = s.selectModule(room)
		if err != nil {
			return nil, err
		}
		definition = module.Definition()
		if len(room.PlayerIDs) > definition.MaxPlayers ||
			(modern && (room.Capacity < definition.MinPlayers || room.Capacity > definition.MaxPlayers || len(room.PlayerIDs) > room.Capacity)) {
			return nil, errLiveUnavailable
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if s.closed || !now.Before(room.ExpiresAt) || !slices.Contains(room.PlayerIDs, userID) {
		return nil, errLiveUnavailable
	}
	active := s.lobbies[room.ID]
	if active == nil {
		active = newLobby(room, definition, modern)
		s.lobbies[room.ID] = active
	}
	if room.Result != nil && active.result == nil {
		active.loadResult(room)
		s.schedule(room.ID, active, room.ExpiresAt.Sub(now))
	}
	if active.peers[userID] != nil {
		return nil, errAlreadyConnected
	}
	// Запоздавший снимок комнаты может содержать только часть уже известного состава.
	if len(room.PlayerIDs) > len(active.players) {
		if active.startsAt != nil || active.update.Result != nil {
			return nil, errLiveUnavailable
		}
		game, err := module.New(room.PlayerIDs)
		if err != nil {
			if len(active.peers) == 0 {
				delete(s.lobbies, room.ID)
			}
			return nil, fmt.Errorf("create live game: %w", err)
		}
		active.players = slices.Clone(room.PlayerIDs)
		active.game = game
		active.update = game.Advance(0)
	}
	if active.result == nil && len(room.PlayerIDs) >= len(active.players) {
		active.profiles = room.PlayerProfiles
	}
	capacity := 1
	if active.modern {
		now = s.drainCommands(active)
		s.expireGrace(room.ID, active, now)
		s.refreshRound(room.ID, active, now)
		delete(active.absent, userID)
		s.scheduleGrace(room.ID, active)
		capacity = 64
	}
	peer := &subscription{live: s, lobby: active, roomID: room.ID, userID: userID, states: make(chan domain.RoomState, capacity), done: make(chan struct{})}
	active.peers[userID] = peer
	if !s.finishAfterElimination(room.ID, active, now) {
		active.broadcast(room.ID, now)
	}
	return peer, nil
}

func (p *subscription) Updates() <-chan domain.RoomState {
	return p.states
}

func (p *subscription) Done() <-chan struct{} { return p.done }

func (p *subscription) Ready() {
	s := p.live
	s.mu.Lock()
	defer s.mu.Unlock()
	active := s.lobbies[p.roomID]
	s.ready(p, active, time.Now())
}

func (s *LiveRooms) ready(p *subscription, active *lobby, now time.Time) string {
	if active == nil || active.peers[p.userID] != p || p.ready || active.startsAt != nil || active.update.Result != nil {
		return ""
	}
	if active.releasePending {
		return "BATTLE_STORAGE_UNAVAILABLE"
	}
	p.ready = true
	if active.allReady() {
		at := now.Add(countdown)
		duration := active.definition.Duration
		if active.modern {
			duration += reconnectGrace
		}
		if !at.Add(duration).Before(active.expiresAt) {
			active.update = active.game.Cancel()
			s.finish(p.roomID, active, now, "room_expiring")
			return ""
		}
		if code := s.reserveBattle(p.roomID, active); code != "" {
			p.ready = false
			return code
		}
		if s.matches != nil {
			now = time.Now()
			at = now.Add(countdown)
		}
		active.startsAt = &at
		s.schedule(p.roomID, active, time.Until(at))
	}
	active.broadcast(p.roomID, now)
	return ""
}

func (l *lobby) allReady() bool {
	players := len(l.players)
	if players < l.definition.MinPlayers || len(l.peers) != players || (l.modern && players != l.capacity) {
		return false
	}
	for _, peer := range l.peers {
		if !peer.ready {
			return false
		}
	}
	return true
}

func (p *subscription) Close() {
	s := p.live
	s.mu.Lock()
	defer s.mu.Unlock()
	active := s.lobbies[p.roomID]
	if active == nil || active.peers[p.userID] != p {
		return
	}
	now := time.Now()
	if active.modern {
		now = s.drainCommands(active)
	}
	delete(active.peers, p.userID)
	p.stop()
	if active.update.Result != nil {
		return
	}
	if active.releasePending {
		return
	}
	if active.startsAt != nil && !now.Before(*active.startsAt) {
		if active.modern {
			if active.eliminated(p.userID) {
				active.broadcast(p.roomID, now)
				return
			}
			active.absent[p.userID] = now.Add(reconnectGrace)
			s.scheduleGrace(p.roomID, active)
			active.broadcast(p.roomID, now)
			return
		}
		active.update = active.game.Cancel()
		s.finish(p.roomID, active, now, "disconnected")
		return
	}
	if active.timer != nil {
		active.timer.Stop()
		active.timer = nil
	}
	if active.startsAt != nil && s.matches != nil {
		active.startsAt = nil
		for _, peer := range active.peers {
			peer.ready = false
		}
		s.releaseCountdown(p.roomID, active)
		return
	}
	if len(active.peers) == 0 {
		delete(s.lobbies, p.roomID)
		return
	}
	active.startsAt = nil
	for _, peer := range active.peers {
		peer.ready = false
	}
	active.broadcast(p.roomID, now)
}

func (s *LiveRooms) Close() error {
	if s.stopOutbox != nil {
		s.stopOutbox()
		defer func() { <-s.outboxDone }()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	for _, active := range s.lobbies {
		if active.timer != nil {
			active.timer.Stop()
		}
		if active.graceTimer != nil {
			active.graceTimer.Stop()
		}
		for _, peer := range active.peers {
			peer.stop()
		}
	}
	clear(s.lobbies)
	clear(s.tickets)
	return nil
}

func (l *lobby) broadcast(roomID string, now time.Time) {
	l.publish(roomID, now, true)
}

func (l *lobby) snapshot(roomID string, now time.Time) domain.RoomState {
	phase := domain.PhaseWaiting
	if l.startsAt != nil {
		phase = domain.PhaseCountdown
	}
	if l.active {
		phase = domain.PhaseActive
	}
	if l.update.Result != nil && (!l.modern || l.result != nil) {
		phase = domain.PhaseFinished
	}
	state := domain.RoomState{
		RoomID: roomID, Phase: phase, Sequence: l.sequence, ServerTime: now.UTC(), Result: l.update.Result,
		Players: make([]domain.PlayerState, 0, len(l.players)),
	}
	if l.startsAt != nil {
		at := l.startsAt.UTC()
		state.StartsAt = &at
	}
	for _, id := range l.players {
		peer := l.peers[id]
		state.Players = append(state.Players, domain.PlayerState{
			UserID: id, Profile: l.profiles[id], Connected: peer != nil, Ready: peer != nil && peer.ready, Data: l.update.Players[id],
			// Дуэль сообщает о выходе игрока через финальный результат.
			Eliminated: l.capacity > domain.DefaultRoomCapacity && l.eliminated(id),
		})
	}
	if l.modern {
		state.Game, state.Mode, state.RulesVersion = l.definition.ID, l.mode, l.definition.RulesVersion
		state.Capacity = l.capacity
		if l.active && l.startsAt != nil {
			state.Round = l.update.Round
		}
		state.Result = nil
		if l.result != nil {
			state.Result = *l.result
		}
	}
	return state
}

func (l *lobby) publish(roomID string, now time.Time, critical bool) {
	l.sequence++
	state := l.snapshot(roomID, now)
	for _, peer := range l.peers {
		if l.modern {
			state.LastAcceptedClientSeq = l.lastAccepted(peer.userID)
			peer.enqueue(state, critical)
			continue
		}
		// Медленный клиент получит свежий полный снимок вместо очереди устаревших.
		select {
		case <-peer.states:
		default:
		}
		peer.states <- state
	}
}
