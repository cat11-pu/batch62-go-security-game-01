package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while seeding, marking and updating the probe grid.
var (
	ErrInvalidRequest  = errors.New("invalid probe grid request")
	ErrProbeOutOfRange = errors.New("probe coordinate out of range")
	ErrBadSnapshot     = errors.New("malformed probe grid snapshot")
)

// ProbeState is the state of one probe cell.
type ProbeState string

// Probe cell states.
const (
	ProbeClean   ProbeState = "clean"
	ProbeDirty   ProbeState = "dirty"
	ProbeUpdated ProbeState = "updated"
)

// GridCoord is one cell coordinate in the probe grid.
type GridCoord struct {
	X, Y, Z int
}

// ProbeCell is the exported view of one probe cell.
type ProbeCell struct {
	Coord   GridCoord
	Value   float64
	State   ProbeState
	Version uint64
}

// ProbeGridConfig carries the grid size and the per-frame update bound. A
// non-positive budget means no bound.
type ProbeGridConfig struct {
	SizeX, SizeY, SizeZ int
	BudgetPerFrame      int
}

// ProbeUpdateResult reports what one frame updated.
type ProbeUpdateResult struct {
	Frame          uint32
	Updated        int
	RemainingDirty int
	FirstUpdated   GridCoord
	LastUpdated    GridCoord
	Complete       bool
}

// ProbeStats reports grid occupancy.
type ProbeStats struct {
	Cells   int
	Dirty   int
	Updated int
	Frames  uint32
}

// LightProbeGridUpdater owns probe values, dirty marks and frame counters.
type LightProbeGridUpdater struct {
	cfg ProbeGridConfig
	mu  sync.Mutex
}

// NewLightProbeGridUpdater builds an empty grid with the given size.
func NewLightProbeGridUpdater(cfg ProbeGridConfig) *LightProbeGridUpdater {
	return &LightProbeGridUpdater{cfg: cfg}
}

// Config returns the grid configuration.
func (u *LightProbeGridUpdater) Config() ProbeGridConfig {
	return u.cfg
}

// Seed writes one probe value without changing its dirty state.
func (u *LightProbeGridUpdater) Seed(x, y, z int, value float64) error {
	return errNotImplemented
}

// MarkDirty marks one cell and its in-grid orthogonal neighbors dirty.
func (u *LightProbeGridUpdater) MarkDirty(x, y, z int) error {
	return errNotImplemented
}

// MarkRegion marks a closed box of cells dirty.
func (u *LightProbeGridUpdater) MarkRegion(lo, hi GridCoord) error {
	return errNotImplemented
}

// UpdateFrame processes dirty cells in ascending Z, Y, X order up to the frame
// budget.
func (u *LightProbeGridUpdater) UpdateFrame() (ProbeUpdateResult, error) {
	return ProbeUpdateResult{}, errNotImplemented
}

// CellAt returns one probe cell.
func (u *LightProbeGridUpdater) CellAt(x, y, z int) (ProbeCell, error) {
	return ProbeCell{}, errNotImplemented
}

// DirtyCount returns the number of dirty cells.
func (u *LightProbeGridUpdater) DirtyCount() int {
	return 0
}

// Frame returns the number of completed update frames.
func (u *LightProbeGridUpdater) Frame() uint32 {
	return 0
}

// Stats reports cell counts and frame count.
func (u *LightProbeGridUpdater) Stats() ProbeStats {
	return ProbeStats{}
}

// Snapshot exports sizes, values, states, versions and frame count.
func (u *LightProbeGridUpdater) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the grid state from a snapshot.
func (u *LightProbeGridUpdater) Restore(data []byte) error {
	return errNotImplemented
}
