package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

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

// weaponState is the internal mutable heat table row for one weapon.
type weaponState struct {
	weaponID      string
	model         string
	holderID      string
	heat          int
	locked        bool
	lastShotFrame int64
	lastShotNo    int64
	readyFrame    int64
	shots         int
	frameShots    int
}

// WeaponHeatGovernor owns weapon registration, equipment and the heat table
// used to lock and cool each weapon.
type WeaponHeatGovernor struct {
	cfg     HeatConfig
	frame   int64
	weapons map[string]*weaponState
	equip   map[string]string
	mu      sync.Mutex
}

const snapshotVersion = 1

// weaponSnapshot is one persisted weapon row.
type weaponSnapshot struct {
	WeaponID      string
	Model         string
	HolderID      string
	Heat          int
	Locked        bool
	LastShotFrame int64
	LastShotNo    int64
	ReadyFrame    int64
	Shots         int
	FrameShots    int
}

// heatSnapshot is the persisted form of the whole governor.
type heatSnapshot struct {
	Version int               `json:"version"`
	Frame   int64             `json:"frame"`
	Config  HeatConfig        `json:"config"`
	Equip   map[string]string `json:"equip"`
	Weapons []weaponSnapshot  `json:"weapons"`
}

// NewWeaponHeatGovernor builds an empty governor with the given budgets.
func NewWeaponHeatGovernor(cfg HeatConfig) *WeaponHeatGovernor {
	return &WeaponHeatGovernor{
		cfg:     cfg,
		weapons: make(map[string]*weaponState),
		equip:   make(map[string]string),
	}
}

// Config returns the budgets the governor was built with.
func (g *WeaponHeatGovernor) Config() HeatConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// SetFrame moves the deterministic frame clock forward and applies the same
// frame-driven cooling as AdvanceTo.
func (g *WeaponHeatGovernor) SetFrame(frame int64) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.advanceLocked(frame)
}

