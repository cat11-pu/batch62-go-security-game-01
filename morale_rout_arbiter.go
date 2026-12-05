package task

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
	"sync"
)

// Command states reported by MoraleUnit.State and MoraleTransition.
const (
	stateStable   = "stable"
	stateWavering = "wavering"
	stateRouting  = "routing"
	stateRallying = "rallying"
)

// maxMorale is the inclusive upper bound for morale values and for the
// configured morale lines.
const maxMorale = 100

const (
	snapshotMagic   = "gsb/batch62-go-game-dev-05/morale-rout-arbiter"
	snapshotVersion = 1
)

// Errors reported while registering units, applying losses and settling
// morale.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrInvalidConfig  = errors.New("invalid morale config")
	ErrInvalidUnit    = errors.New("invalid unit")
	ErrUnitExists     = errors.New("unit already registered")
	ErrUnitUnknown    = errors.New("unit unknown")
	ErrUnitRouting    = errors.New("unit does not accept commands")
	ErrUnknownCommand = errors.New("unknown command")
	ErrBadSnapshot    = errors.New("malformed morale snapshot")
)

// MoraleConfig carries the three morale lines, the per-tick change bounds, the
// leader loss and the rally bounds.
type MoraleConfig struct {
	RoutThreshold       int
	WaverThreshold      int
	HoldThreshold       int
	MaxLossPerTick      int
	MaxGainPerTick      int
	LeaderLoss          int
	RallyTicks          int
	MaxRallying         int
	MaxProcessedPerTick int
}

// MoraleUnitSpec is one unit registration request.
type MoraleUnitSpec struct {
	ID          string
	Morale      int
	Strength    int
	LeaderAlive bool
	X           float64
	Y           float64
}

// MoraleUnit is one registered unit and its command state.
type MoraleUnit struct {
	ID            string
	Morale        int
	Strength      int
	State         string
	LeaderAlive   bool
	RallyProgress int
	X             float64
	Y             float64
}

// MoraleTransition is one state change recorded in a tick report.
type MoraleTransition struct {
	UnitID string
	From   string
	To     string
	Tick   int
}

// MoraleTickReport lists the transitions, removals and processed units of one
// tick.
type MoraleTickReport struct {
	Tick        int
	Transitions []MoraleTransition
	Removed     []string
	Processed   int
}

// MoraleStats reports the unit state counts and settlement counters.
type MoraleStats struct {
	Units       int
	Stable      int
	Wavering    int
	Routing     int
	Rallying    int
	Transitions int
	Removed     int
	Rejected    int
}

// MoraleRoutArbiter owns unit morale, command states and the per-tick
// settlement.
type MoraleRoutArbiter struct {
	cfg MoraleConfig
	mu  sync.Mutex

	units   map[string]*unitRecord
	retired map[string]struct{}
	tick    int
	stats   MoraleStats
}

// unitRecord wraps the public unit DTO with per-frame accumulators that must
// survive ticks and snapshots but are not part of MoraleUnit.
type unitRecord struct {
	MoraleUnit

	pendingLosses      int
	leaderDeathPending bool
}

// snapshotUnit is the serialised form of one live unit.
type snapshotUnit struct {
	ID                 string  `json:"id"`
	Morale             int     `json:"morale"`
	Strength           int     `json:"strength"`
	State              string  `json:"state"`
	LeaderAlive        bool    `json:"leader_alive"`
	RallyProgress      int     `json:"rally_progress"`
	X                  float64 `json:"x"`
	Y                  float64 `json:"y"`
	PendingLosses      int     `json:"pending_losses"`
	LeaderDeathPending bool    `json:"leader_death_pending"`
}

// snapshotData is the versioned, self-contained arbiter snapshot.
type snapshotData struct {
	Magic   string         `json:"magic"`
	Version int            `json:"version"`
	Tick    int            `json:"tick"`
	Config  MoraleConfig   `json:"config"`
	Units   []snapshotUnit `json:"units"`
	Retired []string       `json:"retired"`
	Stats   MoraleStats    `json:"stats"`
}

// knownCommands is the command vocabulary accepted from stable and wavering
// units.
var knownCommands = map[string]struct{}{
	"advance":       {},
	"attack":        {},
	"charge":        {},
	"assault":       {},
	"engage":        {},
	"advance_to":    {},
	"move":          {},
	"hold":          {},
	"hold_position": {},
	"defend":        {},
	"guard":         {},
	"wait":          {},
	"stand_fast":    {},
	"retreat":       {},
	"fall_back":     {},
	"rally":         {},
}

