package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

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

const (
	snapshotMagic   = "gsb/batch62-go-game-av-01:tempo-map-scheduler"
	snapshotVersion = 1
)

// eventKey is the identity of a scheduled event: same tick, kind and sequence
// means the same event regardless of label or duration.
type eventKey struct {
	Tick     int64
	Kind     EventKind
	Sequence int
}

// snapshotPayload is the versioned, self-describing snapshot format.
type snapshotPayload struct {
	Magic           string          `json:"magic"`
	Version         int             `json:"version"`
	Config          TempoConfig     `json:"config"`
	Segments        []TempoSegment  `json:"segments"`
	Events          []TempoEvent    `json:"events"`
	NextBlock       int             `json:"next_block"`
	CachedBlocks    []BlockDelivery `json:"cached_blocks"`
	DeliveredSlices int             `json:"delivered_slices"`
	Overflow        int             `json:"overflow"`
}

// plannedSlice is an EventDelivery together with the block number it belongs
// to. A loop-crossing event expands into two planned slices.
type plannedSlice struct {
	block    int
	delivery EventDelivery
}

// loopInfo describes the loop region in accumulated sample coordinates.
type loopInfo struct {
	startPos int64
	endPos   int64
	length   int64
	blocks   int64 // ceil(length / BlockSamples): blocks per loop round
}

// TempoMapScheduler owns tempo segments, pending events and the block cursor.
// All state access is guarded by mu so registration, block advancement and
// snapshot/restore are safe under concurrent use.
type TempoMapScheduler struct {
	cfg TempoConfig
	mu  sync.Mutex

	// segments is sorted by StartTick ascending with unique starts. Each
	// segment governs ticks from its start up to the next segment start.
	segments []TempoSegment

	// events holds distinct registered events. A repeated identity keeps
	// the first registered content.
	events map[eventKey]TempoEvent

	// nextBlock is the block number the next advancement will produce. It is
	// always equal to len(cached).
	nextBlock int

	// cached[i] is the immutable first result for block i; repeated requests
	// for an already delivered block return this value without advancing.
	cached []BlockDelivery

	deliveredSlices int
	overflow        int
}

// NewTempoMapScheduler builds an empty scheduler from the given config.
func NewTempoMapScheduler(cfg TempoConfig) (*TempoMapScheduler, error) {
	if cfg.BlockSamples <= 0 {
		return nil, ErrInvalidRequest
	}
	if cfg.LoopEnabled && (cfg.LoopStartTick < 0 || cfg.LoopEndTick <= cfg.LoopStartTick) {
		return nil, ErrInvalidRequest
	}
	return &TempoMapScheduler{
		cfg:    cfg,
		events: make(map[eventKey]TempoEvent),
	}, nil
}

// Config returns the configuration the scheduler was built with.
func (s *TempoMapScheduler) Config() TempoConfig {
	return s.cfg
}

// AddSegment registers one tempo segment starting at startTick.
func (s *TempoMapScheduler) AddSegment(startTick, samplesPerTick int64) error {
	if startTick < 0 || samplesPerTick <= 0 {
		return ErrInvalidRequest
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	insertAt := sort.Search(len(s.segments), func(i int) bool {
		return s.segments[i].StartTick >= startTick
	})
	if insertAt < len(s.segments) && s.segments[insertAt].StartTick == startTick {
		return ErrSegmentExists
	}
	s.segments = append(s.segments, TempoSegment{})
	copy(s.segments[insertAt+1:], s.segments[insertAt:])
	s.segments[insertAt] = TempoSegment{StartTick: startTick, SamplesPerTick: samplesPerTick}
	return nil
}

// SegmentAt returns the tempo segment that governs tick. The segment whose
// start is the greatest start not exceeding tick wins, so a tick exactly on
// a segment boundary is interpreted with the new segment's rate.
func (s *TempoMapScheduler) SegmentAt(tick int64) (TempoSegment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	idx := s.segmentIndexLocked(tick)
	if idx < 0 {
		return TempoSegment{}, ErrSegmentMissing
	}
	return s.segments[idx], nil
}

// SamplePosition converts a logical tick to a sample position by accumulating
// the registered segments from tick 0.
func (s *TempoMapScheduler) SamplePosition(tick int64) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.samplePositionLocked(tick)
}

