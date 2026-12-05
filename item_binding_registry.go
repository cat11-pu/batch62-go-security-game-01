package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// ItemBindingRegistry owns player accounts, item instances and the
// irreversible binding state attached to each instance.
type ItemBindingRegistry struct {
	cfg BindingConfig
	mu  sync.Mutex
}

// NewItemBindingRegistry builds an empty registry with the given bound.
func NewItemBindingRegistry(cfg BindingConfig) *ItemBindingRegistry {
	return &ItemBindingRegistry{cfg: cfg}
}

// Config returns the limits the registry was built with.
func (r *ItemBindingRegistry) Config() BindingConfig {
	return r.cfg
}

// SetFrame moves the deterministic module clock used for binding records.
func (r *ItemBindingRegistry) SetFrame(frame int64) error {
	return errNotImplemented
}

// RegisterPlayer records one player and the account it belongs to.
func (r *ItemBindingRegistry) RegisterPlayer(playerID, accountID string) error {
	return errNotImplemented
}

// RegisterItem creates one unbound item instance held by a registered player.
func (r *ItemBindingRegistry) RegisterItem(itemID, holderID string) (ItemState, error) {
	return ItemState{}, errNotImplemented
}

// Bind applies one binding event to an unbound item and records the trigger.
func (r *ItemBindingRegistry) Bind(itemID, eventID, trigger string) (ItemState, error) {
	return ItemState{}, errNotImplemented
}

// ClaimShared moves a bound item to another player of the same account.
func (r *ItemBindingRegistry) ClaimShared(itemID, playerID string) (ItemState, error) {
	return ItemState{}, errNotImplemented
}

// ClaimAll claims every eligible bound item of an account in full order.
func (r *ItemBindingRegistry) ClaimAll(accountID, playerID string) ([]ItemState, error) {
	return nil, errNotImplemented
}

// Transfer moves an unbound item to another registered player.
func (r *ItemBindingRegistry) Transfer(itemID, toPlayerID string) (ItemState, error) {
	return ItemState{}, errNotImplemented
}

// LockForActivity marks an item as occupied by one activity.
func (r *ItemBindingRegistry) LockForActivity(itemID, activityID string) (ItemState, error) {
	return ItemState{}, errNotImplemented
}

// ReleaseActivity clears the occupation recorded for one activity.
func (r *ItemBindingRegistry) ReleaseActivity(itemID, activityID string) (ItemState, error) {
	return ItemState{}, errNotImplemented
}

// DestroyItem marks an item as destroyed while keeping its record.
func (r *ItemBindingRegistry) DestroyItem(itemID string) error {
	return errNotImplemented
}

// State returns the current state of one item instance.
func (r *ItemBindingRegistry) State(itemID string) (ItemState, bool) {
	return ItemState{}, false
}

// Stats reports players, active, bound, shared, locked and destroyed counts.
func (r *ItemBindingRegistry) Stats() BindingStats {
	return BindingStats{}
}

// Snapshot exports accounts, instances, binding events and counters.
func (r *ItemBindingRegistry) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole registry state from a snapshot.
func (r *ItemBindingRegistry) Restore(data []byte) error {
	return errNotImplemented
}