// RegisterWeapon records one weapon and its model.
func (g *WeaponHeatGovernor) RegisterWeapon(weaponID, model string) error {
	if strings.TrimSpace(weaponID) == "" {
		return ErrInvalidRequest
	}
	perShot, ok := g.cfg.HeatPerShot[model]
	if !ok || perShot <= 0 {
		return ErrUnknownModel
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if _, exists := g.weapons[weaponID]; exists {
		return ErrWeaponExists
	}
	g.weapons[weaponID] = &weaponState{
		weaponID: weaponID,
		model:    model,
	}
	return nil
}

// Equip binds one registered weapon to one player. Switching weapons keeps
// the previous weapon's heat table row untouched.
func (g *WeaponHeatGovernor) Equip(playerID, weaponID string) error {
	if strings.TrimSpace(playerID) == "" {
		return ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	target, ok := g.weapons[weaponID]
	if !ok {
		return ErrWeaponNotFound
	}
	if target.holderID != "" && target.holderID != playerID {
		return ErrWeaponInUse
	}
	if current := g.equip[playerID]; current == weaponID {
		return nil
	}
	if previousID := g.equip[playerID]; previousID != "" {
		if previous, ok := g.weapons[previousID]; ok {
			previous.holderID = ""
		}
	}
	target.holderID = playerID
	g.equip[playerID] = weaponID
	return nil
}

// Fire settles one shot number for the weapon currently equipped by a player.
func (g *WeaponHeatGovernor) Fire(playerID string, shotNo int64) (HeatState, error) {
	if shotNo <= 0 {
		return HeatState{}, ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	weaponID, ok := g.equip[playerID]
	if !ok {
		return HeatState{}, ErrNotEquipped
	}
	weapon := g.weapons[weaponID]

	if shotNo < weapon.lastShotNo {
		return HeatState{}, ErrOutOfOrder
	}
	if shotNo == weapon.lastShotNo {
		return toHeatState(weapon), nil
	}
	if weapon.locked {
		return HeatState{}, ErrOverheated
	}
	if g.cfg.MaxShotsPerFrame > 0 && weapon.frameShots >= g.cfg.MaxShotsPerFrame {
		return HeatState{}, ErrFrameBudget
	}

	weapon.heat += g.cfg.HeatPerShot[weapon.model]
	if weapon.heat >= g.cfg.HeatLimit {
		weapon.heat = g.cfg.HeatLimit
		weapon.locked = true
		weapon.readyFrame = g.computeReadyFrameLocked(g.frame)
	}
	weapon.lastShotNo = shotNo
	weapon.lastShotFrame = g.frame
	weapon.shots++
	weapon.frameShots++
	return toHeatState(weapon), nil
}

// AdvanceTo cools every weapon up to the given frame. Frame numbers only move
// forward and cooling is a pure function of the frame distance, so any call
// ordering reaching the same frame reaches the same heat.
func (g *WeaponHeatGovernor) AdvanceTo(frame int64) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.advanceLocked(frame)
}

// Heat returns the heat state of one weapon.
func (g *WeaponHeatGovernor) Heat(weaponID string) (HeatState, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	weapon, ok := g.weapons[weaponID]
	if !ok {
		return HeatState{}, false
	}
	return toHeatState(weapon), true
}

// PlayerHeat returns the heat state of the weapon equipped by one player.
func (g *WeaponHeatGovernor) PlayerHeat(playerID string) (HeatState, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	weaponID, ok := g.equip[playerID]
	if !ok {
		return HeatState{}, false
	}
	return toHeatState(g.weapons[weaponID]), true
}

// Stats reports weapon, equipment, lock and shot counts.
func (g *WeaponHeatGovernor) Stats() HeatStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := HeatStats{
		Weapons:  len(g.weapons),
		Equipped: len(g.equip),
	}
	for _, weapon := range g.weapons {
		if weapon.locked {
			stats.Locked++
		}
		stats.Shots += weapon.shots
	}
	return stats
}

// Snapshot exports frame position, weapons, equipment and heat tables.
func (g *WeaponHeatGovernor) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snap := heatSnapshot{
		Version: snapshotVersion,
		Frame:   g.frame,
		Config:  g.cfg,
		Equip:   make(map[string]string, len(g.equip)),
		Weapons: make([]weaponSnapshot, 0, len(g.weapons)),
	}
	for playerID, weaponID := range g.equip {
		snap.Equip[playerID] = weaponID
	}
	for _, weapon := range g.weapons {
		snap.Weapons = append(snap.Weapons, weaponSnapshot{
			WeaponID:      weapon.weaponID,
			Model:         weapon.model,
			HolderID:      weapon.holderID,
			Heat:          weapon.heat,
			Locked:        weapon.locked,
			LastShotFrame: weapon.lastShotFrame,
			LastShotNo:    weapon.lastShotNo,
			ReadyFrame:    weapon.readyFrame,
			Shots:         weapon.shots,
			FrameShots:    weapon.frameShots,
		})
	}
	data, err := json.Marshal(snap)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore replaces the whole governor state from a snapshot. Malformed or
// unrecognizable payloads are rejected without touching the current state.
func (g *WeaponHeatGovernor) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snap heatSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Version != snapshotVersion || snap.Config.HeatPerShot == nil {
		return ErrBadSnapshot
	}

	weapons := make(map[string]*weaponState, len(snap.Weapons))
	for _, row := range snap.Weapons {
		if strings.TrimSpace(row.WeaponID) == "" {
			return ErrBadSnapshot
		}
		perShot, ok := snap.Config.HeatPerShot[row.Model]
		if !ok || perShot <= 0 {
			return ErrBadSnapshot
		}
		if _, dup := weapons[row.WeaponID]; dup {
			return ErrBadSnapshot
		}
		weapons[row.WeaponID] = &weaponState{
			weaponID:      row.WeaponID,
			model:         row.Model,
			holderID:      row.HolderID,
			heat:          row.Heat,
			locked:        row.Locked,
			lastShotFrame: row.LastShotFrame,
			lastShotNo:    row.LastShotNo,
			readyFrame:    row.ReadyFrame,
			shots:         row.Shots,
			frameShots:    row.FrameShots,
		}
	}
	equip := make(map[string]string, len(snap.Equip))
	for playerID, weaponID := range snap.Equip {
		if strings.TrimSpace(playerID) == "" {
			return ErrBadSnapshot
		}
		weapon, ok := weapons[weaponID]
		if !ok || weapon.holderID != playerID {
			return ErrBadSnapshot
		}
		equip[playerID] = weaponID
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = snap.Config
	g.frame = snap.Frame
	g.weapons = weapons
	g.equip = equip
	return nil
}

// advanceLocked moves the frame clock and applies cooling to every weapon.
// Cooling restarts from nothing: heat at any frame is derived from the
// weapon's last shot frame, hold budget and per-frame cooling budget.
func (g *WeaponHeatGovernor) advanceLocked(frame int64) error {
	if frame < g.frame {
		return ErrFrameBackwards
	}
	if frame == g.frame {
		return nil
	}
	for _, weapon := range g.weapons {
		g.coolLocked(weapon, frame)
		if weapon.locked && frame >= weapon.readyFrame {
			weapon.locked = false
		}
		weapon.frameShots = 0
	}
	g.frame = frame
	return nil
}

// coolLocked applies the hold period followed by per-frame cooling, flooring
// heat at zero. The last shot frame is never modified by cooling.
func (g *WeaponHeatGovernor) coolLocked(weapon *weaponState, frame int64) {
	if weapon.heat <= 0 || g.cfg.CoolPerFrame <= 0 {
		return
	}
	coolingFrames := frame - weapon.lastShotFrame - g.cfg.HoldFrames
	if coolingFrames <= 0 {
		return
	}
	cooled := coolingFrames * int64(g.cfg.CoolPerFrame)
	if cooled >= int64(weapon.heat) {
		weapon.heat = 0
		return
	}
	weapon.heat -= int(cooled)
}

// computeReadyFrameLocked returns the first frame that allows firing again
// after a lock at lockFrame: heat must fall below UnlockHeat and then one
// additional frame must elapse.
func (g *WeaponHeatGovernor) computeReadyFrameLocked(lockFrame int64) int64 {
	cool := g.cfg.CoolPerFrame
	if cool <= 0 {
		return 1<<63 - 1
	}

	var coolingFrames int64
	if g.cfg.UnlockHeat > 0 {
		coolingFrames = int64((g.cfg.HeatLimit-g.cfg.UnlockHeat)/cool) + 1
	} else {
		coolingFrames = int64((g.cfg.HeatLimit + cool - 1) / cool)
	}
	if coolingFrames < 1 {
		coolingFrames = 1
	}
	return lockFrame + g.cfg.HoldFrames + coolingFrames + 1
}

// toHeatState copies an internal row into the observable HeatState.
func toHeatState(weapon *weaponState) HeatState {
	return HeatState{
		WeaponID:      weapon.weaponID,
		Model:         weapon.model,
		HolderID:      weapon.holderID,
		Heat:          weapon.heat,
		Locked:        weapon.locked,
		LastShotFrame: weapon.lastShotFrame,
		LastShotNo:    weapon.lastShotNo,
		ReadyFrame:    weapon.readyFrame,
		Shots:         weapon.shots,
	}
}
