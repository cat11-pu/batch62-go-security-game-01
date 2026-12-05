package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Errors reported while seating players and while disconnecting, reconnecting
// and advancing the grace state.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrInvalidSeat     = errors.New("invalid seat")
	ErrSeatTaken       = errors.New("seat already occupied")
	ErrPlayerExists    = errors.New("player already seated")
	ErrPlayerNotFound  = errors.New("player not found")
	ErrNotOnline       = errors.New("player is not online")
	ErrNotDisconnected = errors.New("player is not disconnected")
	ErrNotInGrace      = errors.New("player is not in a grace period")
	ErrGraceExpired    = errors.New("grace period expired")
	ErrForfeited       = errors.New("player already forfeited")
	ErrDisconnectLimit = errors.New("disconnect limit reached")
	ErrFrameOrder      = errors.New("frame order violation")
	ErrBadSnapshot     = errors.New("malformed reconnect snapshot")
)

// GraceConfig carries the seat bound, the shared grace frame pool and the
// per-player disconnect bound. A non-positive disconnect bound is unlimited.
type GraceConfig struct {
	GraceFrames    int
	MaxDisconnects int
	MaxSeats       int
}

// PlayerSnapshot is the state frozen at the disconnect frame.
type PlayerSnapshot struct {
	Frame    int64
	Power    int
	Backpack map[string]int
	Seat     int
}

// SeatView is the externally visible state of one seat.
type SeatView struct {
	Seat           int
	PlayerID       string
	State          string
	GraceRemaining int
	Disconnects    int
	BotFrames      int
}

// ReconnectResult is the outcome of one reconnect request.
type ReconnectResult struct {
	PlayerID  string
	Seat      int
	Frame     int64
	Snapshot  PlayerSnapshot
	Restored  bool
	RequestID string
}

// Forfeit is one seat released because the grace pool ran out.
type Forfeit struct {
	PlayerID string
	Seat     int
	Frame    int64
}

// GraceStats reports seat, online, grace and cumulative counters.
type GraceStats struct {
	Seats     int
	Online    int
	InGrace   int
	Forfeited int
	Restores  int
	BotFrames int
}

type playerSeat struct {
	Seat           int
	PlayerID       string
	State          string
	Power          int
	Backpack       map[string]int
	Snapshot       PlayerSnapshot
	AccountedFrame int64
	GraceRemaining int
	Disconnects    int
	BotFrames      int
}

type playerSnapshotState struct {
	Seat           int            `json:"seat"`
	PlayerID       string         `json:"player_id"`
	State          string         `json:"state"`
	Power          int            `json:"power"`
	Backpack       map[string]int `json:"backpack"`
	Snapshot       PlayerSnapshot `json:"snapshot"`
	AccountedFrame int64          `json:"accounted_frame"`
	GraceRemaining int            `json:"grace_remaining"`
	Disconnects    int            `json:"disconnects"`
	BotFrames      int            `json:"bot_frames"`
}

type reconnectSnapshot struct {
	Players   map[string]playerSnapshotState `json:"players"`
	Requests  map[string]ReconnectResult     `json:"requests"`
	Forfeited []string                       `json:"forfeited"`
	LastFrame int64                          `json:"last_frame"`
	Stats     GraceStats                     `json:"stats"`
}

// ReconnectGraceArbiter owns the seats of one match, the disconnect snapshots
// and the shared grace pool.
type ReconnectGraceArbiter struct {
	cfg       GraceConfig
	mu        sync.Mutex
	seats     map[int]*playerSeat
	players   map[string]*playerSeat
	requests  map[string]ReconnectResult
	forfeited map[string]bool
	lastFrame int64
	stats     GraceStats
}

const (
	stateOnline = "online"
	stateGrace  = "grace"
)

// NewReconnectGraceArbiter builds an empty arbiter with the given bounds.
func NewReconnectGraceArbiter(cfg GraceConfig) *ReconnectGraceArbiter {
	return &ReconnectGraceArbiter{
		cfg:       cfg,
		seats:     make(map[int]*playerSeat),
		players:   make(map[string]*playerSeat),
		requests:  make(map[string]ReconnectResult),
		forfeited: make(map[string]bool),
	}
}

// Config returns the bounds the arbiter was built with.
func (c *ReconnectGraceArbiter) Config() GraceConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

