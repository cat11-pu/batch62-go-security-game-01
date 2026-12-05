package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
)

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

const (
	snapshotMagic   = "gsb/batch62-go-game-render-09#indirect-draw-compactor"
	snapshotVersion = 1
)

// snapshotPayload is the versioned, self-contained state exported by
// Snapshot and consumed by Restore.
type snapshotPayload struct {
	Magic    string        `json:"magic"`
	Version  int           `json:"version"`
	Frame    uint32        `json:"frame"`
	Config   DrawConfig    `json:"config"`
	Marks    []bool        `json:"marks"`
	Segments []DrawSegment `json:"segments"`
	Stats    DrawStats     `json:"stats"`
	Sealed   bool          `json:"sealed"`
	Result   *DrawFrame    `json:"result,omitempty"`
}

// IndirectDrawCompactor owns the current frame visibility marks and the last
// sealed segment table.
type IndirectDrawCompactor struct {
	cfg DrawConfig
	mu  sync.Mutex

	frame    uint32
	marks    []bool
	segments []DrawSegment
	stats    DrawStats

	sealed      bool
	sealedFrame DrawFrame
}

// NewIndirectDrawCompactor builds an empty compactor.
func NewIndirectDrawCompactor(cfg DrawConfig) *IndirectDrawCompactor {
	c := &IndirectDrawCompactor{cfg: cfg}
	if cfg.MaxInstances > 0 {
		c.marks = make([]bool, cfg.MaxInstances)
	}
	return c
}

// Config returns the compactor configuration.
func (c *IndirectDrawCompactor) Config() DrawConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

// BeginFrame starts a new frame and clears the previous visibility marks and
// sealed segment table while keeping cumulative statistics.
func (c *IndirectDrawCompactor) BeginFrame() {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.frame++
	if c.cfg.MaxInstances > 0 {
		c.marks = make([]bool, c.cfg.MaxInstances)
	} else {
		c.marks = nil
	}
	c.segments = nil
	c.sealed = false
	c.sealedFrame = DrawFrame{}
}

// SetVisible sets the visibility mark of one instance. Repeated writes to the
// same index overwrite the previous mark.
func (c *IndirectDrawCompactor) SetVisible(index int, visible bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if index < 0 || index >= c.cfg.MaxInstances {
		return ErrInstanceOutOfRange
	}
	if len(c.marks) != c.cfg.MaxInstances {
		c.marks = make([]bool, c.cfg.MaxInstances)
	}
	c.marks[index] = visible
	return nil
}

// VisibleCount returns the number of instances marked visible in the current
// frame.
func (c *IndirectDrawCompactor) VisibleCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	count := 0
	for _, visible := range c.marks {
		if visible {
			count++
		}
	}
	return count
}

// Compact turns consecutive visible marks into atomic parameter segments and
// seals the frame. Repeated calls for the same frame return the cached result
// and do not accumulate statistics again.
func (c *IndirectDrawCompactor) Compact() (DrawFrame, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.cfg.MaxInstances <= 0 {
		return DrawFrame{}, ErrInvalidRequest
	}

	// A compactor used without an explicit BeginFrame still seals its first
	// frame as frame number one.
	if c.frame == 0 {
		c.frame = 1
	}

	if c.sealed {
		return cloneDrawFrame(c.sealedFrame), nil
	}

	runs := c.collectRunsLocked()
	visibleTotal := 0
	for _, visible := range c.marks {
		if visible {
			visibleTotal++
		}
	}

	committed := make([]DrawSegment, 0, len(runs))
	committedInstances := 0
	for _, run := range runs {
		if c.cfg.MaxSegments > 0 && len(committed) >= c.cfg.MaxSegments {
			break
		}
		if c.cfg.MaxInstancesPerFrame > 0 && committedInstances+run.Count > c.cfg.MaxInstancesPerFrame {
			break
		}
		committed = append(committed, run)
		committedInstances += run.Count
	}

	frame := DrawFrame{
		Frame:            c.frame,
		Segments:         cloneDrawSegments(committed),
		Instances:        committedInstances,
		DroppedInstances: visibleTotal - committedInstances,
		Sealed:           true,
	}

	c.sealed = true
	c.sealedFrame = cloneDrawFrame(frame)
	c.segments = cloneDrawSegments(frame.Segments)

	c.stats.Frames++
	c.stats.LastSegments = len(frame.Segments)
	c.stats.LastInstances = frame.Instances
	c.stats.Dropped += frame.DroppedInstances

	return cloneDrawFrame(frame), nil
}

