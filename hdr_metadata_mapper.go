package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering segments and planning display modes.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrSegmentOrder   = errors.New("segment out of order")
	ErrSegmentMissing = errors.New("segment missing")
	ErrBadSnapshot    = errors.New("malformed hdr snapshot")
)

// HdrConfig carries the target display peak and the tone mapping gain floor.
type HdrConfig struct {
	TargetPeakNits  int
	MinGainPermille int
}

// HdrSegment is one contiguous part of the program with its static metadata.
type HdrSegment struct {
	Index            int
	StartFrame       int
	FrameCount       int
	HasMetadata      bool
	MasteringMinNits int
	MasteringMaxNits int
	ContentMaxNits   int
}

// DisplayMode is the output mode chosen for one segment.
type DisplayMode int

const (
	ModePassthrough DisplayMode = iota
	ModeToneMap
	ModeSdrFallback
)

// SegmentPlan records the mode, gain and reason for one segment.
type SegmentPlan struct {
	Segment        int
	Mode           DisplayMode
	TargetPeakNits int
	GainPermille   int
	Reason         string
}

// HdrStats reports planned segments by mode and boundary switches.
type HdrStats struct {
	Segments    int
	Passthrough int
	ToneMapped  int
	Fallback    int
	Switches    int
}

// HdrMetadataMapper owns segment metadata, target capability and the planned
// mode sequence.
type HdrMetadataMapper struct {
	cfg HdrConfig
	mu  sync.Mutex
}

// NewHdrMetadataMapper builds an empty mapper from the given config.
func NewHdrMetadataMapper(cfg HdrConfig) (*HdrMetadataMapper, error) {
	return nil, errNotImplemented
}

// Config returns the configuration the mapper was built with.
func (m *HdrMetadataMapper) Config() HdrConfig {
	return HdrConfig{}
}

// RegisterSegment appends one contiguous segment to the program.
func (m *HdrMetadataMapper) RegisterSegment(segment HdrSegment) error {
	return errNotImplemented
}

// Segment returns one registered segment.
func (m *HdrMetadataMapper) Segment(index int) (HdrSegment, bool) {
	return HdrSegment{}, false
}

// PlanSegment decides the output mode for the next unplanned segment.
func (m *HdrMetadataMapper) PlanSegment(index int) (SegmentPlan, error) {
	return SegmentPlan{}, errNotImplemented
}

// PlanRange plans a contiguous segment range atomically.
func (m *HdrMetadataMapper) PlanRange(from, to int) ([]SegmentPlan, error) {
	return nil, errNotImplemented
}

// SetTargetPeak updates the target display peak used by later segments.
func (m *HdrMetadataMapper) SetTargetPeak(nits int) error {
	return errNotImplemented
}

// CurrentMode returns the mode of the last planned segment.
func (m *HdrMetadataMapper) CurrentMode() DisplayMode {
	return ModePassthrough
}

// Stats reports planned segments by mode and boundary switches.
func (m *HdrMetadataMapper) Stats() HdrStats {
	return HdrStats{}
}

// Reset clears segments, plans and counters but keeps the configuration.
func (m *HdrMetadataMapper) Reset() {}

// Snapshot exports segments, plans, current mode, target peak and counters.
func (m *HdrMetadataMapper) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the mapper state from a snapshot.
func (m *HdrMetadataMapper) Restore(data []byte) error {
	return errNotImplemented
}
