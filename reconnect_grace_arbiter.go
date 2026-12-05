package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
	return c.cfg
}

// Join seats one player and freezes the first snapshot.
func (c *ReconnectGraceArbiter) Join(seat int, playerID string, frame int64, power int, backpack map[string]int) (SeatView, error) {
	return SeatView{}, errNotImplemented
}

// UpdateState replaces the live state of one online player.
func (c *ReconnectGraceArbiter) UpdateState(playerID string, power int, backpack map[string]int, frame int64) error {
	return errNotImplemented
}

// Disconnect moves one online player into the grace state and freezes the
// disconnect-frame snapshot.
func (c *ReconnectGraceArbiter) Disconnect(playerID string, frame int64) (SeatView, error) {
	return SeatView{}, errNotImplemented
}

// Reconnect restores one player from the disconnect-frame snapshot.
func (c *ReconnectGraceArbiter) Reconnect(playerID, requestID string, frame int64) (ReconnectResult, error) {
	return ReconnectResult{}, errNotImplemented
}

// Tick advances the frame and releases seats whose shared grace pool ran out.
func (c *ReconnectGraceArbiter) Tick(frame int64) ([]Forfeit, error) {
	return nil, errNotImplemented
}

// RunBotFrame lets the takeover logic consume one frame of a disconnected
// player.
func (c *ReconnectGraceArbiter) RunBotFrame(playerID string, frame int64) (SeatView, error) {
	return SeatView{}, errNotImplemented
}

// Leave releases one online player's seat voluntarily.
func (c *ReconnectGraceArbiter) Leave(playerID string, frame int64) error {
	return errNotImplemented
}

// Seat returns the view of one seat.
func (c *ReconnectGraceArbiter) Seat(seat int) (SeatView, bool) {
	return SeatView{}, false
}

// PlayerState returns the view of one player.
func (c *ReconnectGraceArbiter) PlayerState(playerID string) (SeatView, bool) {
	return SeatView{}, false
}

// Backpack returns a copy of the current backpack of one player.
func (c *ReconnectGraceArbiter) Backpack(playerID string) (map[string]int, error) {
	return nil, errNotImplemented
}

// Stats reports seat, online, grace and cumulative counters.
func (c *ReconnectGraceArbiter) Stats() GraceStats {
	return GraceStats{}
}

// Snapshot exports seats, snapshots, processed requests and counters.
func (c *ReconnectGraceArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (c *ReconnectGraceArbiter) Restore(data []byte) error {
	return errNotImplemented
}
