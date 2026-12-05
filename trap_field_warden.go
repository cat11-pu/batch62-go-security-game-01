package task

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
	"sync"
)

// Errors reported while placing, arming, triggering and disarming traps.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrInvalidConfig    = errors.New("invalid trap config")
	ErrTrapExists       = errors.New("trap already placed")
	ErrTrapUnknown      = errors.New("trap unknown")
	ErrTrapBudget       = errors.New("trap field budget exhausted")
	ErrOwnerTrapBudget  = errors.New("per-owner trap budget exhausted")
	ErrTrapArmed        = errors.New("trap already armed")
	ErrPlaceAfterDisarm = errors.New("placement ordered after disarm")
	ErrTargetUnknown    = errors.New("target unknown")
	ErrBadSnapshot      = errors.New("malformed trap snapshot")
)

const (
	trapStatePlaced   = "placed"
	trapStateArmed    = "armed"
	trapStateConsumed = "consumed"
	trapStateDisarmed = "disarmed"
	trapStateExpired  = "expired"
	snapshotVersion   = 1
)

// TrapConfig carries the arming delay, the live trap bounds and the trap
// lifetime expressed in logical ticks.
type TrapConfig struct {
	ArmFrames         int
	MaxTraps          int
	MaxTrapsPerOwner  int
	TrapLifetimeTicks int
}

// TrapSpec is one placement request.
type TrapSpec struct {
	ID      string
	OwnerID string
	X       float64
	Y       float64
	Radius  float64
}

// TrapState is one placed, armed, consumed, disarmed or expired trap.
type TrapState struct {
	ID          string
	OwnerID     string
	X           float64
	Y           float64
	Radius      float64
	PlacedTick  int
	ArmedAtTick int
	State       string
}

// TrapTrigger is one resolved trap trigger.
type TrapTrigger struct {
	TrapID       string
	TargetID     string
	Tick         int
	OwnerID      string
	AttributedTo string
}

// TrapTickReport lists the arming, triggering and expiry results of one tick.
type TrapTickReport struct {
	Tick     int
	Armed    []string
	Triggers []TrapTrigger
	Expired  []string
}

// TrapStats reports placement, arming, trigger and disarm counters.
type TrapStats struct {
	Placed    int
	Armed     int
	Triggered int
	Disarmed  int
	Expired   int
	Refunded  int
	Rejected  int
}

type trapRecord struct {
	state          TrapState
	entryFrames    map[string]int
	disarmedAtTick int
}

type targetPosition struct {
	x float64
	y float64
}

type snapshotTrap struct {
	State          TrapState      `json:"state"`
	EntryFrames    map[string]int `json:"entry_frames,omitempty"`
	DisarmedAtTick int            `json:"disarmed_at_tick,omitempty"`
}

type snapshotTarget struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type trapSnapshot struct {
	Version int                       `json:"version"`
	Tick    int                       `json:"tick"`
	Traps   []snapshotTrap            `json:"traps"`
	Targets map[string]snapshotTarget `json:"targets"`
	Owners  map[string]bool           `json:"owners"`
	Stats   TrapStats                 `json:"stats"`
}

// TrapFieldWarden owns the trap field, the arming schedule and the trigger
// scan.
type TrapFieldWarden struct {
	cfg     TrapConfig
	mu      sync.Mutex
	tick    int
	traps   map[string]*trapRecord
	targets map[string]targetPosition
	owners  map[string]bool
	stats   TrapStats
}

// NewTrapFieldWarden builds an empty trap field with the given limits.
func NewTrapFieldWarden(cfg TrapConfig) *TrapFieldWarden {
	return &TrapFieldWarden{
		cfg:     cfg,
		traps:   make(map[string]*trapRecord),
		targets: make(map[string]targetPosition),
		owners:  make(map[string]bool),
	}
}

// Config returns the limits the warden was built with.
func (w *TrapFieldWarden) Config() TrapConfig {
	return w.cfg
}

