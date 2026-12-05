package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while adding shards and while assigning, migrating and
// merging players.
var (
	ErrInvalidRequest      = errors.New("invalid request")
	ErrShardExists         = errors.New("shard already exists")
	ErrShardNotFound       = errors.New("shard not found")
	ErrShardFull           = errors.New("shard has no free place")
	ErrShardClosed         = errors.New("shard is not accepting players")
	ErrShardOffline        = errors.New("shard is offline")
	ErrPlayerExists        = errors.New("player already assigned")
	ErrPlayerNotFound      = errors.New("player not found")
	ErrMigrating           = errors.New("player is already migrating")
	ErrReservationNotFound = errors.New("migration reservation not found")
	ErrNoCapacity          = errors.New("no shard has capacity")
	ErrMergeActive         = errors.New("another merge is active for the shard")
	ErrFrameOrder          = errors.New("frame order violation")
	ErrBadSnapshot         = errors.New("malformed shard snapshot")
)

const (
	// PlayerStateAssigned marks a player that is settled in one shard.
	PlayerStateAssigned = "assigned"
	// PlayerStateMigrating marks a player with an open migration reservation.
	PlayerStateMigrating = "migrating"
)

// ShardConfig carries the bounds enforced by the balancer. A non-positive
// limit means that the corresponding bound is not enforced.
type ShardConfig struct {
	MaxPlayersPerShard    int
	MaxMigrationsPerFrame int
}

// Assignment is one player and the shard that currently owns the player.
type Assignment struct {
	PlayerID string
	ShardID  string
	Frame    int64
	State    string
}

// ShardView describes one shard and its current load.
type ShardView struct {
	ShardID  string
	Players  int
	Reserved int
	Open     bool
	Offline  bool
}

// MigrationView is one open migration reservation.
type MigrationView struct {
	ReservationID string
	PlayerID      string
	FromShard     string
	ToShard       string
	Frame         int64
	State         string
}

// MergeProgress reports one merge step.
type MergeProgress struct {
	SourceShard string
	TargetShard string
	Frame       int64
	Migrated    int
	Remaining   int
	Done        bool
}

// ZoneStats reports shard and player counters.
type ZoneStats struct {
	Shards    int
	Players   int
	Migrating int
	Merges    int
}

type shardRecord struct {
	ShardID  string
	Players  map[string]struct{}
	Reserved int
	Open     bool
	Offline  bool
}

type playerRecord struct {
	PlayerID      string
	ShardID       string
	State         string
	EnterFrame    int64
	ReservationID string
}

type reservationRecord struct {
	ReservationID string
	PlayerID      string
	FromShard     string
	ToShard       string
	Frame         int64
}

type mergeRecord struct {
	Source    string
	Target    string
	LastFrame int64
}

type shardSnapshot struct {
	ShardID  string   `json:"shard_id"`
	Players  []string `json:"players"`
	Reserved int      `json:"reserved"`
	Open     bool     `json:"open"`
	Offline  bool     `json:"offline"`
}

type playerSnapshot struct {
	PlayerID      string `json:"player_id"`
	ShardID       string `json:"shard_id"`
	State         string `json:"state"`
	EnterFrame    int64  `json:"enter_frame"`
	ReservationID string `json:"reservation_id"`
}

type reservationSnapshot struct {
	ReservationID string `json:"reservation_id"`
	PlayerID      string `json:"player_id"`
	FromShard     string `json:"from_shard"`
	ToShard       string `json:"to_shard"`
	Frame         int64  `json:"frame"`
}

type mergeSnapshot struct {
	Source    string `json:"source"`
	Target    string `json:"target"`
	LastFrame int64  `json:"last_frame"`
}

type zoneSnapshot struct {
	Shards         map[string]shardSnapshot       `json:"shards"`
	Players        map[string]playerSnapshot      `json:"players"`
	Reservations   map[string]reservationSnapshot `json:"reservations"`
	Merges         map[string]mergeSnapshot       `json:"merges"`
	LastFrame      int64                          `json:"last_frame"`
	ReservationSeq int64                          `json:"reservation_seq"`
	Stats          ZoneStats                      `json:"stats"`
}

// ZoneShardBalancer owns shards, player assignments and migration
// reservations across shards of one open area.
type ZoneShardBalancer struct {
	cfg            ShardConfig
	mu             sync.Mutex
	shards         map[string]*shardRecord
	players        map[string]*playerRecord
	reservations   map[string]*reservationRecord
	merges         map[string]*mergeRecord
	lastFrame      int64
	reservationSeq int64
	stats          ZoneStats
}

// NewZoneShardBalancer builds an empty balancer with the given bounds.
func NewZoneShardBalancer(cfg ShardConfig) *ZoneShardBalancer {
	return &ZoneShardBalancer{
		cfg:          cfg,
		shards:       make(map[string]*shardRecord),
		players:      make(map[string]*playerRecord),
		reservations: make(map[string]*reservationRecord),
		merges:       make(map[string]*mergeRecord),
	}
}

// Config returns the bounds the balancer was built with.
func (b *ZoneShardBalancer) Config() ShardConfig {
	return b.cfg
}

// AddShard registers one shard in the open area.
func (b *ZoneShardBalancer) AddShard(shardID string) error {
	return errNotImplemented
}

// SetShardOpen opens or closes one shard for new players.
func (b *ZoneShardBalancer) SetShardOpen(shardID string, open bool) error {
	return errNotImplemented
}

// Join assigns one player to the least loaded shard with a free place.
func (b *ZoneShardBalancer) Join(playerID string, frame int64) (Assignment, error) {
	return Assignment{}, errNotImplemented
}

// BeginMigration reserves a place in the target shard and marks the player as
// migrating.
func (b *ZoneShardBalancer) BeginMigration(playerID, targetShardID string, frame int64) (MigrationView, error) {
	return MigrationView{}, errNotImplemented
}

// CommitMigration settles a reservation and changes the player ownership.
func (b *ZoneShardBalancer) CommitMigration(reservationID string, frame int64) (Assignment, error) {
	return Assignment{}, errNotImplemented
}

// CancelMigration releases a reservation without changing ownership.
func (b *ZoneShardBalancer) CancelMigration(reservationID string, frame int64) error {
	return errNotImplemented
}

// Migrate moves one player with a single begin-and-commit step.
func (b *ZoneShardBalancer) Migrate(playerID, targetShardID string, frame int64) (Assignment, error) {
	return Assignment{}, errNotImplemented
}

// Merge closes the source shard and moves its players to the target within
// the per-frame migration budget.
func (b *ZoneShardBalancer) Merge(sourceShardID, targetShardID string, frame int64) (MergeProgress, error) {
	return MergeProgress{}, errNotImplemented
}

// Player returns the assignment of one player.
func (b *ZoneShardBalancer) Player(playerID string) (Assignment, bool) {
	return Assignment{}, false
}

// Shard returns the current view of one shard.
func (b *ZoneShardBalancer) Shard(shardID string) (ShardView, bool) {
	return ShardView{}, false
}

// Stats reports shard, player and migration counters.
func (b *ZoneShardBalancer) Stats() ZoneStats {
	return ZoneStats{}
}

// Snapshot exports shards, assignments, reservations and merge state.
func (b *ZoneShardBalancer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole balancer state from a snapshot.
func (b *ZoneShardBalancer) Restore(data []byte) error {
	return errNotImplemented
}