// ScheduleEvent registers one event, ignoring an identical re-registration.
func (s *TempoMapScheduler) ScheduleEvent(ev TempoEvent) error {
	if ev.Label == "" || ev.Tick < 0 || ev.DurationTicks < 0 || ev.Sequence < 0 {
		return ErrInvalidRequest
	}
	if ev.Kind != KindNote && ev.Kind != KindControl && ev.Kind != KindCue {
		return ErrInvalidRequest
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.cfg.LoopEnabled && (ev.Tick < s.cfg.LoopStartTick || ev.Tick > s.cfg.LoopEndTick) {
		return ErrInvalidRequest
	}

	key := eventKey{Tick: ev.Tick, Kind: ev.Kind, Sequence: ev.Sequence}
	if _, exists := s.events[key]; exists {
		// Same identity: keep the first content and report success.
		return nil
	}

	// A loop-crossing event may occupy at most two slices; its total sample
	// span must be strictly shorter than one loop length. The check needs the
	// tempo map; if the map is not ready yet the failure surfaces at delivery.
	if s.cfg.LoopEnabled {
		if duration, err := s.eventLengthLocked(ev); err == nil {
			if info, err := s.loopInfoLocked(); err == nil && duration >= info.length {
				return ErrInvalidRequest
			}
		}
	}

	s.events[key] = ev
	return nil
}

// Pending reports how many distinct events are scheduled.
func (s *TempoMapScheduler) Pending() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.events)
}

// NextBlock delivers the next sample block and advances the cursor by one.
// Concurrent callers each receive a distinct, strictly increasing block.
func (s *TempoMapScheduler) NextBlock() (BlockDelivery, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.advanceLocked()
}

// DeliverBlock delivers one specific block or repeats an already delivered
// one. Delivering a future block or a negative block number is an error.
func (s *TempoMapScheduler) DeliverBlock(block int) (BlockDelivery, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if block < 0 {
		return BlockDelivery{}, ErrBlockOutOfOrder
	}
	if block < len(s.cached) {
		return s.cached[block], nil
	}
	if block != s.nextBlock {
		return BlockDelivery{}, ErrBlockOutOfOrder
	}
	return s.advanceLocked()
}

// Stats reports the current scheduler counters.
func (s *TempoMapScheduler) Stats() TempoStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return TempoStats{
		Segments:        len(s.segments),
		Events:          len(s.events),
		DeliveredBlocks: len(s.cached),
		DeliveredSlices: s.deliveredSlices,
		Overflow:        s.overflow,
	}
}

// Reset clears events, the block cursor and counters but keeps segments and
// the configuration.
func (s *TempoMapScheduler) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.events = make(map[eventKey]TempoEvent)
	s.cached = nil
	s.nextBlock = 0
	s.deliveredSlices = 0
	s.overflow = 0
}

// Snapshot exports segments, events, the block cursor, the delivered cache
// and counters as a versioned JSON payload.
func (s *TempoMapScheduler) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	events := make([]TempoEvent, 0, len(s.events))
	for _, ev := range s.events {
		events = append(events, ev)
	}
	sort.Slice(events, func(i, j int) bool {
		return tempoEventLess(events[i], events[j])
	})

	payload := snapshotPayload{
		Magic:           snapshotMagic,
		Version:         snapshotVersion,
		Config:          s.cfg,
		Segments:        append([]TempoSegment(nil), s.segments...),
		Events:          events,
		NextBlock:       s.nextBlock,
		CachedBlocks:    append([]BlockDelivery(nil), s.cached...),
		DeliveredSlices: s.deliveredSlices,
		Overflow:        s.overflow,
	}
	return json.Marshal(payload)
}

