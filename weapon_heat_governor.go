package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering weapons, equipping them and settling
// shots against the heat budget.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrUnknownModel   = errors.New("unknown weapon model")
	ErrWeaponExists   = errors.New("weapon already registered")
	ErrWeaponNotFound = errors.New("weapon not found")
	ErrWeaponInUse    = errors.New("weapon already equipped by another player")
	ErrNotEquipped    = errors.New("player has no equipped weapon")
	ErrOutOfOrder     = errors.New("shot number moved backwards")
	ErrFrameBudget    = errors.New("frame shot budget exhausted")
	ErrOverheated     = errors.New("weapon is overheated")
	ErrFrameBackwards = errors.New("frame moved backwards")
	ErrBadSnapshot    = errors.New("malformed heat snapshot")
)

// HeatConfig carries heat per weapon model and the cooling budgets.
type HeatConfig struct {
	HeatLimit        int
	UnlockHeat       int
	HoldFrames       int64
	CoolPerFrame     int
	MaxShotsPerFrame int
	HeatPerShot      map[string]int
}

// HeatState is the observable heat state of one weapon.
type HeatState struct {
	WeaponID      string
	Model         string
	HolderID      string
	Heat          int
	Locked        bool
	LastShotFrame int64
	LastShotNo    int64
	ReadyFrame    int64
	Shots         int
}

// HeatStats reports weapon occupancy and settled shot counts.
type HeatStats struct {
	Weapons  int
	Equipped int
	Locked   int
	Shots    int
}

// WeaponHeatGovernor owns weapon registration, equipment and the heat table
// used to lock and cool each weapon.
type WeaponHeatGovernor struct {
	cfg HeatConfig
	mu  sync.Mutex
}

// NewWeaponHeatGovernor builds an empty governor with the given budgets.
func NewWeaponHeatGovernor(cfg HeatConfig) *WeaponHeatGovernor {
	return &WeaponHeatGovernor{cfg: cfg}
}

// Config returns the budgets the governor was built with.
func (g *WeaponHeatGovernor) Config() HeatConfig {
	return g.cfg
}

// SetFrame moves the deterministic frame clock forward.
func (g *WeaponHeatGovernor) SetFrame(frame int64) error {
	return errNotImplemented
}

// RegisterWeapon records one weapon and its model.
func (g *WeaponHeatGovernor) RegisterWeapon(weaponID, model string) error {
	return errNotImplemented
}

// Equip binds one registered weapon to one player.
func (g *WeaponHeatGovernor) Equip(playerID, weaponID string) error {
	return errNotImplemented
}

// Fire settles one shot number for the weapon currently equipped by a player.
func (g *WeaponHeatGovernor) Fire(playerID string, shotNo int64) (HeatState, error) {
	return HeatState{}, errNotImplemented
}

// AdvanceTo cools every weapon up to the given frame.
func (g *WeaponHeatGovernor) AdvanceTo(frame int64) error {
	return errNotImplemented
}

// Heat returns the heat state of one weapon.
func (g *WeaponHeatGovernor) Heat(weaponID string) (HeatState, bool) {
	return HeatState{}, false
}

// PlayerHeat returns the heat state of the weapon equipped by one player.
func (g *WeaponHeatGovernor) PlayerHeat(playerID string) (HeatState, bool) {
	return HeatState{}, false
}

// Stats reports weapon, equipment, lock and shot counts.
func (g *WeaponHeatGovernor) Stats() HeatStats {
	return HeatStats{}
}

// Snapshot exports frame position, weapons, equipment and heat tables.
func (g *WeaponHeatGovernor) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole governor state from a snapshot.
func (g *WeaponHeatGovernor) Restore(data []byte) error {
	return errNotImplemented
}