// NewMoraleRoutArbiter builds an empty arbiter with the given limits.
func NewMoraleRoutArbiter(cfg MoraleConfig) *MoraleRoutArbiter {
	return &MoraleRoutArbiter{
		cfg:     cfg,
		units:   make(map[string]*unitRecord),
		retired: make(map[string]struct{}),
	}
}

// Config returns the limits the arbiter was built with.
func (a *MoraleRoutArbiter) Config() MoraleConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// RegisterUnit adds one unit with its initial morale and strength.
func (a *MoraleRoutArbiter) RegisterUnit(spec MoraleUnitSpec) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !configLinesValid(a.cfg) {
		return ErrInvalidConfig
	}
	if spec.ID == "" ||
		spec.Morale < 0 || spec.Morale > maxMorale ||
		spec.Strength <= 0 ||
		!finiteFloat(spec.X) || !finiteFloat(spec.Y) {
		return ErrInvalidUnit
	}
	if _, exists := a.units[spec.ID]; exists {
		a.stats.Rejected++
		return ErrUnitExists
	}
	if _, retired := a.retired[spec.ID]; retired {
		a.stats.Rejected++
		return ErrUnitExists
	}

	a.units[spec.ID] = &unitRecord{
		MoraleUnit: MoraleUnit{
			ID:            spec.ID,
			Morale:        spec.Morale,
			Strength:      spec.Strength,
			State:         classifyState(spec.Morale, a.cfg),
			LeaderAlive:   spec.LeaderAlive,
			RallyProgress: 0,
			X:             spec.X,
			Y:             spec.Y,
		},
	}
	return nil
}

// RemoveUnit removes one registered unit.
func (a *MoraleRoutArbiter) RemoveUnit(unitID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if _, ok := a.units[unitID]; !ok {
		return ErrUnitUnknown
	}
	delete(a.units, unitID)
	a.retired[unitID] = struct{}{}
	return nil
}

// SetLeaderAlive switches the leader state of one unit. A true-to-false
// transition arms the one-tick leader-death shock.
func (a *MoraleRoutArbiter) SetLeaderAlive(unitID string, alive bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !configLinesValid(a.cfg) {
		return ErrInvalidConfig
	}
	rec, ok := a.units[unitID]
	if !ok {
		return ErrUnitUnknown
	}
	if rec.LeaderAlive == alive {
		return nil
	}
	previousAlive := rec.LeaderAlive
	rec.LeaderAlive = alive
	switch {
	case !alive && previousAlive:
		rec.leaderDeathPending = true
	case alive:
		rec.leaderDeathPending = false
	}
	return nil
}

// ApplyCasualties records losses for one unit; the effect settles on the next
// processed tick.
func (a *MoraleRoutArbiter) ApplyCasualties(unitID string, losses int) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !configLinesValid(a.cfg) {
		return ErrInvalidConfig
	}
	rec, ok := a.units[unitID]
	if !ok {
		return ErrUnitUnknown
	}
	if losses < 0 {
		return ErrInvalidRequest
	}
	rec.pendingLosses += losses
	return nil
}

// SetRallyPoint records the rally position of one unit.
func (a *MoraleRoutArbiter) SetRallyPoint(unitID string, x, y float64) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !configLinesValid(a.cfg) {
		return ErrInvalidConfig
	}
	rec, ok := a.units[unitID]
	if !ok {
		return ErrUnitUnknown
	}
	if !finiteFloat(x) || !finiteFloat(y) {
		return ErrInvalidRequest
	}
	rec.X = x
	rec.Y = y
	return nil
}

// IssueCommand accepts or rejects one command for one unit.
func (a *MoraleRoutArbiter) IssueCommand(unitID string, command string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	rec, ok := a.units[unitID]
	if !ok {
		return ErrUnitUnknown
	}
	if rec.State == stateRouting || rec.State == stateRallying {
		a.stats.Rejected++
		return ErrUnitRouting
	}
	if _, known := knownCommands[command]; !known {
		a.stats.Rejected++
		return ErrUnknownCommand
	}
	return nil
}

