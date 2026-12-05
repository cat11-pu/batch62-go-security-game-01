package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while marking visibility and compacting draw parameters.
var (
	ErrInvalidRequest     = errors.New("invalid draw request")
	ErrInstanceOutOfRange = errors.New("instance index out of range")
	ErrBadSnapshot        = errors.New("malformed draw snapshot")
)

// DrawConfig carries the instance range and the two segment budgets. A
// non-positive segment bound means no bound.
type DrawConfig struct {
	MaxInstances         int
	MaxSegments          int
	MaxInstancesPerFrame int
}

// DrawSegment describes one contiguous visible run by its first instance and
// its instance count.
type DrawSegment struct {
	First int
	Count int
}

// DrawFrame is the sealed result of one frame.
type DrawFrame struct {
	Frame            uint32
	Segments         []DrawSegment
	Instances        int
	DroppedInstances int
	Sealed           bool
}

// DrawStats reports compacted frames.
type DrawStats struct {
	Frames        uint32
	LastSegments  int
	LastInstances int
	Dropped       int
}

// IndirectDrawCompactor owns the current frame visibility marks and the last
// sealed segment table.
type IndirectDrawCompactor struct {
	cfg DrawConfig
	mu  sync.Mutex
}

// NewIndirectDrawCompactor builds an empty compactor.
func NewIndirectDrawCompactor(cfg DrawConfig) *IndirectDrawCompactor {
	return &IndirectDrawCompactor{cfg: cfg}
}

// Config returns the compactor configuration.
func (c *IndirectDrawCompactor) Config() DrawConfig {
	return c.cfg
}

// BeginFrame starts a new frame and clears the previous visibility marks.
func (c *IndirectDrawCompactor) BeginFrame() {
}

// SetVisible sets the visibility mark of one instance.
func (c *IndirectDrawCompactor) SetVisible(index int, visible bool) error {
	return errNotImplemented
}

// VisibleCount returns the number of instances marked visible in the current
// frame.
func (c *IndirectDrawCompactor) VisibleCount() int {
	return 0
}

// Compact turns consecutive visible marks into parameter segments and seals
// the frame.
func (c *IndirectDrawCompactor) Compact() (DrawFrame, error) {
	return DrawFrame{}, errNotImplemented
}

// Segments returns the last sealed segment table.
func (c *IndirectDrawCompactor) Segments() []DrawSegment {
	return nil
}

// Frame returns the current frame number.
func (c *IndirectDrawCompactor) Frame() uint32 {
	return 0
}

// Stats reports compacted frame counters.
func (c *IndirectDrawCompactor) Stats() DrawStats {
	return DrawStats{}
}

// Snapshot exports the frame number, visible marks, last result and counters.
func (c *IndirectDrawCompactor) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the compactor state from a snapshot.
func (c *IndirectDrawCompactor) Restore(data []byte) error {
	return errNotImplemented
}