// Restore replaces the scheduler state from a snapshot. Any unrecognized or
// malformed payload leaves the current state untouched.
func (s *TempoMapScheduler) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Magic != snapshotMagic || payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if payload.Config.BlockSamples <= 0 {
		return ErrBadSnapshot
	}
	if payload.Config.LoopEnabled &&
		(payload.Config.LoopStartTick < 0 || payload.Config.LoopEndTick <= payload.Config.LoopStartTick) {
		return ErrBadSnapshot
	}
	if payload.NextBlock < 0 || payload.NextBlock != len(payload.CachedBlocks) {
		return ErrBadSnapshot
	}
	if payload.DeliveredSlices < 0 || payload.Overflow < 0 {
		return ErrBadSnapshot
	}

	segments := append([]TempoSegment(nil), payload.Segments...)
	sort.Slice(segments, func(i, j int) bool {
		return segments[i].StartTick < segments[j].StartTick
	})
	seenStarts := make(map[int64]struct{}, len(segments))
	for _, seg := range segments {
		if seg.StartTick < 0 || seg.SamplesPerTick <= 0 {
			return ErrBadSnapshot
		}
		if _, dup := seenStarts[seg.StartTick]; dup {
			return ErrBadSnapshot
		}
		seenStarts[seg.StartTick] = struct{}{}
	}

	events := make(map[eventKey]TempoEvent, len(payload.Events))
	for _, ev := range payload.Events {
		if ev.Label == "" || ev.Tick < 0 || ev.DurationTicks < 0 || ev.Sequence < 0 {
			return ErrBadSnapshot
		}
		if ev.Kind != KindNote && ev.Kind != KindControl && ev.Kind != KindCue {
			return ErrBadSnapshot
		}
		key := eventKey{Tick: ev.Tick, Kind: ev.Kind, Sequence: ev.Sequence}
		if _, dup := events[key]; dup {
			return ErrBadSnapshot
		}
		events[key] = ev
	}
	for i, block := range payload.CachedBlocks {
		if block.Block != i {
			return ErrBadSnapshot
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	// The constructed configuration is immutable and stays with the receiver;
	// the snapshot's config is carried for validation and provenance.
	s.segments = segments
	s.events = events
	s.cached = payload.CachedBlocks
	s.nextBlock = payload.NextBlock
	s.deliveredSlices = payload.DeliveredSlices
	s.overflow = payload.Overflow
	return nil
}

// segmentIndexLocked returns the index of the last segment whose start is at
// or before tick, or -1 when no segment governs tick.
func (s *TempoMapScheduler) segmentIndexLocked(tick int64) int {
	if tick < 0 || len(s.segments) == 0 {
		return -1
	}
	firstAfter := sort.Search(len(s.segments), func(i int) bool {
		return s.segments[i].StartTick > tick
	})
	return firstAfter - 1
}

// samplePositionLocked accumulates samples from tick 0 up to tick using the
// segment rates. The result is continuous at segment starts and strictly
// increasing because every registered rate is positive.
func (s *TempoMapScheduler) samplePositionLocked(tick int64) (int64, error) {
	idx := s.segmentIndexLocked(tick)
	if idx < 0 {
		return 0, ErrSegmentMissing
	}

	var position int64
	for i := 0; i <= idx; i++ {
		segmentStart := s.segments[i].StartTick
		segmentEnd := tick
		if i < idx {
			segmentEnd = s.segments[i+1].StartTick
		}
		if segmentEnd > segmentStart {
			position += (segmentEnd - segmentStart) * s.segments[i].SamplesPerTick
		}
	}
	return position, nil
}

// eventLengthLocked converts an event's tick duration to samples through the
// tempo map.
func (s *TempoMapScheduler) eventLengthLocked(ev TempoEvent) (int64, error) {
	startPosition, err := s.samplePositionLocked(ev.Tick)
	if err != nil {
		return 0, err
	}
	endPosition, err := s.samplePositionLocked(ev.Tick + ev.DurationTicks)
	if err != nil {
		return 0, err
	}
	return endPosition - startPosition, nil
}

// loopInfoLocked accumulates the loop length from LoopStartTick to
// LoopEndTick and derives the number of blocks per round.
func (s *TempoMapScheduler) loopInfoLocked() (loopInfo, error) {
	startPos, err := s.samplePositionLocked(s.cfg.LoopStartTick)
	if err != nil {
		return loopInfo{}, err
	}
	endPos, err := s.samplePositionLocked(s.cfg.LoopEndTick)
	if err != nil {
		return loopInfo{}, err
	}
	length := endPos - startPos
	blockSamples := int64(s.cfg.BlockSamples)
	return loopInfo{
		startPos: startPos,
		endPos:   endPos,
		length:   length,
		blocks:   (length + blockSamples - 1) / blockSamples,
	}, nil
}

// blockGeometryLocked describes the sample window of global block n. In loop
// mode blocks are re-gridded per round: every round has ceil(L/BlockSamples)
// blocks and its final block is a short remainder block. Block numbers stay
// strictly continuous across rounds.
func (s *TempoMapScheduler) blockGeometryLocked(n int) (BlockDelivery, error) {
	blockSamples := int64(s.cfg.BlockSamples)
	if !s.cfg.LoopEnabled {
		return BlockDelivery{Block: n, SampleCount: s.cfg.BlockSamples, Wrapped: false}, nil
	}

	info, err := s.loopInfoLocked()
	if err != nil {
		return BlockDelivery{}, err
	}

	round := int64(n) / info.blocks
	withinRound := int64(n) % info.blocks
	localStart := withinRound * blockSamples
	localEnd := localStart + blockSamples
	if localEnd > info.length {
		localEnd = info.length
	}

	return BlockDelivery{
		Block:       n,
		SampleCount: int(localEnd - localStart),
		Wrapped:     round > 0,
	}, nil
}

// planSlicesLocked expands every registered event into the delivery slices
// that belong to the block stream, assigning each slice its block number.
func (s *TempoMapScheduler) planSlicesLocked() ([]plannedSlice, error) {
	keys := make([]eventKey, 0, len(s.events))
	for key := range s.events {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		return tempoEventLess(s.events[keys[i]], s.events[keys[j]])
	})

	if !s.cfg.LoopEnabled {
		blockSamples := int64(s.cfg.BlockSamples)
		planned := make([]plannedSlice, 0, len(keys))
		for _, key := range keys {
			ev := s.events[key]
			position, err := s.samplePositionLocked(ev.Tick)
			if err != nil {
				return nil, err
			}
			length, err := s.eventLengthLocked(ev)
			if err != nil {
				return nil, err
			}
			planned = append(planned, plannedSlice{
				block: int(position / blockSamples),
				delivery: EventDelivery{
					Event:          ev,
					SamplePosition: position,
					LengthSamples:  length,
				},
			})
		}
		return planned, nil
	}

	info, err := s.loopInfoLocked()
	if err != nil {
		return nil, err
	}
	blockSamples := int64(s.cfg.BlockSamples)
	planned := make([]plannedSlice, 0, len(keys)*2)

	for _, key := range keys {
		ev := s.events[key]
		position, err := s.samplePositionLocked(ev.Tick)
		if err != nil {
			return nil, err
		}
		length, err := s.eventLengthLocked(ev)
		if err != nil {
			return nil, err
		}

		localPosition := position - info.startPos

		// The whole sample span stays inside the loop region: one slice in
		// the round-zero block covering the event start.
		if position+length <= info.endPos {
			planned = append(planned, plannedSlice{
				block: int(localPosition / blockSamples),
				delivery: EventDelivery{
					Event:          ev,
					SamplePosition: position,
					LengthSamples:  length,
				},
			})
			continue
		}

		// The span crosses the loop end: cut the sample span at the loop
		// boundary. The tail stays in the event's start block; the head is
		// the remaining sample span replayed at the loop start and delivered
		// in the first block of the next round. The two lengths sum to the
		// original event length.
		tailLength := info.endPos - position
		headLength := length - tailLength

		if tailLength > 0 {
			planned = append(planned, plannedSlice{
				block: int(localPosition / blockSamples),
				delivery: EventDelivery{
					Event:          ev,
					SamplePosition: position,
					LengthSamples:  tailLength,
					Part:           "tail",
				},
			})
		}
		if headLength > 0 {
			planned = append(planned, plannedSlice{
				block: int(info.blocks),
				delivery: EventDelivery{
					Event:          ev,
					SamplePosition: info.startPos,
					LengthSamples:  headLength,
					Part:           "head",
				},
			})
		}
	}

	return planned, nil
}