// PlaceTrap adds one trap in the unarmed state.
func (w *TrapFieldWarden) PlaceTrap(spec TrapSpec) (TrapState, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ensureMaps()

	if err := validateTrapConfig(w.cfg); err != nil {
		w.stats.Rejected++
		return TrapState{}, err
	}
	if spec.ID == "" || spec.OwnerID == "" || !finite(spec.X) || !finite(spec.Y) || !finite(spec.Radius) || spec.Radius <= 0 {
		w.stats.Rejected++
		return TrapState{}, ErrInvalidRequest
	}

	if existing, ok := w.traps[spec.ID]; ok {
		w.stats.Rejected++
		if existing.state.State == trapStateDisarmed && existing.disarmedAtTick == w.tick {
			return TrapState{}, ErrPlaceAfterDisarm
		}
		return TrapState{}, ErrTrapExists
	}

	activeTotal, activeByOwner := w.activeCounts()
	if activeTotal >= w.cfg.MaxTraps {
		w.stats.Rejected++
		return TrapState{}, ErrTrapBudget
	}
	if activeByOwner[spec.OwnerID] >= w.cfg.MaxTrapsPerOwner {
		w.stats.Rejected++
		return TrapState{}, ErrOwnerTrapBudget
	}

	record := &trapRecord{
		state: TrapState{
			ID:          spec.ID,
			OwnerID:     spec.OwnerID,
			X:           spec.X,
			Y:           spec.Y,
			Radius:      spec.Radius,
			PlacedTick:  w.tick,
			ArmedAtTick: saturatingAdd(w.tick, w.cfg.ArmFrames),
			State:       trapStatePlaced,
		},
		entryFrames: make(map[string]int),
	}
	for targetID, target := range w.targets {
		if record.state.contains(target.x, target.y) {
			record.entryFrames[targetID] = w.tick
		}
	}
	w.traps[spec.ID] = record
	if _, ok := w.owners[spec.OwnerID]; !ok {
		w.owners[spec.OwnerID] = true
	}
	w.stats.Placed++
	return record.state, nil
}

// DisarmTrap removes one unarmed trap and reports whether the slot was
// refunded.
func (w *TrapFieldWarden) DisarmTrap(trapID string) (bool, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ensureMaps()

	if err := validateTrapConfig(w.cfg); err != nil {
		w.stats.Rejected++
		return false, err
	}
	if trapID == "" {
		w.stats.Rejected++
		return false, ErrInvalidRequest
	}
	record, ok := w.traps[trapID]
	if !ok {
		w.stats.Rejected++
		return false, ErrTrapUnknown
	}
	switch record.state.State {
	case trapStatePlaced:
		record.state.State = trapStateDisarmed
		record.disarmedAtTick = w.tick
		record.entryFrames = nil
		w.stats.Disarmed++
		w.stats.Refunded++
		return true, nil
	case trapStateArmed:
		w.stats.Rejected++
		return false, ErrTrapArmed
	default:
		w.stats.Rejected++
		return false, ErrTrapUnknown
	}
}

// SetTargetPosition records or moves one target in the field.
func (w *TrapFieldWarden) SetTargetPosition(targetID string, x, y float64) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ensureMaps()

	if err := validateTrapConfig(w.cfg); err != nil {
		w.stats.Rejected++
		return err
	}
	if targetID == "" || !finite(x) || !finite(y) {
		w.stats.Rejected++
		return ErrInvalidRequest
	}

	w.targets[targetID] = targetPosition{x: x, y: y}
	for _, record := range w.traps {
		if !record.state.active() {
			continue
		}
		if record.state.contains(x, y) {
			if _, entered := record.entryFrames[targetID]; !entered {
				record.entryFrames[targetID] = w.tick
			}
		} else {
			delete(record.entryFrames, targetID)
		}
	}
	return nil
}

// RemoveTarget removes one target from the field.
func (w *TrapFieldWarden) RemoveTarget(targetID string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ensureMaps()

	if err := validateTrapConfig(w.cfg); err != nil {
		w.stats.Rejected++
		return err
	}
	if targetID == "" {
		w.stats.Rejected++
		return ErrInvalidRequest
	}
	if _, ok := w.targets[targetID]; !ok {
		w.stats.Rejected++
		return ErrTargetUnknown
	}
	delete(w.targets, targetID)
	for _, record := range w.traps {
		delete(record.entryFrames, targetID)
	}
	return nil
}

// SetOwnerPresence records whether one owner is still present in the field.
func (w *TrapFieldWarden) SetOwnerPresence(ownerID string, present bool) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ensureMaps()

	if err := validateTrapConfig(w.cfg); err != nil {
		w.stats.Rejected++
		return err
	}
	if ownerID == "" {
		w.stats.Rejected++
		return ErrInvalidRequest
	}
	w.owners[ownerID] = present
	return nil
}

