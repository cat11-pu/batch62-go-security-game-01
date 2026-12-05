package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while buffering snapshots and sampling the render clock.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrInvalidConfig   = errors.New("invalid interpolation config")
	ErrInvalidSnapshot = errors.New("invalid snapshot")
	ErrTickExists      = errors.New("snapshot tick already exists")
	ErrTickRegression  = errors.New("snapshot tick regression")
	ErrBufferBudget    = errors.New("snapshot buffer budget exhausted")
	ErrNoSnapshot      = errors.New("no snapshot buffered")
	ErrBadSnapshot     = errors.New("malformed interpolation snapshot")
)

// InterpolationConfig carries the render delay, the extrapolation budget, the
// snapshot buffer bound and the single-tick displacement bound.
type InterpolationConfig struct {
	RenderDelayTicks      int
	MaxExtrapolationTicks int
	MaxSnapshots          int
	MaxStepPerTick        float64
}

// PeerSnapshot is one authoritative position keyed by a logical tick.
type PeerSnapshot struct {
	Tick int
	X    float64
	Y    float64
}

// RenderSample is one sampled position on the render timeline.
type RenderSample struct {
	Tick       int
	X          float64
	Y          float64
	Mode       string
	SourceTick int
}

// InterpolationStats reports submission and sampling counters.
type InterpolationStats struct {
	Submitted    int
	Accepted     int
	Rejected     int
	Dropped      int
	Extrapolated int
	Frozen       int
	Teleports    int
	Samples      int
}

// SnapshotInterpolationArbiter owns the tick-ordered snapshot buffer and the
// render sampling clock.
type SnapshotInterpolationArbiter struct {
	cfg InterpolationConfig
	mu  sync.Mutex
}

// NewSnapshotInterpolationArbiter builds an empty arbiter with the given
// interpolation limits.
func NewSnapshotInterpolationArbiter(cfg InterpolationConfig) *SnapshotInterpolationArbiter {
	return &SnapshotInterpolationArbiter{cfg: cfg}
}

// Config returns the limits the arbiter was built with.
func (a *SnapshotInterpolationArbiter) Config() InterpolationConfig {
	return a.cfg
}

// SubmitSnapshot appends one authoritative snapshot. Snapshots must arrive in
// strictly increasing tick order and a repeated tick keeps the first one.
func (a *SnapshotInterpolationArbiter) SubmitSnapshot(tick int, x, y float64) error {
	return errNotImplemented
}

// Latest returns the newest buffered snapshot.
func (a *SnapshotInterpolationArbiter) Latest() (PeerSnapshot, bool) {
	return PeerSnapshot{}, false
}

// Buffered reports how many snapshots are currently buffered.
func (a *SnapshotInterpolationArbiter) Buffered() int {
	return 0
}

// SampleAt samples the peer position at one render tick, applying the fixed
// render delay.
func (a *SnapshotInterpolationArbiter) SampleAt(renderTick int) (RenderSample, error) {
	return RenderSample{}, errNotImplemented
}

// AdvanceRender advances the render clock by one frame and samples it.
func (a *SnapshotInterpolationArbiter) AdvanceRender() (RenderSample, error) {
	return RenderSample{}, errNotImplemented
}

// Reset clears the buffer, the render clock and all counters.
func (a *SnapshotInterpolationArbiter) Reset() error {
	return errNotImplemented
}

// Stats reports the accumulated counters.
func (a *SnapshotInterpolationArbiter) Stats() InterpolationStats {
	return InterpolationStats{}
}

// Export serialises the buffer, the render clock, the freeze state and the
// counters.
func (a *SnapshotInterpolationArbiter) Export() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from an exported snapshot.
func (a *SnapshotInterpolationArbiter) Restore(data []byte) error {
	return errNotImplemented
}