// buildBlockLocked constructs the immutable first delivery for block n.
func (s *TempoMapScheduler) buildBlockLocked(n int) (BlockDelivery, error) {
	delivery, err := s.blockGeometryLocked(n)
	if err != nil {
		return BlockDelivery{}, err
	}

	planned, err := s.planSlicesLocked()
	if err != nil {
		return BlockDelivery{}, err
	}

	events := make([]EventDelivery, 0)
	for _, slice := range planned {
		if slice.block == n {
			events = append(events, slice.delivery)
		}
	}

	// Deterministic ordering: tick ascending, kind priority
	// Note < Control < Cue, then sequence ascending. Registration order and
	// goroutine arrival order never influence this result.
	sort.SliceStable(events, func(i, j int) bool {
		return tempoEventLess(events[i].Event, events[j].Event)
	})

	if s.cfg.MaxEventsPerBlock > 0 && len(events) > s.cfg.MaxEventsPerBlock {
		delivery.Overflow = len(events) - s.cfg.MaxEventsPerBlock
		events = events[:s.cfg.MaxEventsPerBlock]
	}
	delivery.Events = events
	return delivery, nil
}

// advanceLocked builds the next block, caches it as the first result and moves
// the cursor forward. Callers must hold s.mu.
func (s *TempoMapScheduler) advanceLocked() (BlockDelivery, error) {
	blockNumber := s.nextBlock
	delivery, err := s.buildBlockLocked(blockNumber)
	if err != nil {
		return BlockDelivery{}, err
	}
	s.cached = append(s.cached, delivery)
	s.nextBlock = blockNumber + 1
	s.deliveredSlices += len(delivery.Events)
	s.overflow += delivery.Overflow
	return delivery, nil
}

// tempoEventLess defines the canonical within-block ordering.
func tempoEventLess(a, b TempoEvent) bool {
	if a.Tick != b.Tick {
		return a.Tick < b.Tick
	}
	if a.Kind != b.Kind {
		return a.Kind < b.Kind
	}
	return a.Sequence < b.Sequence
}
