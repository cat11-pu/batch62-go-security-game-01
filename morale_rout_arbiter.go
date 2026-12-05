package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
}

// NewMoraleRoutArbiter builds an empty arbiter with the given limits.
func NewMoraleRoutArbiter(cfg MoraleConfig) *MoraleRoutArbiter {
	return &MoraleRoutArbiter{cfg: cfg}
}

// Config returns the limits the arbiter was built with.
func (a *MoraleRoutArbiter) Config() MoraleConfig {
	return a.cfg
}

// RegisterUnit adds one unit with its initial morale and strength.
func (a *MoraleRoutArbiter) RegisterUnit(spec MoraleUnitSpec) error {
	return errNotImplemented
}

// RemoveUnit removes one registered unit.
func (a *MoraleRoutArbiter) RemoveUnit(unitID string) error {
	return errNotImplemented
}

// SetLeaderAlive switches the leader state of one unit.
func (a *MoraleRoutArbiter) SetLeaderAlive(unitID string, alive bool) error {
	return errNotImplemented
}

// ApplyCasualties records losses for one unit and its morale effect.
func (a *MoraleRoutArbiter) ApplyCasualties(unitID string, losses int) error {
	return errNotImplemented
}

// SetRallyPoint records the rally position of one unit.
func (a *MoraleRoutArbiter) SetRallyPoint(unitID string, x, y float64) error {
	return errNotImplemented
}

// IssueCommand accepts or rejects one command for one unit.
func (a *MoraleRoutArbiter) IssueCommand(unitID string, command string) error {
	return errNotImplemented
}

// AdvanceTick settles morale, transitions and removals for one tick.
func (a *MoraleRoutArbiter) AdvanceTick() (MoraleTickReport, error) {
	return MoraleTickReport{}, errNotImplemented
}

// Unit returns one unit by identifier.
func (a *MoraleRoutArbiter) Unit(unitID string) (MoraleUnit, bool) {
	return MoraleUnit{}, false
}

// Stats reports the accumulated counters.
func (a *MoraleRoutArbiter) Stats() MoraleStats {
	return MoraleStats{}
}

// Export serialises units, morale, strength, states and counters.
func (a *MoraleRoutArbiter) Export() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from an exported snapshot.
func (a *MoraleRoutArbiter) Restore(data []byte) error {
	return errNotImplemented
}