func cloneBackpack(backpack map[string]int) map[string]int {
	clone := make(map[string]int, len(backpack))
	for item, count := range backpack {
		clone[item] = count
	}
	return clone
}

func cloneSnapshot(snapshot PlayerSnapshot) PlayerSnapshot {
	return PlayerSnapshot{
		Frame:    snapshot.Frame,
		Power:    snapshot.Power,
		Backpack: cloneBackpack(snapshot.Backpack),
		Seat:     snapshot.Seat,
	}
}

func (c *ReconnectGraceArbiter) viewOf(player *playerSeat) SeatView {
	return SeatView{
		Seat:           player.Seat,
		PlayerID:       player.PlayerID,
		State:          player.State,
		GraceRemaining: player.GraceRemaining,
		Disconnects:    player.Disconnects,
		BotFrames:      player.BotFrames,
	}
}

// releaseSeat removes the player and its seat from the match. The caller must
// hold the mutex.
func (c *ReconnectGraceArbiter) releaseSeat(player *playerSeat) {
	delete(c.seats, player.Seat)
	delete(c.players, player.PlayerID)
}

// forfeitPlayer settles one player as forfeited and frees its seat. The
// caller must hold the mutex.
func (c *ReconnectGraceArbiter) forfeitPlayer(player *playerSeat, frame int64) {
	c.forfeited[player.PlayerID] = true
	c.releaseSeat(player)
	c.stats.Forfeited++
	c.lastFrame = frame
}

// Join seats one player and freezes the first snapshot.
func (c *ReconnectGraceArbiter) Join(seat int, playerID string, frame int64, power int, backpack map[string]int) (SeatView, error) {
	if strings.TrimSpace(playerID) == "" {
		return SeatView{}, ErrInvalidRequest
	}
	if seat < 0 || c.cfg.MaxSeats <= 0 || seat >= c.cfg.MaxSeats {
		return SeatView{}, ErrInvalidSeat
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if frame < c.lastFrame {
		return SeatView{}, ErrFrameOrder
	}
	if _, taken := c.seats[seat]; taken {
		return SeatView{}, ErrSeatTaken
	}
	if _, exists := c.players[playerID]; exists {
		return SeatView{}, ErrPlayerExists
	}

	copied := cloneBackpack(backpack)
	player := &playerSeat{
		Seat:           seat,
		PlayerID:       playerID,
		State:          stateOnline,
		Power:          power,
		Backpack:       copied,
		AccountedFrame: frame,
		GraceRemaining: c.cfg.GraceFrames,
	}
	c.seats[seat] = player
	c.players[playerID] = player
	c.lastFrame = frame
	return c.viewOf(player), nil
}

// UpdateState replaces the live state of one online player.
func (c *ReconnectGraceArbiter) UpdateState(playerID string, power int, backpack map[string]int, frame int64) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if frame < c.lastFrame {
		return ErrFrameOrder
	}
	player, ok := c.players[playerID]
	if !ok {
		if c.forfeited[playerID] {
			return ErrForfeited
		}
		return ErrPlayerNotFound
	}
	if player.State != stateOnline {
		return ErrNotOnline
	}
	player.Power = power
	player.Backpack = cloneBackpack(backpack)
	player.AccountedFrame = frame
	c.lastFrame = frame
	return nil
}

// Disconnect moves one online player into the grace state and freezes the
// disconnect-frame snapshot.
func (c *ReconnectGraceArbiter) Disconnect(playerID string, frame int64) (SeatView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if frame < c.lastFrame {
		return SeatView{}, ErrFrameOrder
	}
	player, ok := c.players[playerID]
	if !ok {
		if c.forfeited[playerID] {
			return SeatView{}, ErrForfeited
		}
		return SeatView{}, ErrPlayerNotFound
	}
	if player.State != stateOnline {
		return SeatView{}, ErrNotOnline
	}

	player.Disconnects++
	if c.cfg.MaxDisconnects > 0 && player.Disconnects > c.cfg.MaxDisconnects {
		c.forfeitPlayer(player, frame)
		return SeatView{}, ErrDisconnectLimit
	}

	player.State = stateGrace
	player.Snapshot = PlayerSnapshot{
		Frame:    frame,
		Power:    player.Power,
		Backpack: cloneBackpack(player.Backpack),
		Seat:     player.Seat,
	}
	player.AccountedFrame = frame
	c.lastFrame = frame
	return c.viewOf(player), nil
}