// AdvanceTick settles morale, transitions and removals for one tick. Units are
// processed in identifier order, at most MaxProcessedPerTick per tick.
func (a *MoraleRoutArbiter) AdvanceTick() (MoraleTickReport, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !configLinesValid(a.cfg) {
		return MoraleTickReport{}, ErrInvalidConfig
	}

	a.tick++
	tick := a.tick
	report := MoraleTickReport{
		Tick:        tick,
		Transitions: make([]MoraleTransition, 0),
		Removed:     make([]string, 0),
	}

	ids := sortedUnitIDs(a.units)
	budget := a.cfg.MaxProcessedPerTick
	if budget > len(ids) {
		budget = len(ids)
	}
	if budget < 0 {
		budget = 0
	}

	for index := 0; index < budget; index++ {
		unitID := ids[index]
		rec := a.units[unitID]
		if rec == nil {
			continue
		}
		report.Processed++

		from := rec.State

		losses := rec.pendingLosses
		rec.pendingLosses = 0
		if losses > 0 {
			rec.Strength -= losses
		}

		delta := 0
		if losses > 0 {
			delta -= losses
		}

		leaderDied := rec.leaderDeathPending
		rec.leaderDeathPending = false
		if leaderDied {
			delta -= a.cfg.LeaderLoss
		}

		switch from {
		case stateRouting:
			if gap := a.cfg.WaverThreshold - rec.Morale; gap > 0 {
				delta += gap
			}
		case stateRallying:
			if gap := a.cfg.HoldThreshold - rec.Morale; gap > 0 {
				delta += gap
			}
		}

		delta = clampMoraleDelta(delta, a.cfg)
		rec.Morale += delta

		to := a.migrateState(rec, from, leaderDied)
		rec.State = to

		if from != to {
			report.Transitions = append(report.Transitions, MoraleTransition{
				UnitID: unitID,
				From:   from,
				To:     to,
				Tick:   tick,
			})
			a.stats.Transitions++
		}

		if rec.Strength <= 0 {
			delete(a.units, unitID)
			a.retired[unitID] = struct{}{}
			report.Removed = append(report.Removed, unitID)
			a.stats.Removed++
		}
	}

	return report, nil
}

// migrateState applies the atomic command-state migration for one already
// settled unit and updates rally progress in place.
func (a *MoraleRoutArbiter) migrateState(rec *unitRecord, from string, leaderDied bool) string {
	cfg := a.cfg

	if leaderDied {
		switch from {
		case stateStable:
			return stateWavering
		case stateRallying:
			rec.RallyProgress = 0
			return stateRouting
		case stateRouting:
			return stateRouting
		default:
			return classifyState(rec.Morale, cfg)
		}
	}

	switch from {
	case stateRallying:
		rec.RallyProgress++
		if rec.Morale < cfg.WaverThreshold {
			rec.RallyProgress = 0
		}
		if rec.RallyProgress >= cfg.RallyTicks &&
			rec.Morale >= cfg.HoldThreshold &&
			rec.LeaderAlive {
			rec.RallyProgress = 0
			return stateStable
		}
		return stateRallying

	case stateRouting:
		if rec.LeaderAlive &&
			rec.Morale >= cfg.WaverThreshold &&
			a.countStateLocked(stateRallying) < cfg.MaxRallying {
			rec.RallyProgress = 0
			return stateRallying
		}
		return stateRouting

	default:
		return classifyState(rec.Morale, cfg)
	}
}

// Unit returns one unit by identifier.
func (a *MoraleRoutArbiter) Unit(unitID string) (MoraleUnit, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	rec, ok := a.units[unitID]
	if !ok {
		return MoraleUnit{}, false
	}
	return rec.MoraleUnit, true
}

// Stats reports the accumulated counters and live state counts.
func (a *MoraleRoutArbiter) Stats() MoraleStats {
	a.mu.Lock()
	defer a.mu.Unlock()

	stats := a.stats
	stats.Units = len(a.units)
	for _, rec := range a.units {
		switch rec.State {
		case stateStable:
			stats.Stable++
		case stateWavering:
			stats.Wavering++
		case stateRouting:
			stats.Routing++
		case stateRallying:
			stats.Rallying++
		}
	}
	return stats
}

