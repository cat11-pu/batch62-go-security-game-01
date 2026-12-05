package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// TrapFieldWarden owns the trap field, the arming schedule and the trigger
// scan.
type TrapFieldWarden struct {
	cfg TrapConfig
	mu  sync.Mutex
}

// NewTrapFieldWarden builds an empty trap field with the given limits.
func NewTrapFieldWarden(cfg TrapConfig) *TrapFieldWarden {
	return &TrapFieldWarden{cfg: cfg}
}

// Config returns the limits the warden was built with.
func (w *TrapFieldWarden) Config() TrapConfig {
	return w.cfg
}

// PlaceTrap adds one trap in the unarmed state.
func (w *TrapFieldWarden) PlaceTrap(spec TrapSpec) (TrapState, error) {
	return TrapState{}, errNotImplemented
}

// DisarmTrap removes one unarmed trap and reports whether the slot was
// refunded.
func (w *TrapFieldWarden) DisarmTrap(trapID string) (bool, error) {
	return false, errNotImplemented
}

// SetTargetPosition records or moves one target in the field.
func (w *TrapFieldWarden) SetTargetPosition(targetID string, x, y float64) error {
	return errNotImplemented
}

// RemoveTarget removes one target from the field.
func (w *TrapFieldWarden) RemoveTarget(targetID string) error {
	return errNotImplemented
}

// SetOwnerPresence records whether one owner is still present in the field.
func (w *TrapFieldWarden) SetOwnerPresence(ownerID string, present bool) error {
	return errNotImplemented
}

// AdvanceTick advances one logical tick, expires, arms and scans traps.
func (w *TrapFieldWarden) AdvanceTick() (TrapTickReport, error) {
	return TrapTickReport{}, errNotImplemented
}

// Trap returns one trap by identifier.
func (w *TrapFieldWarden) Trap(trapID string) (TrapState, bool) {
	return TrapState{}, false
}

// Traps returns every known trap ordered by identifier.
func (w *TrapFieldWarden) Traps() []TrapState {
	return nil
}

// Stats reports the accumulated counters.
func (w *TrapFieldWarden) Stats() TrapStats {
	return TrapStats{}
}

// Export serialises traps, targets, presence, entry frames and counters.
func (w *TrapFieldWarden) Export() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole warden state from an exported snapshot.
func (w *TrapFieldWarden) Restore(data []byte) error {
	return errNotImplemented
}