// Segments returns the last sealed segment table as an independent copy.
func (c *IndirectDrawCompactor) Segments() []DrawSegment {
	c.mu.Lock()
	defer c.mu.Unlock()
	return cloneDrawSegments(c.segments)
}

// Frame returns the current frame number.
func (c *IndirectDrawCompactor) Frame() uint32 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.frame
}

// Stats reports compacted frame counters.
func (c *IndirectDrawCompactor) Stats() DrawStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stats
}

// Snapshot exports the frame number, visible marks, last segment table and
// cumulative statistics.
func (c *IndirectDrawCompactor) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	payload := snapshotPayload{
		Magic:    snapshotMagic,
		Version:  snapshotVersion,
		Frame:    c.frame,
		Config:   c.cfg,
		Marks:    append([]bool(nil), c.marks...),
		Segments: cloneDrawSegments(c.segments),
		Stats:    c.stats,
		Sealed:   c.sealed,
	}
	if c.sealed {
		result := cloneDrawFrame(c.sealedFrame)
		payload.Result = &result
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode draw snapshot: %w", ErrBadSnapshot)
	}
	return data, nil
}

// Restore replaces the compactor state from a snapshot. Any malformed payload
// returns ErrBadSnapshot and leaves the current state untouched.
func (c *IndirectDrawCompactor) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return fmt.Errorf("%w: decode snapshot: %v", ErrBadSnapshot, err)
	}
	if payload.Magic != snapshotMagic || payload.Version != snapshotVersion {
		return fmt.Errorf("%w: unsupported snapshot header", ErrBadSnapshot)
	}
	if payload.Config.MaxInstances > 0 && len(payload.Marks) != payload.Config.MaxInstances {
		return fmt.Errorf("%w: visible mark length does not match instance range", ErrBadSnapshot)
	}
	if payload.Sealed && payload.Result == nil {
		return fmt.Errorf("%w: sealed frame result is missing", ErrBadSnapshot)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.cfg = payload.Config
	c.frame = payload.Frame
	c.marks = append([]bool(nil), payload.Marks...)
	c.stats = payload.Stats
	c.sealed = payload.Sealed
	if payload.Sealed {
		c.sealedFrame = cloneDrawFrame(*payload.Result)
		c.segments = cloneDrawSegments(c.sealedFrame.Segments)
	} else {
		c.sealedFrame = DrawFrame{}
		c.segments = cloneDrawSegments(payload.Segments)
	}
	return nil
}

// collectRunsLocked scans marks in ascending index order and returns each
// maximal contiguous visible run as one segment.
func (c *IndirectDrawCompactor) collectRunsLocked() []DrawSegment {
	runs := make([]DrawSegment, 0)
	limit := c.cfg.MaxInstances
	for index := 0; index < limit; {
		if index >= len(c.marks) || !c.marks[index] {
			index++
			continue
		}
		first := index
		for index < limit && (index >= len(c.marks) || c.marks[index]) {
			index++
		}
		runs = append(runs, DrawSegment{First: first, Count: index - first})
	}
	return runs
}

func cloneDrawSegments(segments []DrawSegment) []DrawSegment {
	if len(segments) == 0 {
		return nil
	}
	cloned := make([]DrawSegment, len(segments))
	copy(cloned, segments)
	return cloned
}

func cloneDrawFrame(frame DrawFrame) DrawFrame {
	frame.Segments = cloneDrawSegments(frame.Segments)
	return frame
}