// Export serialises units, morale, strength, states and counters.
func (a *MoraleRoutArbiter) Export() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	snap := snapshotData{
		Magic:   snapshotMagic,
		Version: snapshotVersion,
		Tick:    a.tick,
		Config:  a.cfg,
		Units:   make([]snapshotUnit, 0, len(a.units)),
		Retired: make([]string, 0, len(a.retired)),
		Stats:   a.stats,
	}
	for _, unitID := range sortedUnitIDs(a.units) {
		rec := a.units[unitID]
		snap.Units = append(snap.Units, snapshotUnit{
			ID:                 rec.ID,
			Morale:             rec.Morale,
			Strength:           rec.Strength,
			State:              rec.State,
			LeaderAlive:        rec.LeaderAlive,
			RallyProgress:      rec.RallyProgress,
			X:                  rec.X,
			Y:                  rec.Y,
			PendingLosses:      rec.pendingLosses,
			LeaderDeathPending: rec.leaderDeathPending,
		})
	}
	for unitID := range a.retired {
		snap.Retired = append(snap.Retired, unitID)
	}
	sort.Strings(snap.Retired)

	return json.Marshal(snap)
}

// Restore replaces the whole arbiter state from an exported snapshot. A
// rejected payload leaves the current state untouched.
func (a *MoraleRoutArbiter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snap snapshotData
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Magic != snapshotMagic || snap.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	seen := make(map[string]struct{}, len(snap.Units))
	for _, unit := range snap.Units {
		if unit.ID == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := seen[unit.ID]; duplicate {
			return ErrBadSnapshot
		}
		seen[unit.ID] = struct{}{}
		if unit.Morale < 0 || unit.Morale > maxMorale ||
			unit.Strength <= 0 ||
			unit.RallyProgress < 0 ||
			!validState(unit.State) ||
			!finiteFloat(unit.X) || !finiteFloat(unit.Y) {
			return ErrBadSnapshot
		}
	}
	for _, unitID := range snap.Retired {
		if unitID == "" {
			return ErrBadSnapshot
		}
	}

	units := make(map[string]*unitRecord, len(snap.Units))
	for _, unit := range snap.Units {
		units[unit.ID] = &unitRecord{
			MoraleUnit: MoraleUnit{
				ID:            unit.ID,
				Morale:        unit.Morale,
				Strength:      unit.Strength,
				State:         unit.State,
				LeaderAlive:   unit.LeaderAlive,
				RallyProgress: unit.RallyProgress,
				X:             unit.X,
				Y:             unit.Y,
			},
			pendingLosses:      unit.PendingLosses,
			leaderDeathPending: unit.LeaderDeathPending,
		}
	}
	retired := make(map[string]struct{}, len(snap.Retired))
	for _, unitID := range snap.Retired {
		retired[unitID] = struct{}{}
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg = snap.Config
	a.tick = snap.Tick
	a.stats = snap.Stats
	a.units = units
	a.retired = retired
	return nil
}

func (a *MoraleRoutArbiter) countStateLocked(state string) int {
	count := 0
	for _, rec := range a.units {
		if rec.State == state {
			count++
		}
	}
	return count
}

func configLinesValid(cfg MoraleConfig) bool {
	return cfg.RoutThreshold >= 0 &&
		cfg.RoutThreshold < cfg.WaverThreshold &&
		cfg.WaverThreshold < cfg.HoldThreshold &&
		cfg.HoldThreshold <= maxMorale
}

func validState(state string) bool {
	switch state {
	case stateStable, stateWavering, stateRouting, stateRallying:
		return true
	default:
		return false
	}
}

func finiteFloat(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

// classifyState maps morale to the base band state.
func classifyState(morale int, cfg MoraleConfig) string {
	switch {
	case morale <= cfg.RoutThreshold:
		return stateRouting
	case morale < cfg.WaverThreshold:
		return stateWavering
	default:
		return stateStable
	}
}

func sortedUnitIDs(units map[string]*unitRecord) []string {
	ids := make([]string, 0, len(units))
	for unitID := range units {
		ids = append(ids, unitID)
	}
	sort.Strings(ids)
	return ids
}

// clampMoraleDelta bounds the net per-tick morale change to the configured
// loss downside and recovery upside.
func clampMoraleDelta(delta int, cfg MoraleConfig) int {
	if delta > cfg.MaxGainPerTick {
		delta = cfg.MaxGainPerTick
	}
	if delta < -cfg.MaxLossPerTick {
		delta = -cfg.MaxLossPerTick
	}
	return delta
}
