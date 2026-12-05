package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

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

func normalizeIdentifier(identifier string) string {
	return strings.TrimSpace(identifier)
}

func sortedMapKeys[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func shardHasCapacity(shard *shardRecord, maxPlayers int) bool {
	if maxPlayers <= 0 {
		return true
	}
	return len(shard.Players)+shard.Reserved < maxPlayers
}

func (b *ZoneShardBalancer) observeFrameLocked(frame int64) error {
	if frame < b.lastFrame {
		return ErrFrameOrder
	}
	if frame > b.lastFrame {
		b.lastFrame = frame
	}
	return nil
}

func (b *ZoneShardBalancer) currentStatsLocked() ZoneStats {
	migrating := 0
	for _, player := range b.players {
		if player.State == PlayerStateMigrating {
			migrating++
		}
	}
	return ZoneStats{
		Shards:    len(b.shards),
		Players:   len(b.players),
		Migrating: migrating,
		Merges:    len(b.merges),
	}
}

func (b *ZoneShardBalancer) assignmentLocked(player *playerRecord) Assignment {
	return Assignment{
		PlayerID: player.PlayerID,
		ShardID:  player.ShardID,
		Frame:    player.EnterFrame,
		State:    player.State,
	}
}

// AddShard registers one shard in the open area.
func (b *ZoneShardBalancer) AddShard(shardID string) error {
	shardID = normalizeIdentifier(shardID)
	if shardID == "" {
		return ErrInvalidRequest
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if _, exists := b.shards[shardID]; exists {
		return ErrShardExists
	}

	b.shards[shardID] = &shardRecord{
		ShardID: shardID,
		Players: make(map[string]struct{}),
		Open:    true,
	}
	return nil
}

// SetShardOpen opens or closes one shard for new players.
func (b *ZoneShardBalancer) SetShardOpen(shardID string, open bool) error {
	shardID = normalizeIdentifier(shardID)

	b.mu.Lock()
	defer b.mu.Unlock()
	shard, ok := b.shards[shardID]
	if !ok {
		return ErrShardNotFound
	}
	shard.Open = open
	return nil
}

// Join assigns one player to the least loaded shard with a free place.
func (b *ZoneShardBalancer) Join(playerID string, frame int64) (Assignment, error) {
	playerID = normalizeIdentifier(playerID)
	if playerID == "" {
		return Assignment{}, ErrInvalidRequest
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.observeFrameLocked(frame); err != nil {
		return Assignment{}, err
	}
	if _, exists := b.players[playerID]; exists {
		return Assignment{}, ErrPlayerExists
	}

	var selected *shardRecord
	selectedLoad := 0
	for _, shardID := range sortedMapKeys(b.shards) {
		shard := b.shards[shardID]
		if shard.Offline || !shard.Open || !shardHasCapacity(shard, b.cfg.MaxPlayersPerShard) {
			continue
		}

		load := len(shard.Players) + shard.Reserved
		if selected == nil || load < selectedLoad || (load == selectedLoad && shardID < selected.ShardID) {
			selected = shard
			selectedLoad = load
		}
	}
	if selected == nil {
		return Assignment{}, ErrNoCapacity
	}

	b.players[playerID] = &playerRecord{
		PlayerID:   playerID,
		ShardID:    selected.ShardID,
		State:      PlayerStateAssigned,
		EnterFrame: frame,
	}
	selected.Players[playerID] = struct{}{}
	return Assignment{
		PlayerID: playerID,
		ShardID:  selected.ShardID,
		Frame:    frame,
		State:    PlayerStateAssigned,
	}, nil
}

// BeginMigration reserves a place in the target shard and marks the player as
// migrating.
func (b *ZoneShardBalancer) BeginMigration(playerID, targetShardID string, frame int64) (MigrationView, error) {
	playerID = normalizeIdentifier(playerID)
	targetShardID = normalizeIdentifier(targetShardID)

	b.mu.Lock()
	defer b.mu.Unlock()
	return b.beginMigrationLocked(playerID, targetShardID, frame)
}

func (b *ZoneShardBalancer) beginMigrationLocked(playerID, targetShardID string, frame int64) (MigrationView, error) {
	if err := b.observeFrameLocked(frame); err != nil {
		return MigrationView{}, err
	}

	player, ok := b.players[playerID]
	if !ok {
		return MigrationView{}, ErrPlayerNotFound
	}
	if player.State == PlayerStateMigrating || player.ReservationID != "" {
		return MigrationView{}, ErrMigrating
	}

	target, ok := b.shards[targetShardID]
	if !ok {
		return MigrationView{}, ErrShardNotFound
	}
	source, ok := b.shards[player.ShardID]
	if !ok {
		return MigrationView{}, ErrShardNotFound
	}
	if player.ShardID == targetShardID {
		return MigrationView{}, ErrInvalidRequest
	}
	if source.Offline {
		return MigrationView{}, ErrShardOffline
	}
	if !source.Open {
		return MigrationView{}, ErrShardClosed
	}
	if target.Offline {
		return MigrationView{}, ErrShardOffline
	}
	if !target.Open {
		return MigrationView{}, ErrShardClosed
	}
	if !shardHasCapacity(target, b.cfg.MaxPlayersPerShard) {
		return MigrationView{}, ErrShardFull
	}

	b.reservationSeq++
	reservationID := fmt.Sprintf("reservation-%d", b.reservationSeq)
	reservation := &reservationRecord{
		ReservationID: reservationID,
		PlayerID:      playerID,
		FromShard:     player.ShardID,
		ToShard:       targetShardID,
		Frame:         frame,
	}
	b.reservations[reservationID] = reservation

	target.Reserved++
	player.State = PlayerStateMigrating
	player.ReservationID = reservationID

	return MigrationView{
		ReservationID: reservationID,
		PlayerID:      playerID,
		FromShard:     reservation.FromShard,
		ToShard:       targetShardID,
		Frame:         frame,
		State:         PlayerStateMigrating,
	}, nil
}

// CommitMigration settles a reservation and changes the player ownership.
func (b *ZoneShardBalancer) CommitMigration(reservationID string, frame int64) (Assignment, error) {
	reservationID = normalizeIdentifier(reservationID)

	b.mu.Lock()
	defer b.mu.Unlock()
	return b.commitMigrationLocked(reservationID, frame)
}

func (b *ZoneShardBalancer) commitMigrationLocked(reservationID string, frame int64) (Assignment, error) {
	if err := b.observeFrameLocked(frame); err != nil {
		return Assignment{}, err
	}

	reservation, ok := b.reservations[reservationID]
	if !ok {
		return Assignment{}, ErrReservationNotFound
	}
	player, ok := b.players[reservation.PlayerID]
	if !ok || player.ReservationID != reservationID || player.State != PlayerStateMigrating {
		return Assignment{}, ErrReservationNotFound
	}
	source, ok := b.shards[reservation.FromShard]
	if !ok {
		return Assignment{}, ErrShardNotFound
	}
	target, ok := b.shards[reservation.ToShard]
	if !ok {
		return Assignment{}, ErrShardNotFound
	}

	delete(source.Players, player.PlayerID)
	delete(b.reservations, reservationID)
	target.Reserved--
	if target.Reserved < 0 {
		target.Reserved = 0
	}
	target.Players[player.PlayerID] = struct{}{}

	player.ShardID = reservation.ToShard
	player.State = PlayerStateAssigned
	player.ReservationID = ""
	player.EnterFrame = frame

	return Assignment{
		PlayerID: player.PlayerID,
		ShardID:  reservation.ToShard,
		Frame:    frame,
		State:    PlayerStateAssigned,
	}, nil
}

// CancelMigration releases a reservation without changing ownership.
func (b *ZoneShardBalancer) CancelMigration(reservationID string, frame int64) error {
	reservationID = normalizeIdentifier(reservationID)

	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.observeFrameLocked(frame); err != nil {
		return err
	}

	reservation, ok := b.reservations[reservationID]
	if !ok {
		return ErrReservationNotFound
	}
	player, ok := b.players[reservation.PlayerID]
	if !ok || player.ReservationID != reservationID || player.State != PlayerStateMigrating {
		return ErrReservationNotFound
	}
	target, ok := b.shards[reservation.ToShard]
	if !ok {
		return ErrShardNotFound
	}

	delete(b.reservations, reservationID)
	target.Reserved--
	if target.Reserved < 0 {
		target.Reserved = 0
	}
	player.State = PlayerStateAssigned
	player.ReservationID = ""
	return nil
}

// Migrate moves one player with a single begin-and-commit step.
func (b *ZoneShardBalancer) Migrate(playerID, targetShardID string, frame int64) (Assignment, error) {
	playerID = normalizeIdentifier(playerID)
	targetShardID = normalizeIdentifier(targetShardID)

	b.mu.Lock()
	defer b.mu.Unlock()

	migration, err := b.beginMigrationLocked(playerID, targetShardID, frame)
	if err != nil {
		return Assignment{}, err
	}
	return b.commitMigrationLocked(migration.ReservationID, frame)
}

// Merge closes the source shard and moves its players to the target within
// the per-frame migration budget.
func (b *ZoneShardBalancer) Merge(sourceShardID, targetShardID string, frame int64) (MergeProgress, error) {
	sourceShardID = normalizeIdentifier(sourceShardID)
	targetShardID = normalizeIdentifier(targetShardID)

	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.observeFrameLocked(frame); err != nil {
		return MergeProgress{}, err
	}

	source, ok := b.shards[sourceShardID]
	if !ok {
		return MergeProgress{}, ErrShardNotFound
	}
	if source.Offline {
		return MergeProgress{}, ErrShardOffline
	}
	target, ok := b.shards[targetShardID]
	if !ok {
		return MergeProgress{}, ErrShardNotFound
	}
	if target.Offline {
		return MergeProgress{}, ErrShardOffline
	}
	if !target.Open {
		return MergeProgress{}, ErrShardClosed
	}
	if sourceShardID == targetShardID {
		return MergeProgress{}, ErrInvalidRequest
	}

	merge, exists := b.merges[sourceShardID]
	if exists {
		if merge.Target != targetShardID {
			return MergeProgress{}, ErrMergeActive
		}
		if frame == merge.LastFrame {
			return MergeProgress{}, ErrFrameOrder
		}
		merge.LastFrame = frame
	} else {
		source.Open = false
		b.merges[sourceShardID] = &mergeRecord{
			Source:    sourceShardID,
			Target:    targetShardID,
			LastFrame: frame,
		}
	}

	migrated := 0
	budget := b.cfg.MaxMigrationsPerFrame
	for _, playerID := range sortedMapKeys(source.Players) {
		player := b.players[playerID]
		if player == nil || player.State == PlayerStateMigrating || player.ReservationID != "" {
			continue
		}
		if budget > 0 && migrated >= budget {
			break
		}
		if !shardHasCapacity(target, b.cfg.MaxPlayersPerShard) {
			break
		}

		delete(source.Players, playerID)
		target.Players[playerID] = struct{}{}
		player.ShardID = targetShardID
		player.State = PlayerStateAssigned
		player.ReservationID = ""
		player.EnterFrame = frame
		migrated++
	}

	remaining := len(source.Players)
	done := remaining == 0 && source.Reserved == 0
	if done {
		source.Offline = true
	}

	return MergeProgress{
		SourceShard: sourceShardID,
		TargetShard: targetShardID,
		Frame:       frame,
		Migrated:    migrated,
		Remaining:   remaining,
		Done:        done,
	}, nil
}

// Player returns the assignment of one player.
func (b *ZoneShardBalancer) Player(playerID string) (Assignment, bool) {
	playerID = normalizeIdentifier(playerID)

	b.mu.Lock()
	defer b.mu.Unlock()
	player, ok := b.players[playerID]
	if !ok {
		return Assignment{}, false
	}
	return b.assignmentLocked(player), true
}

// Shard returns the current view of one shard.
func (b *ZoneShardBalancer) Shard(shardID string) (ShardView, bool) {
	shardID = normalizeIdentifier(shardID)

	b.mu.Lock()
	defer b.mu.Unlock()
	shard, ok := b.shards[shardID]
	if !ok {
		return ShardView{}, false
	}
	return ShardView{
		ShardID:  shard.ShardID,
		Players:  len(shard.Players),
		Reserved: shard.Reserved,
		Open:     shard.Open,
		Offline:  shard.Offline,
	}, true
}

// Stats reports shard, player and migration counters.
func (b *ZoneShardBalancer) Stats() ZoneStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.stats = b.currentStatsLocked()
	return b.stats
}

// Snapshot exports shards, assignments, reservations and merge state.
func (b *ZoneShardBalancer) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	snapshot := zoneSnapshot{
		Shards:         make(map[string]shardSnapshot, len(b.shards)),
		Players:        make(map[string]playerSnapshot, len(b.players)),
		Reservations:   make(map[string]reservationSnapshot, len(b.reservations)),
		Merges:         make(map[string]mergeSnapshot, len(b.merges)),
		LastFrame:      b.lastFrame,
		ReservationSeq: b.reservationSeq,
		Stats:          b.currentStatsLocked(),
	}

	for shardID, shard := range b.shards {
		playerIDs := make([]string, 0, len(shard.Players))
		for playerID := range shard.Players {
			playerIDs = append(playerIDs, playerID)
		}
		sort.Strings(playerIDs)
		snapshot.Shards[shardID] = shardSnapshot{
			ShardID:  shard.ShardID,
			Players:  playerIDs,
			Reserved: shard.Reserved,
			Open:     shard.Open,
			Offline:  shard.Offline,
		}
	}

	for playerID, player := range b.players {
		snapshot.Players[playerID] = playerSnapshot{
			PlayerID:      player.PlayerID,
			ShardID:       player.ShardID,
			State:         player.State,
			EnterFrame:    player.EnterFrame,
			ReservationID: player.ReservationID,
		}
	}

	for reservationID, reservation := range b.reservations {
		snapshot.Reservations[reservationID] = reservationSnapshot{
			ReservationID: reservation.ReservationID,
			PlayerID:      reservation.PlayerID,
			FromShard:     reservation.FromShard,
			ToShard:       reservation.ToShard,
			Frame:         reservation.Frame,
		}
	}

	for sourceShardID, merge := range b.merges {
		snapshot.Merges[sourceShardID] = mergeSnapshot{
			Source:    merge.Source,
			Target:    merge.Target,
			LastFrame: merge.LastFrame,
		}
	}

	return json.Marshal(snapshot)
}

// Restore replaces the whole balancer state from a snapshot.
func (b *ZoneShardBalancer) Restore(data []byte) error {
	var snapshot zoneSnapshot
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(&snapshot); err != nil {
		return ErrBadSnapshot
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if err := validateSnapshotCapacity(&snapshot, b.cfg); err != nil {
		return ErrBadSnapshot
	}

	shards := make(map[string]*shardRecord, len(snapshot.Shards))
	for shardID, shardSnapshot := range snapshot.Shards {
		players := make(map[string]struct{}, len(shardSnapshot.Players))
		for _, playerID := range shardSnapshot.Players {
			players[playerID] = struct{}{}
		}
		shards[shardID] = &shardRecord{
			ShardID:  shardSnapshot.ShardID,
			Players:  players,
			Reserved: shardSnapshot.Reserved,
			Open:     shardSnapshot.Open,
			Offline:  shardSnapshot.Offline,
		}
	}

	players := make(map[string]*playerRecord, len(snapshot.Players))
	for playerID, playerSnapshot := range snapshot.Players {
		players[playerID] = &playerRecord{
			PlayerID:      playerSnapshot.PlayerID,
			ShardID:       playerSnapshot.ShardID,
			State:         playerSnapshot.State,
			EnterFrame:    playerSnapshot.EnterFrame,
			ReservationID: playerSnapshot.ReservationID,
		}
	}

	reservations := make(map[string]*reservationRecord, len(snapshot.Reservations))
	for reservationID, reservationSnapshot := range snapshot.Reservations {
		reservations[reservationID] = &reservationRecord{
			ReservationID: reservationSnapshot.ReservationID,
			PlayerID:      reservationSnapshot.PlayerID,
			FromShard:     reservationSnapshot.FromShard,
			ToShard:       reservationSnapshot.ToShard,
			Frame:         reservationSnapshot.Frame,
		}
	}

	merges := make(map[string]*mergeRecord, len(snapshot.Merges))
	for sourceShardID, mergeSnapshot := range snapshot.Merges {
		merges[sourceShardID] = &mergeRecord{
			Source:    mergeSnapshot.Source,
			Target:    mergeSnapshot.Target,
			LastFrame: mergeSnapshot.LastFrame,
		}
	}

	b.shards = shards
	b.players = players
	b.reservations = reservations
	b.merges = merges
	b.lastFrame = snapshot.LastFrame
	b.reservationSeq = snapshot.ReservationSeq
	b.stats = b.currentStatsLocked()
	return nil
}

func validateSnapshot(snapshot *zoneSnapshot) error {
	if snapshot.Shards == nil || snapshot.Players == nil || snapshot.Reservations == nil || snapshot.Merges == nil {
		return errors.New("snapshot maps are missing")
	}
	if snapshot.ReservationSeq < 0 {
		return errors.New("negative reservation sequence")
	}

	for shardID, shard := range snapshot.Shards {
		if shardID == "" || shard.ShardID == "" || shardID != shard.ShardID {
			return errors.New("invalid shard identity")
		}
		seenPlayers := make(map[string]struct{}, len(shard.Players))
		for _, playerID := range shard.Players {
			if playerID == "" {
				return errors.New("empty shard player")
			}
			if _, duplicate := seenPlayers[playerID]; duplicate {
				return errors.New("duplicate shard player")
			}
			seenPlayers[playerID] = struct{}{}
		}
	}

	for playerID, player := range snapshot.Players {
		if playerID == "" || player.PlayerID == "" || playerID != player.PlayerID {
			return errors.New("invalid player identity")
		}
		shard, ok := snapshot.Shards[player.ShardID]
		if !ok {
			return errors.New("player references missing shard")
		}
		if player.State != PlayerStateAssigned && player.State != PlayerStateMigrating {
			return errors.New("invalid player state")
		}
		if !containsString(shard.Players, player.PlayerID) {
			return errors.New("player ownership is missing from shard")
		}
		if player.State == PlayerStateAssigned && player.ReservationID != "" {
			return errors.New("assigned player has reservation")
		}
		if player.State == PlayerStateMigrating {
			if player.ReservationID == "" {
				return errors.New("migrating player has no reservation")
			}
			reservation, ok := snapshot.Reservations[player.ReservationID]
			if !ok {
				return errors.New("migrating player references missing reservation")
			}
			if reservation.ReservationID != player.ReservationID ||
				reservation.PlayerID != player.PlayerID ||
				reservation.FromShard != player.ShardID {
				return errors.New("reservation ownership mismatch")
			}
			if _, ok := snapshot.Shards[reservation.ToShard]; !ok {
				return errors.New("reservation target missing")
			}
		}
	}

	for shardID, shard := range snapshot.Shards {
		for _, playerID := range shard.Players {
			player, ok := snapshot.Players[playerID]
			if !ok || player.ShardID != shardID {
				return errors.New("shard player list mismatch")
			}
		}
	}

	reservedByShard := make(map[string]int)
	for reservationID, reservation := range snapshot.Reservations {
		if reservationID == "" || reservation.ReservationID == "" || reservationID != reservation.ReservationID {
			return errors.New("invalid reservation identity")
		}
		player, ok := snapshot.Players[reservation.PlayerID]
		if !ok {
			return errors.New("reservation references missing player")
		}
		if player.State != PlayerStateMigrating || player.ReservationID != reservationID {
			return errors.New("reservation player state mismatch")
		}
		if reservation.FromShard != player.ShardID {
			return errors.New("reservation source mismatch")
		}
		if _, ok := snapshot.Shards[reservation.FromShard]; !ok {
			return errors.New("reservation source missing")
		}
		if _, ok := snapshot.Shards[reservation.ToShard]; !ok {
			return errors.New("reservation target missing")
		}
		reservedByShard[reservation.ToShard]++
	}

	for shardID, shard := range snapshot.Shards {
		if shard.Reserved != reservedByShard[shardID] {
			return errors.New("reserved count mismatch")
		}
	}

	for sourceShardID, merge := range snapshot.Merges {
		if sourceShardID == "" || merge.Source == "" || sourceShardID != merge.Source {
			return errors.New("invalid merge identity")
		}
		if _, ok := snapshot.Shards[merge.Source]; !ok {
			return errors.New("merge source missing")
		}
		if _, ok := snapshot.Shards[merge.Target]; !ok {
			return errors.New("merge target missing")
		}
	}

	return nil
}

func validateSnapshotCapacity(snapshot *zoneSnapshot, cfg ShardConfig) error {
	if cfg.MaxPlayersPerShard <= 0 {
		return nil
	}
	for _, shard := range snapshot.Shards {
		if len(shard.Players)+shard.Reserved > cfg.MaxPlayersPerShard {
			return errors.New("snapshot exceeds shard capacity")
		}
	}
	return nil
}

func containsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}