// AdvanceTick advances one logical tick, expires, arms and scans traps.
func (w *TrapFieldWarden) AdvanceTick() (TrapTickReport, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ensureMaps()

	if err := validateTrapConfig(w.cfg); err != nil {
		w.stats.Rejected++
		return TrapTickReport{}, err
	}

	w.tick++
	report := TrapTickReport{
		Tick:     w.tick,
		Armed:    []string{},
		Triggers: []TrapTrigger{},
		Expired:  []string{},
	}
	ids := w.sortedTrapIDs()

	for _, trapID := range ids {
		record := w.traps[trapID]
		if !record.state.active() {
			continue
		}
		if w.tick >= saturatingAdd(record.state.PlacedTick, w.cfg.TrapLifetimeTicks) {
			record.state.State = trapStateExpired
			record.entryFrames = nil
			w.stats.Expired++
			report.Expired = append(report.Expired, trapID)
		}
	}

	for _, trapID := range ids {
		record := w.traps[trapID]
		if record.state.State != trapStatePlaced {
			continue
		}
		if w.tick >= record.state.ArmedAtTick {
			record.state.State = trapStateArmed
			w.stats.Armed++
			report.Armed = append(report.Armed, trapID)
		}
	}

	type candidate struct {
		targetID  string
		enteredAt int
	}
	for _, trapID := range ids {
		record := w.traps[trapID]
		if record.state.State != trapStateArmed {
			continue
		}

		candidates := make([]candidate, 0, len(w.targets))
		for targetID, target := range w.targets {
			if !record.state.contains(target.x, target.y) {
				continue
			}
			enteredAt, ok := record.entryFrames[targetID]
			if !ok {
				enteredAt = w.tick
				record.entryFrames[targetID] = enteredAt
			}
			candidates = append(candidates, candidate{targetID: targetID, enteredAt: enteredAt})
		}
		if len(candidates) == 0 {
			continue
		}
		sort.Slice(candidates, func(i, j int) bool {
			if candidates[i].enteredAt != candidates[j].enteredAt {
				return candidates[i].enteredAt < candidates[j].enteredAt
			}
			return candidates[i].targetID < candidates[j].targetID
		})

		target := candidates[0]
		attributedTo := record.state.OwnerID
		if present, ok := w.owners[record.state.OwnerID]; ok && !present {
			attributedTo = target.targetID
		}
		trigger := TrapTrigger{
			TrapID:       trapID,
			TargetID:     target.targetID,
			Tick:         w.tick,
			OwnerID:      record.state.OwnerID,
			AttributedTo: attributedTo,
		}
		record.state.State = trapStateConsumed
		record.entryFrames = nil
		w.stats.Triggered++
		report.Triggers = append(report.Triggers, trigger)
	}

	return report, nil
}

// Trap returns one trap by identifier.
func (w *TrapFieldWarden) Trap(trapID string) (TrapState, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ensureMaps()

	record, ok := w.traps[trapID]
	if !ok {
		return TrapState{}, false
	}
	return record.state, true
}

// Traps returns every known trap ordered by identifier.
func (w *TrapFieldWarden) Traps() []TrapState {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ensureMaps()

	ids := w.sortedTrapIDs()
	states := make([]TrapState, 0, len(ids))
	for _, trapID := range ids {
		states = append(states, w.traps[trapID].state)
	}
	return states
}

// Stats reports the accumulated counters.
func (w *TrapFieldWarden) Stats() TrapStats {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.stats
}

// Export serialises traps, targets, presence, entry frames and counters.
func (w *TrapFieldWarden) Export() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ensureMaps()

	if err := validateTrapConfig(w.cfg); err != nil {
		return nil, err
	}

	ids := w.sortedTrapIDs()
	entries := make([]snapshotTrap, 0, len(ids))
	for _, trapID := range ids {
		record := w.traps[trapID]
		entryFrames := make(map[string]int, len(record.entryFrames))
		for targetID, enteredAt := range record.entryFrames {
			entryFrames[targetID] = enteredAt
		}
		entries = append(entries, snapshotTrap{
			State:          record.state,
			EntryFrames:    entryFrames,
			DisarmedAtTick: record.disarmedAtTick,
		})
	}

	targets := make(map[string]snapshotTarget, len(w.targets))
	for targetID, target := range w.targets {
		targets[targetID] = snapshotTarget{X: target.x, Y: target.y}
	}
	owners := make(map[string]bool, len(w.owners))
	for ownerID, present := range w.owners {
		owners[ownerID] = present
	}

	data, err := json.Marshal(trapSnapshot{
		Version: snapshotVersion,
		Tick:    w.tick,
		Traps:   entries,
		Targets: targets,
		Owners:  owners,
		Stats:   w.stats,
	})
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole warden state from an exported snapshot.
func (w *TrapFieldWarden) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot trapSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(snapshot); err != nil {
		return ErrBadSnapshot
	}

	traps := make(map[string]*trapRecord, len(snapshot.Traps))
	for _, entry := range snapshot.Traps {
		entryFrames := make(map[string]int, len(entry.EntryFrames))
		for targetID, enteredAt := range entry.EntryFrames {
			entryFrames[targetID] = enteredAt
		}
		traps[entry.State.ID] = &trapRecord{
			state:          entry.State,
			entryFrames:    entryFrames,
			disarmedAtTick: entry.DisarmedAtTick,
		}
	}
	targets := make(map[string]targetPosition, len(snapshot.Targets))
	for targetID, target := range snapshot.Targets {
		targets[targetID] = targetPosition{x: target.X, y: target.Y}
	}
	owners := make(map[string]bool, len(snapshot.Owners))
	for ownerID, present := range snapshot.Owners {
		owners[ownerID] = present
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	w.tick = snapshot.Tick
	w.traps = traps
	w.targets = targets
	w.owners = owners
	w.stats = snapshot.Stats
	return nil
}

