package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
)

// Errors reported while registering players and items, while changing
// binding state and while restoring a registry snapshot.
var (
	ErrInvalidRequest         = errors.New("invalid request")
	ErrPlayerInAnotherAccount = errors.New("player belongs to another account")
	ErrPlayerNotFound         = errors.New("player not found")
	ErrItemExists             = errors.New("item already registered")
	ErrItemNotFound           = errors.New("item not found")
	ErrItemDestroyed          = errors.New("item destroyed")
	ErrAlreadyBound           = errors.New("item already bound")
	ErrNotBound               = errors.New("item not bound")
	ErrCrossAccount           = errors.New("item belongs to another account")
	ErrItemLocked             = errors.New("item locked by activity")
	ErrItemNotLocked          = errors.New("item not locked")
	ErrActivityMismatch       = errors.New("activity mismatch")
	ErrBoundTransfer          = errors.New("bound item cannot be transferred")
	ErrEventConflict          = errors.New("binding event conflict")
	ErrItemBudget             = errors.New("item budget exhausted")
	ErrBadSnapshot            = errors.New("malformed binding snapshot")
)

// Item phases reported by ItemState.Phase.
const (
	PhaseUnbound = "unbound"
	PhaseBound   = "bound"
	PhaseShared  = "shared"
)

const snapshotVersion = 1

// BindingConfig carries the bound on active items kept for one account.
// A non-positive value means no bound.
type BindingConfig struct {
	MaxItemsPerAccount int
}

// ItemState is the observable binding state of one item instance.
type ItemState struct {
	ItemID     string
	InstanceNo int
	AccountID  string
	HolderID   string
	Phase      string
	Trigger    string
	BindFrame  int64
	Locked     bool
	ActivityID string
	Destroyed  bool
}

// BindingStats reports the current registry occupancy.
type BindingStats struct {
	Players        int
	ActiveItems    int
	BoundItems     int
	SharedItems    int
	LockedItems    int
	DestroyedItems int
}

type itemRecord struct {
	ItemID     string
	InstanceNo int
	AccountID  string
	HolderID   string
	Phase      string
	Trigger    string
	BindFrame  int64
	Locked     bool
	ActivityID string
	Destroyed  bool
}

type eventRecord struct {
	ItemID     string
	InstanceNo int
	Trigger    string
	BindFrame  int64
}

type playerSnapshot struct {
	PlayerID  string `json:"player_id"`
	AccountID string `json:"account_id"`
}

type itemSnapshot struct {
	ItemID     string `json:"item_id"`
	InstanceNo int    `json:"instance_no"`
	AccountID  string `json:"account_id"`
	HolderID   string `json:"holder_id"`
	Phase      string `json:"phase"`
	Trigger    string `json:"trigger"`
	BindFrame  int64  `json:"bind_frame"`
	Locked     bool   `json:"locked"`
	ActivityID string `json:"activity_id"`
	Destroyed  bool   `json:"destroyed"`
}

type eventSnapshot struct {
	EventID    string `json:"event_id"`
	ItemID     string `json:"item_id"`
	InstanceNo int    `json:"instance_no"`
	Trigger    string `json:"trigger"`
	BindFrame  int64  `json:"bind_frame"`
}

type registrySnapshot struct {
	Version      int              `json:"version"`
	Frame        int64            `json:"frame"`
	NextInstance int              `json:"next_instance"`
	Players      []playerSnapshot `json:"players"`
	Items        []itemSnapshot   `json:"items"`
	Events       []eventSnapshot  `json:"events"`
}

// ItemBindingRegistry owns player accounts, item instances and the
// irreversible binding state attached to each instance.
type ItemBindingRegistry struct {
	cfg BindingConfig
	mu  sync.Mutex

	frame        int64
	nextInstance int
	players      map[string]string
	items        map[string]*itemRecord
	events       map[string]eventRecord
}

// NewItemBindingRegistry builds an empty registry with the given bound.
func NewItemBindingRegistry(cfg BindingConfig) *ItemBindingRegistry {
	return &ItemBindingRegistry{
		cfg:          cfg,
		nextInstance: 1,
		players:      make(map[string]string),
		items:        make(map[string]*itemRecord),
		events:       make(map[string]eventRecord),
	}
}

// Config returns the limits the registry was built with.
func (r *ItemBindingRegistry) Config() BindingConfig {
	return r.cfg
}

