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
	rooms   roomReader
	module  domain.Module
	mu      sync.Mutex
	tickets map[[sha256.Size]byte]connectionTicket
	lobbies map[string]*lobby
	closed  bool
}

type connectionTicket struct {
	roomID, userID string
	expiresAt      time.Time
}

type lobby struct {
	players   []string
	peers     map[string]*subscription
	sequence  uint64
	startsAt  *time.Time
	expiresAt time.Time
	timer     *time.Timer
	game      domain.Game
	update    domain.Update
	active    bool
	lastSent  time.Time
}

type subscription struct {
	live           *LiveRooms
	roomID, userID string
	states         chan domain.RoomState
	ready          bool
}

type moduleFinder interface {
	Find(string) (domain.Module, error)
}

func NewLiveRooms(rooms roomReader, games moduleFinder, gameID string) (*LiveRooms, error) {
	module, err := games.Find(gameID)
	if err != nil {
		return nil, fmt.Errorf("create live rooms: %w", err)
	}
	return &LiveRooms{
		rooms: rooms, module: module, tickets: make(map[[sha256.Size]byte]connectionTicket), lobbies: make(map[string]*lobby),
	}, nil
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
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || !time.Now().Before(room.ExpiresAt) || !slices.Contains(room.PlayerIDs, userID) || len(room.PlayerIDs) > s.module.Definition().MaxPlayers {
		return nil, errLiveUnavailable
	}
	active := s.lobbies[room.ID]
	if active == nil {
		active = &lobby{peers: make(map[string]*subscription), expiresAt: room.ExpiresAt}
		s.lobbies[room.ID] = active
	}
	if active.peers[userID] != nil {
		return nil, errAlreadyConnected
	}
	// Запоздавший снимок комнаты не должен удалить уже известного второго игрока.
	if len(room.PlayerIDs) > len(active.players) {
		if active.startsAt != nil || active.update.Result != nil {
			return nil, errLiveUnavailable
		}
		game, err := s.module.New(room.PlayerIDs)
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
	states := make(chan domain.RoomState, 1)
	peer := &subscription{live: s, roomID: room.ID, userID: userID, states: states}
	active.peers[userID] = peer
	active.broadcast(room.ID, time.Now().UTC())
	return peer, nil
}

func (p *subscription) Updates() <-chan domain.RoomState {
	return p.states
}

func (p *subscription) Ready() {
	s := p.live
	s.mu.Lock()
	defer s.mu.Unlock()
	active := s.lobbies[p.roomID]
	if active == nil || active.peers[p.userID] != p || p.ready || active.update.Result != nil {
		return
	}
	p.ready = true
	now := time.Now()
	if len(active.peers) >= s.module.Definition().MinPlayers && len(active.peers) == len(active.players) {
		for _, peer := range active.peers {
			if !peer.ready {
				active.broadcast(p.roomID, now)
				return
			}
		}
		at := now.Add(countdown)
		if !at.Add(s.module.Definition().Duration).Before(active.expiresAt) {
			active.update = active.game.Cancel()
			s.finish(p.roomID, active, now)
			return
		}
		active.startsAt = &at
		s.schedule(p.roomID, active, countdown)
	}
	active.broadcast(p.roomID, now)
}

func (p *subscription) Close() {
	s := p.live
	s.mu.Lock()
	defer s.mu.Unlock()
	active := s.lobbies[p.roomID]
	if active == nil || active.peers[p.userID] != p {
		return
	}
	delete(active.peers, p.userID)
	close(p.states)
	now := time.Now()
	if active.update.Result != nil {
		return
	}
	if active.startsAt != nil && !now.Before(*active.startsAt) {
		active.update = active.game.Cancel()
		s.finish(p.roomID, active, now)
		return
	}
	if active.timer != nil {
		active.timer.Stop()
		active.timer = nil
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
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	for _, active := range s.lobbies {
		if active.timer != nil {
			active.timer.Stop()
		}
		for _, peer := range active.peers {
			close(peer.states)
		}
	}
	clear(s.lobbies)
	clear(s.tickets)
	return nil
}

func (l *lobby) broadcast(roomID string, now time.Time) {
	l.sequence++
	phase := domain.PhaseWaiting
	if l.startsAt != nil {
		phase = domain.PhaseCountdown
	}
	if l.active {
		phase = domain.PhaseActive
	}
	if l.update.Result != nil {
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
			UserID: id, Connected: peer != nil, Ready: peer != nil && peer.ready, Data: l.update.Players[id],
		})
	}
	for _, peer := range l.peers {
		// Медленный клиент получит свежий полный снимок вместо очереди устаревших.
		select {
		case <-peer.states:
		default:
		}
		peer.states <- state
	}
}