// Reconnect restores one player from the disconnect-frame snapshot.
func (c *ReconnectGraceArbiter) Reconnect(playerID, requestID string, frame int64) (ReconnectResult, error) {
	if strings.TrimSpace(requestID) == "" {
		return ReconnectResult{}, ErrInvalidRequest
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if prior, ok := c.requests[requestID]; ok {
		return prior, nil
	}
	if c.forfeited[playerID] {
		return ReconnectResult{}, ErrForfeited
	}
	if frame < c.lastFrame {
		return ReconnectResult{}, ErrFrameOrder
	}
	player, ok := c.players[playerID]
	if !ok {
		return ReconnectResult{}, ErrPlayerNotFound
	}
	if player.State != stateGrace {
		return ReconnectResult{}, ErrNotDisconnected
	}

	remaining := player.GraceRemaining - int(frame-player.AccountedFrame)
	if remaining < 0 {
		c.forfeitPlayer(player, frame)
		return ReconnectResult{}, ErrGraceExpired
	}

	snapshot := cloneSnapshot(player.Snapshot)
	player.GraceRemaining = remaining
	player.Power = snapshot.Power
	player.Backpack = cloneBackpack(snapshot.Backpack)
	player.Seat = snapshot.Seat
	player.State = stateOnline
	player.AccountedFrame = frame
	c.lastFrame = frame
	c.stats.Restores++

	result := ReconnectResult{
		PlayerID:  playerID,
		Seat:      player.Seat,
		Frame:     frame,
		Snapshot:  snapshot,
		Restored:  true,
		RequestID: requestID,
	}
	c.requests[requestID] = result
	return result, nil
}

// Tick advances the frame and releases seats whose shared grace pool ran out.
func (c *ReconnectGraceArbiter) Tick(frame int64) ([]Forfeit, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if frame < c.lastFrame {
		return nil, ErrFrameOrder
	}

	var gracePlayers []*playerSeat
	for _, player := range c.players {
		if player.State == stateGrace {
			gracePlayers = append(gracePlayers, player)
		}
	}
	for _, player := range gracePlayers {
		if frame >= player.AccountedFrame {
			player.GraceRemaining -= int(frame - player.AccountedFrame)
			player.AccountedFrame = frame
		}
	}

	var forfeits []Forfeit
	for _, player := range gracePlayers {
		if player.GraceRemaining < 0 {
			forfeits = append(forfeits, Forfeit{
				PlayerID: player.PlayerID,
				Seat:     player.Seat,
				Frame:    frame,
			})
			c.forfeitPlayer(player, frame)
		}
	}
	if len(forfeits) == 0 {
		c.lastFrame = frame
	}
	sort.Slice(forfeits, func(i, j int) bool {
		return forfeits[i].Seat < forfeits[j].Seat
	})
	return forfeits, nil
}

// RunBotFrame lets the takeover logic consume one frame of a disconnected
// player.
func (c *ReconnectGraceArbiter) RunBotFrame(playerID string, frame int64) (SeatView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if frame < c.lastFrame {
		return SeatView{}, ErrFrameOrder
	}
	player, ok := c.players[playerID]
	if !ok {
		if c.forfeited[playerID] {
			return SeatView{}, ErrForfeited
		}
		return SeatView{}, ErrPlayerNotFound
	}
	if player.State != stateGrace {
		return SeatView{}, ErrNotInGrace
	}
	player.BotFrames++
	c.stats.BotFrames++
	c.lastFrame = frame
	return c.viewOf(player), nil
}

// Leave releases one online player's seat voluntarily.
func (c *ReconnectGraceArbiter) Leave(playerID string, frame int64) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if frame < c.lastFrame {
		return ErrFrameOrder
	}
	player, ok := c.players[playerID]
	if !ok {
		if c.forfeited[playerID] {
			return ErrForfeited
		}
		return ErrPlayerNotFound
	}
	if player.State != stateOnline {
		return ErrNotOnline
	}
	c.releaseSeat(player)
	c.lastFrame = frame
	return nil
}

// Seat returns the view of one seat.
func (c *ReconnectGraceArbiter) Seat(seat int) (SeatView, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	player, ok := c.seats[seat]
	if !ok {
		return SeatView{}, false
	}
	return c.viewOf(player), true
}