// SetFrame moves the deterministic module clock used for binding records.
func (r *ItemBindingRegistry) SetFrame(frame int64) error {
	if frame < 0 {
		return ErrInvalidRequest
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureInitialized()
	r.frame = frame
	return nil
}

// RegisterPlayer records one player and the account it belongs to.
func (r *ItemBindingRegistry) RegisterPlayer(playerID, accountID string) error {
	if isBlank(playerID) || isBlank(accountID) {
		return ErrInvalidRequest
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureInitialized()
	if existing, ok := r.players[playerID]; ok {
		if existing == accountID {
			return nil
		}
		return ErrPlayerInAnotherAccount
	}
	r.players[playerID] = accountID
	return nil
}

// RegisterItem creates one unbound item instance held by a registered player.
func (r *ItemBindingRegistry) RegisterItem(itemID, holderID string) (ItemState, error) {
	if isBlank(itemID) || isBlank(holderID) {
		return ItemState{}, ErrInvalidRequest
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureInitialized()
	if _, ok := r.items[itemID]; ok {
		return ItemState{}, ErrItemExists
	}
	accountID, ok := r.players[holderID]
	if !ok {
		return ItemState{}, ErrPlayerNotFound
	}
	if r.cfg.MaxItemsPerAccount > 0 && r.activeItemsInAccount(accountID) >= r.cfg.MaxItemsPerAccount {
		return ItemState{}, ErrItemBudget
	}
	record := &itemRecord{
		ItemID:     itemID,
		InstanceNo: r.nextInstance,
		AccountID:  accountID,
		HolderID:   holderID,
		Phase:      PhaseUnbound,
	}
	r.items[itemID] = record
	r.nextInstance++
	return itemState(record), nil
}

// Bind applies one binding event to an unbound item and records the trigger.
func (r *ItemBindingRegistry) Bind(itemID, eventID, trigger string) (ItemState, error) {
	if isBlank(itemID) || isBlank(eventID) || isBlank(trigger) {
		return ItemState{}, ErrInvalidRequest
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureInitialized()
	record, ok := r.items[itemID]
	if !ok {
		return ItemState{}, ErrItemNotFound
	}
	if event, ok := r.events[eventID]; ok {
		if event.ItemID != itemID || event.Trigger != trigger {
			return ItemState{}, ErrEventConflict
		}
		return itemState(record), nil
	}
	if record.Destroyed {
		return ItemState{}, ErrItemDestroyed
	}
	if record.Locked {
		return ItemState{}, ErrItemLocked
	}
	if record.Phase != PhaseUnbound {
		return ItemState{}, ErrAlreadyBound
	}
	record.Phase = PhaseBound
	record.Trigger = trigger
	record.BindFrame = r.frame
	r.events[eventID] = eventRecord{
		ItemID:     record.ItemID,
		InstanceNo: record.InstanceNo,
		Trigger:    record.Trigger,
		BindFrame:  record.BindFrame,
	}
	return itemState(record), nil
}

// ClaimShared moves a bound item to another player of the same account.
func (r *ItemBindingRegistry) ClaimShared(itemID, playerID string) (ItemState, error) {
	if isBlank(itemID) || isBlank(playerID) {
		return ItemState{}, ErrInvalidRequest
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureInitialized()
	record, ok := r.items[itemID]
	if !ok {
		return ItemState{}, ErrItemNotFound
	}
	if record.Destroyed {
		return ItemState{}, ErrItemDestroyed
	}
	if record.Locked {
		return ItemState{}, ErrItemLocked
	}
	accountID, ok := r.players[playerID]
	if !ok {
		return ItemState{}, ErrPlayerNotFound
	}
	if record.Phase == PhaseUnbound {
		return ItemState{}, ErrNotBound
	}
	if record.AccountID != accountID {
		return ItemState{}, ErrCrossAccount
	}
	record.HolderID = playerID
	record.Phase = PhaseShared
	return itemState(record), nil
}

// ClaimAll claims every eligible bound item of an account in full order.
func (r *ItemBindingRegistry) ClaimAll(accountID, playerID string) ([]ItemState, error) {
	if isBlank(accountID) || isBlank(playerID) {
		return nil, ErrInvalidRequest
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureInitialized()
	playerAccountID, ok := r.players[playerID]
	if !ok {
		return nil, ErrPlayerNotFound
	}
	if playerAccountID != accountID {
		return nil, ErrCrossAccount
	}

	eligible := make([]*itemRecord, 0)
	for _, record := range r.items {
		if record.AccountID != accountID || record.Destroyed || record.Locked || record.Phase != PhaseBound {
			continue
		}
		eligible = append(eligible, record)
	}
	sort.Slice(eligible, func(i, j int) bool {
		if eligible[i].BindFrame != eligible[j].BindFrame {
			return eligible[i].BindFrame < eligible[j].BindFrame
		}
		return eligible[i].InstanceNo < eligible[j].InstanceNo
	})

	states := make([]ItemState, 0, len(eligible))
	for _, record := range eligible {
		record.HolderID = playerID
		record.Phase = PhaseShared
		states = append(states, itemState(record))
	}
	return states, nil
}

// Transfer moves an unbound item to another registered player.
func (r *ItemBindingRegistry) Transfer(itemID, toPlayerID string) (ItemState, error) {
	if isBlank(itemID) || isBlank(toPlayerID) {
		return ItemState{}, ErrInvalidRequest
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureInitialized()
	record, ok := r.items[itemID]
	if !ok {
		return ItemState{}, ErrItemNotFound
	}
	if record.Destroyed {
		return ItemState{}, ErrItemDestroyed
	}
	if record.Locked {
		return ItemState{}, ErrItemLocked
	}
	accountID, ok := r.players[toPlayerID]
	if !ok {
		return ItemState{}, ErrPlayerNotFound
	}
	if record.Phase != PhaseUnbound {
		return ItemState{}, ErrBoundTransfer
	}
	if accountID != record.AccountID && r.cfg.MaxItemsPerAccount > 0 &&
		r.activeItemsInAccount(accountID) >= r.cfg.MaxItemsPerAccount {
		return ItemState{}, ErrItemBudget
	}
	record.HolderID = toPlayerID
	record.AccountID = accountID
	return itemState(record), nil
}

// LockForActivity marks an item as occupied by one activity.
func (r *ItemBindingRegistry) LockForActivity(itemID, activityID string) (ItemState, error) {
	if isBlank(itemID) || isBlank(activityID) {
		return ItemState{}, ErrInvalidRequest
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureInitialized()
	record, ok := r.items[itemID]
	if !ok {
		return ItemState{}, ErrItemNotFound
	}
	if record.Destroyed {
		return ItemState{}, ErrItemDestroyed
	}
	if record.Locked {
		if record.ActivityID == activityID {
			return itemState(record), nil
		}
		return ItemState{}, ErrActivityMismatch
	}
	record.Locked = true
	record.ActivityID = activityID
	return itemState(record), nil
}

// ReleaseActivity clears the occupation recorded for one activity.
func (r *ItemBindingRegistry) ReleaseActivity(itemID, activityID string) (ItemState, error) {
	if isBlank(itemID) || isBlank(activityID) {
		return ItemState{}, ErrInvalidRequest
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureInitialized()
	record, ok := r.items[itemID]
	if !ok {
		return ItemState{}, ErrItemNotFound
	}
	if record.Destroyed {
		return ItemState{}, ErrItemDestroyed
	}
	if !record.Locked {
		return ItemState{}, ErrItemNotLocked
	}
	if record.ActivityID != activityID {
		return ItemState{}, ErrActivityMismatch
	}
	record.Locked = false
	record.ActivityID = ""
	return itemState(record), nil
}

// DestroyItem marks an item as destroyed while keeping its record.
func (r *ItemBindingRegistry) DestroyItem(itemID string) error {
	if isBlank(itemID) {
		return ErrInvalidRequest
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureInitialized()
	record, ok := r.items[itemID]
	if !ok {
		return ErrItemNotFound
	}
	if record.Destroyed {
		return ErrItemDestroyed
	}
	if record.Locked {
		return ErrItemLocked
	}
	record.Destroyed = true
	return nil
}

// State returns the current state of one item instance.
func (r *ItemBindingRegistry) State(itemID string) (ItemState, bool) {
	if isBlank(itemID) {
		return ItemState{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureInitialized()
	record, ok := r.items[itemID]
	if !ok {
		return ItemState{}, false
	}
	return itemState(record), true
}

// Stats reports players, active, bound, shared, locked and destroyed counts.
func (r *ItemBindingRegistry) Stats() BindingStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureInitialized()
	stats := BindingStats{Players: len(r.players)}
	for _, record := range r.items {
		if record.Destroyed {
			stats.DestroyedItems++
		} else {
			stats.ActiveItems++
		}
		switch record.Phase {
		case PhaseBound:
			stats.BoundItems++
		case PhaseShared:
			stats.SharedItems++
		}
		if record.Locked {
			stats.LockedItems++
		}
	}
	return stats
}

// Snapshot exports accounts, instances, binding events and counters.
func (r *ItemBindingRegistry) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureInitialized()

	snapshot := registrySnapshot{
		Version:      snapshotVersion,
		Frame:        r.frame,
		NextInstance: r.nextInstance,
		Players:      make([]playerSnapshot, 0, len(r.players)),
		Items:        make([]itemSnapshot, 0, len(r.items)),
		Events:       make([]eventSnapshot, 0, len(r.events)),
	}
	for playerID, accountID := range r.players {
		snapshot.Players = append(snapshot.Players, playerSnapshot{
			PlayerID:  playerID,
			AccountID: accountID,
		})
	}
	for _, record := range r.items {
		snapshot.Items = append(snapshot.Items, itemSnapshot{
			ItemID:     record.ItemID,
			InstanceNo: record.InstanceNo,
			AccountID:  record.AccountID,
			HolderID:   record.HolderID,
			Phase:      record.Phase,
			Trigger:    record.Trigger,
			BindFrame:  record.BindFrame,
			Locked:     record.Locked,
			ActivityID: record.ActivityID,
			Destroyed:  record.Destroyed,
		})
	}
	for eventID, event := range r.events {
		snapshot.Events = append(snapshot.Events, eventSnapshot{
			EventID:    eventID,
			ItemID:     event.ItemID,
			InstanceNo: event.InstanceNo,
			Trigger:    event.Trigger,
			BindFrame:  event.BindFrame,
		})
	}
	sort.Slice(snapshot.Players, func(i, j int) bool {
		return snapshot.Players[i].PlayerID < snapshot.Players[j].PlayerID
	})
	sort.Slice(snapshot.Items, func(i, j int) bool {
		if snapshot.Items[i].InstanceNo != snapshot.Items[j].InstanceNo {
			return snapshot.Items[i].InstanceNo < snapshot.Items[j].InstanceNo
		}
		return snapshot.Items[i].ItemID < snapshot.Items[j].ItemID
	})
	sort.Slice(snapshot.Events, func(i, j int) bool {
		return snapshot.Events[i].EventID < snapshot.Events[j].EventID
	})
	return json.Marshal(snapshot)
}

// Restore replaces the whole registry state from a snapshot.
func (r *ItemBindingRegistry) Restore(data []byte) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return ErrBadSnapshot
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var snapshot registrySnapshot
	if err := decoder.Decode(&snapshot); err != nil {
		return ErrBadSnapshot
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ErrBadSnapshot
	}
	if snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	players, items, events, err := r.validateSnapshot(snapshot)
	if err != nil {
		return ErrBadSnapshot
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.frame = snapshot.Frame
	r.nextInstance = snapshot.NextInstance
	r.players = players
	r.items = items
	r.events = events
	return nil
}

func (r *ItemBindingRegistry) validateSnapshot(snapshot registrySnapshot) (map[string]string, map[string]*itemRecord, map[string]eventRecord, error) {
	if snapshot.Frame < 0 || snapshot.NextInstance < 1 {
		return nil, nil, nil, ErrBadSnapshot
	}

	players := make(map[string]string, len(snapshot.Players))
	for _, player := range snapshot.Players {
		if isBlank(player.PlayerID) || isBlank(player.AccountID) {
			return nil, nil, nil, ErrBadSnapshot
		}
		if _, exists := players[player.PlayerID]; exists {
			return nil, nil, nil, ErrBadSnapshot
		}
		players[player.PlayerID] = player.AccountID
	}

	items := make(map[string]*itemRecord, len(snapshot.Items))
	instances := make(map[int]struct{}, len(snapshot.Items))
	activeByAccount := make(map[string]int)
	maxInstance := 0
	for _, saved := range snapshot.Items {
		if isBlank(saved.ItemID) || saved.InstanceNo < 1 || isBlank(saved.AccountID) || isBlank(saved.HolderID) {
			return nil, nil, nil, ErrBadSnapshot
		}
		if _, exists := items[saved.ItemID]; exists {
			return nil, nil, nil, ErrBadSnapshot
		}
		if _, exists := instances[saved.InstanceNo]; exists {
			return nil, nil, nil, ErrBadSnapshot
		}
		holderAccountID, exists := players[saved.HolderID]
		if !exists || holderAccountID != saved.AccountID {
			return nil, nil, nil, ErrBadSnapshot
		}
		switch saved.Phase {
		case PhaseUnbound:
			if saved.Trigger != "" || saved.BindFrame != 0 {
				return nil, nil, nil, ErrBadSnapshot
			}
		case PhaseBound, PhaseShared:
			if isBlank(saved.Trigger) || saved.BindFrame < 0 {
				return nil, nil, nil, ErrBadSnapshot
			}
		default:
			return nil, nil, nil, ErrBadSnapshot
		}
		if saved.Locked {
			if isBlank(saved.ActivityID) || saved.Destroyed {
				return nil, nil, nil, ErrBadSnapshot
			}
		} else if saved.ActivityID != "" {
			return nil, nil, nil, ErrBadSnapshot
		}
		if !saved.Destroyed {
			activeByAccount[saved.AccountID]++
		}
		items[saved.ItemID] = &itemRecord{
			ItemID:     saved.ItemID,
			InstanceNo: saved.InstanceNo,
			AccountID:  saved.AccountID,
			HolderID:   saved.HolderID,
			Phase:      saved.Phase,
			Trigger:    saved.Trigger,
			BindFrame:  saved.BindFrame,
			Locked:     saved.Locked,
			ActivityID: saved.ActivityID,
			Destroyed:  saved.Destroyed,
		}
		instances[saved.InstanceNo] = struct{}{}
		if saved.InstanceNo > maxInstance {
			maxInstance = saved.InstanceNo
		}
	}
	if snapshot.NextInstance <= maxInstance {
		return nil, nil, nil, ErrBadSnapshot
	}
	if r.cfg.MaxItemsPerAccount > 0 {
		for _, count := range activeByAccount {
			if count > r.cfg.MaxItemsPerAccount {
				return nil, nil, nil, ErrBadSnapshot
			}
		}
	}

	events := make(map[string]eventRecord, len(snapshot.Events))
	eventByItem := make(map[string]eventRecord, len(snapshot.Events))
	for _, saved := range snapshot.Events {
		if isBlank(saved.EventID) || isBlank(saved.ItemID) || isBlank(saved.Trigger) {
			return nil, nil, nil, ErrBadSnapshot
		}
		if _, exists := events[saved.EventID]; exists {
			return nil, nil, nil, ErrBadSnapshot
		}
		record, exists := items[saved.ItemID]
		if !exists || record.Phase == PhaseUnbound {
			return nil, nil, nil, ErrBadSnapshot
		}
		if saved.InstanceNo != record.InstanceNo || saved.Trigger != record.Trigger || saved.BindFrame != record.BindFrame {
			return nil, nil, nil, ErrBadSnapshot
		}
		if _, exists := eventByItem[saved.ItemID]; exists {
			return nil, nil, nil, ErrBadSnapshot
		}
		event := eventRecord{
			ItemID:     saved.ItemID,
			InstanceNo: saved.InstanceNo,
			Trigger:    saved.Trigger,
			BindFrame:  saved.BindFrame,
		}
		events[saved.EventID] = event
		eventByItem[saved.ItemID] = event
	}
	for itemID, record := range items {
		if record.Phase == PhaseUnbound {
			continue
		}
		if _, exists := eventByItem[itemID]; !exists {
			return nil, nil, nil, ErrBadSnapshot
		}
	}
	return players, items, events, nil
}

func (r *ItemBindingRegistry) activeItemsInAccount(accountID string) int {
	count := 0
	for _, record := range r.items {
		if record.AccountID == accountID && !record.Destroyed {
			count++
		}
	}
	return count
}

func (r *ItemBindingRegistry) ensureInitialized() {
	if r.nextInstance < 1 {
		r.nextInstance = 1
	}
	if r.players == nil {
		r.players = make(map[string]string)
	}
	if r.items == nil {
		r.items = make(map[string]*itemRecord)
	}
	if r.events == nil {
		r.events = make(map[string]eventRecord)
	}
}

func itemState(record *itemRecord) ItemState {
	return ItemState{
		ItemID:     record.ItemID,
		InstanceNo: record.InstanceNo,
		AccountID:  record.AccountID,
		HolderID:   record.HolderID,
		Phase:      record.Phase,
		Trigger:    record.Trigger,
		BindFrame:  record.BindFrame,
		Locked:     record.Locked,
		ActivityID: record.ActivityID,
		Destroyed:  record.Destroyed,
	}
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}