func validateTrapConfig(cfg TrapConfig) error {
	if cfg.ArmFrames < 0 || cfg.MaxTraps <= 0 || cfg.MaxTrapsPerOwner <= 0 || cfg.TrapLifetimeTicks <= 0 {
		return ErrInvalidConfig
	}
	return nil
}

func validateSnapshot(snapshot trapSnapshot) error {
	if snapshot.Version != snapshotVersion || snapshot.Tick < 0 {
		return ErrBadSnapshot
	}
	if snapshot.Stats.Placed < 0 || snapshot.Stats.Armed < 0 || snapshot.Stats.Triggered < 0 ||
		snapshot.Stats.Disarmed < 0 || snapshot.Stats.Expired < 0 || snapshot.Stats.Refunded < 0 ||
		snapshot.Stats.Rejected < 0 {
		return ErrBadSnapshot
	}

	seenTraps := make(map[string]struct{}, len(snapshot.Traps))
	for _, entry := range snapshot.Traps {
		trap := entry.State
		if trap.ID == "" || trap.OwnerID == "" || !finite(trap.X) || !finite(trap.Y) || !finite(trap.Radius) || trap.Radius <= 0 {
			return ErrBadSnapshot
		}
		if _, exists := seenTraps[trap.ID]; exists {
			return ErrBadSnapshot
		}
		seenTraps[trap.ID] = struct{}{}
		if trap.PlacedTick < 0 || trap.ArmedAtTick < trap.PlacedTick || entry.DisarmedAtTick < 0 {
			return ErrBadSnapshot
		}
		switch trap.State {
		case trapStatePlaced, trapStateArmed, trapStateConsumed, trapStateDisarmed, trapStateExpired:
		default:
			return ErrBadSnapshot
		}
		for targetID, enteredAt := range entry.EntryFrames {
			if targetID == "" || enteredAt < 0 || enteredAt > snapshot.Tick {
				return ErrBadSnapshot
			}
			if _, ok := snapshot.Targets[targetID]; !ok {
				return ErrBadSnapshot
			}
		}
	}
	for targetID, target := range snapshot.Targets {
		if targetID == "" || !finite(target.X) || !finite(target.Y) {
			return ErrBadSnapshot
		}
	}
	for ownerID := range snapshot.Owners {
		if ownerID == "" {
			return ErrBadSnapshot
		}
	}
	return nil
}

func (w *TrapFieldWarden) ensureMaps() {
	if w.traps == nil {
		w.traps = make(map[string]*trapRecord)
	}
	if w.targets == nil {
		w.targets = make(map[string]targetPosition)
	}
	if w.owners == nil {
		w.owners = make(map[string]bool)
	}
}

func (w *TrapFieldWarden) activeCounts() (int, map[string]int) {
	total := 0
	byOwner := make(map[string]int)
	for _, record := range w.traps {
		if !record.state.active() {
			continue
		}
		total++
		byOwner[record.state.OwnerID]++
	}
	return total, byOwner
}

func (w *TrapFieldWarden) sortedTrapIDs() []string {
	ids := make([]string, 0, len(w.traps))
	for trapID := range w.traps {
		ids = append(ids, trapID)
	}
	sort.Strings(ids)
	return ids
}

func (trap TrapState) active() bool {
	return trap.State == trapStatePlaced || trap.State == trapStateArmed
}

func (trap TrapState) contains(x, y float64) bool {
	return math.Hypot(x-trap.X, y-trap.Y) <= trap.Radius
}

func finite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

func saturatingAdd(a, b int) int {
	maxInt := int(^uint(0) >> 1)
	if b > 0 && a > maxInt-b {
		return maxInt
	}
	return a + b
}
