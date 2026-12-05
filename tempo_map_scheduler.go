package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering tempo segments, scheduling events and
// advancing sample blocks.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrSegmentExists   = errors.New("tempo segment already exists")
	ErrSegmentMissing  = errors.New("tempo segment missing")
	ErrBlockOutOfOrder = errors.New("block out of order")
	ErrBadSnapshot     = errors.New("malformed tempo snapshot")
)

// TempoConfig carries the block size, per-block event budget and loop range.
type TempoConfig struct {
	BlockSamples      int
	MaxEventsPerBlock int
	LoopEnabled       bool
	LoopStartTick     int64
	LoopEndTick       int64
}

// TempoSegment maps a logical tick range to a number of samples per tick.
type TempoSegment struct {
	StartTick      int64
	SamplesPerTick int64
}

// EventKind orders events that share the same tick.
type EventKind int

const (
	KindNote EventKind = iota
	KindControl
	KindCue
)

// TempoEvent is one scheduled musical event.
type TempoEvent struct {
	Tick          int64
	DurationTicks int64
	Kind          EventKind
	Sequence      int
	Label         string
}

// EventDelivery is one event slice placed into a sample block.
type EventDelivery struct {
	Event          TempoEvent
	SamplePosition int64
	LengthSamples  int64
	Part           string
}

// BlockDelivery reports the events placed into one sample block.
type BlockDelivery struct {
	Block       int
	SampleCount int
	Wrapped     bool
	Events      []EventDelivery
	Overflow    int
}

// TempoStats reports segment, event and block occupancy.
type TempoStats struct {
	Segments        int
	Events          int
	DeliveredBlocks int
	DeliveredSlices int
	Overflow        int
}

// TempoMapScheduler owns tempo segments, pending events and the block cursor.
type TempoMapScheduler struct {
	cfg TempoConfig
	mu  sync.Mutex
}

// NewTempoMapScheduler builds an empty scheduler from the given config.
func NewTempoMapScheduler(cfg TempoConfig) (*TempoMapScheduler, error) {
	return nil, errNotImplemented
}

// Config returns the configuration the scheduler was built with.
func (s *TempoMapScheduler) Config() TempoConfig {
	return TempoConfig{}
}

// AddSegment registers one tempo segment starting at startTick.
func (s *TempoMapScheduler) AddSegment(startTick, samplesPerTick int64) error {
	return errNotImplemented
}

// SegmentAt returns the tempo segment that governs tick.
func (s *TempoMapScheduler) SegmentAt(tick int64) (TempoSegment, error) {
	return TempoSegment{}, errNotImplemented
}

// SamplePosition converts a logical tick to a sample position.
func (s *TempoMapScheduler) SamplePosition(tick int64) (int64, error) {
	return 0, errNotImplemented
}

// ScheduleEvent registers one event, ignoring an identical re-registration.
func (s *TempoMapScheduler) ScheduleEvent(ev TempoEvent) error {
	return errNotImplemented
}

// Pending reports how many distinct events are scheduled.
func (s *TempoMapScheduler) Pending() int {
	return 0
}

// NextBlock delivers the next sample block.
func (s *TempoMapScheduler) NextBlock() (BlockDelivery, error) {
	return BlockDelivery{}, errNotImplemented
}

// DeliverBlock delivers one specific block or repeats an already delivered one.
func (s *TempoMapScheduler) DeliverBlock(block int) (BlockDelivery, error) {
	return BlockDelivery{}, errNotImplemented
}

// Stats reports the current scheduler counters.
func (s *TempoMapScheduler) Stats() TempoStats {
	return TempoStats{}
}

// Reset clears events, the block cursor and counters but keeps segments.
func (s *TempoMapScheduler) Reset() {}

// Snapshot exports segments, events, cursor, delivered cache and counters.
func (s *TempoMapScheduler) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the scheduler state from a snapshot.
func (s *TempoMapScheduler) Restore(data []byte) error {
	return errNotImplemented
}
