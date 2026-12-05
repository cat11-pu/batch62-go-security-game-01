package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering units, submitting orders and advancing
// crowd frames.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrEntityExists   = errors.New("unit already registered")
	ErrEntityNotFound = errors.New("unit not found")
	ErrFrameOrder     = errors.New("frame order violation")
	ErrNotResolved    = errors.New("frame not resolved")
	ErrBadSnapshot    = errors.New("malformed crowd snapshot")
)

// CrowdConfig carries the per-frame budgets used by the arbiter. A
// non-positive pair or request budget means no bound.
type CrowdConfig struct {
	MaxPairsPerFrame    int
	MaxRequestsPerFrame int
	MaxStep             int
	DeadlockFrames      int
	SeparationGap       int
	ContactRange        int
}

// CrowdEntity is one unit that can request displacement.
type CrowdEntity struct {
	ID    string
	Power int
	X     int
	Y     int
}

// CrowdPoint is a persisted grid position.
type CrowdPoint struct {
	X int
	Y int
}

// CrowdRequest is one displacement order for one frame.
type CrowdRequest struct {
	Frame    int
	EntityID string
	DX       int
	DY       int
}

// CrowdMove is the resolved displacement of one unit in one frame.
type CrowdMove struct {
	EntityID string
	DX       int
	DY       int
	Halted   bool
	Forced   bool
	Deferred bool
}

// FrameOutcome reports the resolved moves of one frame.
type FrameOutcome struct {
	Frame         int
	Moves         []CrowdMove
	Deferred      int
	Halted        int
	Forced        int
	PairsExamined int
}

// CrowdStats reports registered units and aggregated frame counters.
type CrowdStats struct {
	Entities          int
	ResolvedFrames    int
	CommittedFrames   int
	TotalMoves        int
	HaltedMoves       int
	ForcedSeparations int
	PendingRequests   int
}

// CrowdAvoidanceArbiter owns units, per-frame orders and the avoidance
// arbitration between neighbouring units.
type CrowdAvoidanceArbiter struct {
	cfg CrowdConfig
	mu  sync.Mutex
}

// NewCrowdAvoidanceArbiter builds an empty arbiter with the given budgets.
func NewCrowdAvoidanceArbiter(cfg CrowdConfig) *CrowdAvoidanceArbiter {
	return &CrowdAvoidanceArbiter{cfg: cfg}
}

// Config returns the budgets the arbiter was built with.
func (a *CrowdAvoidanceArbiter) Config() CrowdConfig {
	return a.cfg
}

// Register adds one unit at its starting position.
func (a *CrowdAvoidanceArbiter) Register(entity CrowdEntity) error {
	return errNotImplemented
}

// Remove deletes one unit and drops its pending orders.
func (a *CrowdAvoidanceArbiter) Remove(id string) error {
	return errNotImplemented
}

// Submit records one displacement order. Orders for the same unit and frame
// keep only the first accepted displacement.
func (a *CrowdAvoidanceArbiter) Submit(req CrowdRequest) error {
	return errNotImplemented
}

// Resolve computes the expected displacement of every unit for one frame
// without changing persisted positions.
func (a *CrowdAvoidanceArbiter) Resolve(frame int) (FrameOutcome, error) {
	return FrameOutcome{}, errNotImplemented
}

// Commit applies the resolved outcome of one frame to persisted positions.
func (a *CrowdAvoidanceArbiter) Commit(frame int) error {
	return errNotImplemented
}

// Position returns the persisted position of one unit.
func (a *CrowdAvoidanceArbiter) Position(id string) (CrowdPoint, bool) {
	return CrowdPoint{}, false
}

// Entity returns the registered unit without its live position.
func (a *CrowdAvoidanceArbiter) Entity(id string) (CrowdEntity, bool) {
	return CrowdEntity{}, false
}

// Pending reports how many orders wait for one frame.
func (a *CrowdAvoidanceArbiter) Pending(frame int) int {
	return 0
}

// Stats reports registered units and aggregated frame counters.
func (a *CrowdAvoidanceArbiter) Stats() CrowdStats {
	return CrowdStats{}
}

// Snapshot exports units, pending orders, frame cursor and deadlock counters.
func (a *CrowdAvoidanceArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *CrowdAvoidanceArbiter) Restore(data []byte) error {
	return errNotImplemented
}