// PlayerState returns the view of one player.
func (c *ReconnectGraceArbiter) PlayerState(playerID string) (SeatView, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	player, ok := c.players[playerID]
	if !ok {
		return SeatView{}, false
	}
	return c.viewOf(player), true
}

// Backpack returns a copy of the current backpack of one player.
func (c *ReconnectGraceArbiter) Backpack(playerID string) (map[string]int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	player, ok := c.players[playerID]
	if !ok {
		if c.forfeited[playerID] {
			return nil, ErrForfeited
		}
		return nil, ErrPlayerNotFound
	}
	return cloneBackpack(player.Backpack), nil
}

// Stats reports seat, online, grace and cumulative counters.
func (c *ReconnectGraceArbiter) Stats() GraceStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	stats := c.stats
	for _, player := range c.players {
		switch player.State {
		case stateOnline:
			stats.Online++
		case stateGrace:
			stats.InGrace++
		}
	}
	stats.Seats = len(c.seats)
	return stats
}

// Snapshot exports seats, snapshots, processed requests and counters.
func (c *ReconnectGraceArbiter) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	snapshot := reconnectSnapshot{
		Players:   make(map[string]playerSnapshotState, len(c.players)),
		Requests:  make(map[string]ReconnectResult, len(c.requests)),
		Forfeited: make([]string, 0, len(c.forfeited)),
		LastFrame: c.lastFrame,
		Stats:     c.stats,
	}
	for id, player := range c.players {
		snapshot.Players[id] = playerSnapshotState{
			Seat:           player.Seat,
			PlayerID:       player.PlayerID,
			State:          player.State,
			Power:          player.Power,
			Backpack:       cloneBackpack(player.Backpack),
			Snapshot:       cloneSnapshot(player.Snapshot),
			AccountedFrame: player.AccountedFrame,
			GraceRemaining: player.GraceRemaining,
			Disconnects:    player.Disconnects,
			BotFrames:      player.BotFrames,
		}
	}
	for requestID, result := range c.requests {
		copied := result
		copied.Snapshot = cloneSnapshot(result.Snapshot)
		snapshot.Requests[requestID] = copied
	}
	for id := range c.forfeited {
		snapshot.Forfeited = append(snapshot.Forfeited, id)
	}
	return json.Marshal(snapshot)
}

// Restore replaces the whole arbiter state from a snapshot.
func (c *ReconnectGraceArbiter) Restore(data []byte) error {
	var snapshot reconnectSnapshot
	if len(data) == 0 || json.Unmarshal(data, &snapshot) != nil || snapshot.Players == nil {
		return ErrBadSnapshot
	}

	seats := make(map[int]*playerSeat, len(snapshot.Players))
	players := make(map[string]*playerSeat, len(snapshot.Players))
	requests := make(map[string]ReconnectResult, len(snapshot.Requests))
	forfeited := make(map[string]bool, len(snapshot.Forfeited))

	for id, state := range snapshot.Players {
		if state.State != stateOnline && state.State != stateGrace {
			return ErrBadSnapshot
		}
		player := &playerSeat{
			Seat:           state.Seat,
			PlayerID:       state.PlayerID,
			State:          state.State,
			Power:          state.Power,
			Backpack:       cloneBackpack(state.Backpack),
			Snapshot:       cloneSnapshot(state.Snapshot),
			AccountedFrame: state.AccountedFrame,
			GraceRemaining: state.GraceRemaining,
			Disconnects:    state.Disconnects,
			BotFrames:      state.BotFrames,
		}
		if _, collision := seats[player.Seat]; collision {
			return ErrBadSnapshot
		}
		if player.PlayerID == "" || player.PlayerID != id {
			return ErrBadSnapshot
		}
		seats[player.Seat] = player
		players[id] = player
	}
	for requestID, result := range snapshot.Requests {
		copied := result
		copied.Snapshot = cloneSnapshot(result.Snapshot)
		requests[requestID] = copied
	}
	for _, id := range snapshot.Forfeited {
		forfeited[id] = true
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.seats = seats
	c.players = players
	c.requests = requests
	c.forfeited = forfeited
	c.lastFrame = snapshot.LastFrame
	c.stats = snapshot.Stats
	return nil
}
