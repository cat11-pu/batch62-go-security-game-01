package task

import (
	"encoding/json"
	"errors"
	"sync"
)

// Errors reported while registering segments and planning display modes.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrSegmentOrder   = errors.New("segment out of order")
	ErrSegmentMissing = errors.New("segment missing")
	ErrBadSnapshot    = errors.New("malformed hdr snapshot")
)

// Reasons recorded alongside every planned mode. Each plan carries its own
// reason so the mode sequence can be explained during replay.
const (
	reasonPassthrough     = "passthrough: target peak at or above content max"
	reasonToneMap         = "tone mapping: target peak below content max"
	reasonMissingMetadata = "missing metadata: fallback to standard dynamic range"
	reasonGainBudget      = "gain budget: mapped gain below minimum permille"
)

const (
	unityGainPermille = 1000
	snapshotFormat    = "hdr-metadata-mapper"
	snapshotVersion   = 1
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

// snapshotPayload is the on-disk representation of the mapper state.
type snapshotPayload struct {
	Format      string        `json:"format"`
	Version     int           `json:"version"`
	Config      HdrConfig     `json:"config"`
	Segments    []HdrSegment  `json:"segments"`
	Plans       []SegmentPlan `json:"plans"`
	CurrentMode DisplayMode   `json:"current_mode"`
	Stats       HdrStats      `json:"stats"`
}

// HdrMetadataMapper owns segment metadata, target capability and the planned
// mode sequence.
type HdrMetadataMapper struct {
	cfg         HdrConfig
	mu          sync.Mutex
	segments    []HdrSegment
	plans       []SegmentPlan
	currentMode DisplayMode
	stats       HdrStats
}

// NewHdrMetadataMapper builds an empty mapper from the given config.
func NewHdrMetadataMapper(cfg HdrConfig) (*HdrMetadataMapper, error) {
	if cfg.TargetPeakNits <= 0 || cfg.MinGainPermille < 1 || cfg.MinGainPermille > 1000 {
		return nil, ErrInvalidRequest
	}
	return &HdrMetadataMapper{cfg: cfg}, nil
}

// Config returns the configuration the mapper was built with.
func (m *HdrMetadataMapper) Config() HdrConfig {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

// RegisterSegment appends one contiguous segment to the program.
func (m *HdrMetadataMapper) RegisterSegment(segment HdrSegment) error {
	if segment.FrameCount <= 0 {
		return ErrInvalidRequest
	}
	if segment.HasMetadata {
		if segment.MasteringMinNits <= 0 ||
			segment.MasteringMaxNits < segment.MasteringMinNits ||
			segment.ContentMaxNits <= 0 ||
			segment.ContentMaxNits > segment.MasteringMaxNits {
			return ErrInvalidRequest
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	wantIndex := len(m.segments)
	if segment.Index != wantIndex {
		return ErrSegmentOrder
	}
	if wantIndex == 0 {
		if segment.StartFrame < 0 {
			return ErrSegmentOrder
		}
	} else {
		prev := m.segments[wantIndex-1]
		if segment.StartFrame != prev.StartFrame+prev.FrameCount {
			return ErrSegmentOrder
		}
	}

	m.segments = append(m.segments, segment)
	return nil
}

// Segment returns one registered segment.
func (m *HdrMetadataMapper) Segment(index int) (HdrSegment, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if index < 0 || index >= len(m.segments) {
		return HdrSegment{}, false
	}
	return m.segments[index], true
}

// PlanSegment decides the output mode for the next unplanned segment.
func (m *HdrMetadataMapper) PlanSegment(index int) (SegmentPlan, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if index < 0 || index >= len(m.segments) {
		return SegmentPlan{}, ErrSegmentMissing
	}
	if index < len(m.plans) {
		return m.plans[index], nil
	}
	if index != len(m.plans) {
		return SegmentPlan{}, ErrSegmentOrder
	}

	plan := m.decide(m.segments[index])
	m.commit(plan)
	return plan, nil
}

// PlanRange plans a contiguous segment range atomically.
func (m *HdrMetadataMapper) PlanRange(from, to int) ([]SegmentPlan, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if from < 0 || from > to || from != len(m.plans) {
		return nil, ErrSegmentOrder
	}
	if to >= len(m.segments) {
		return nil, ErrSegmentMissing
	}

	plans := make([]SegmentPlan, 0, to-from+1)
	for index := from; index <= to; index++ {
		plans = append(plans, m.decide(m.segments[index]))
	}
	for _, plan := range plans {
		m.commit(plan)
	}
	return plans, nil
}

// decide computes the plan for one segment from its metadata and the current
// target capability. It has no side effects.
func (m *HdrMetadataMapper) decide(segment HdrSegment) SegmentPlan {
	plan := SegmentPlan{
		Segment:        segment.Index,
		TargetPeakNits: m.cfg.TargetPeakNits,
	}

	if !segment.HasMetadata {
		plan.Mode = ModeSdrFallback
		plan.Reason = reasonMissingMetadata
		return plan
	}

	if m.cfg.TargetPeakNits >= segment.ContentMaxNits {
		plan.Mode = ModePassthrough
		plan.GainPermille = unityGainPermille
		plan.Reason = reasonPassthrough
		return plan
	}

	gain := m.cfg.TargetPeakNits * unityGainPermille / segment.ContentMaxNits
	if gain < m.cfg.MinGainPermille {
		plan.Mode = ModeSdrFallback
		plan.Reason = reasonGainBudget
		return plan
	}

	plan.Mode = ModeToneMap
	plan.GainPermille = gain
	plan.Reason = reasonToneMap
	return plan
}

// commit appends one plan and updates the current mode and counters. Mode
// changes are only observed at segment boundaries through this path.
func (m *HdrMetadataMapper) commit(plan SegmentPlan) {
	if len(m.plans) > 0 && m.plans[len(m.plans)-1].Mode != plan.Mode {
		m.stats.Switches++
	}
	m.plans = append(m.plans, plan)
	m.stats.Segments++
	switch plan.Mode {
	case ModePassthrough:
		m.stats.Passthrough++
	case ModeToneMap:
		m.stats.ToneMapped++
	case ModeSdrFallback:
		m.stats.Fallback++
	}
	m.currentMode = plan.Mode
}

// SetTargetPeak updates the target display peak used by later segments.
func (m *HdrMetadataMapper) SetTargetPeak(nits int) error {
	if nits <= 0 {
		return ErrInvalidRequest
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cfg.TargetPeakNits = nits
	return nil
}

// CurrentMode returns the mode of the last planned segment.
func (m *HdrMetadataMapper) CurrentMode() DisplayMode {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.currentMode
}

// Stats reports planned segments by mode and boundary switches.
func (m *HdrMetadataMapper) Stats() HdrStats {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stats
}

// Reset clears segments, plans and counters but keeps the configuration.
func (m *HdrMetadataMapper) Reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.segments = nil
	m.plans = nil
	m.currentMode = ModePassthrough
	m.stats = HdrStats{}
}

// Snapshot exports segments, plans, current mode, target peak and counters.
func (m *HdrMetadataMapper) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	payload := snapshotPayload{
		Format:      snapshotFormat,
		Version:     snapshotVersion,
		Config:      m.cfg,
		Segments:    append([]HdrSegment(nil), m.segments...),
		Plans:       append([]SegmentPlan(nil), m.plans...),
		CurrentMode: m.currentMode,
		Stats:       m.stats,
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the mapper state from a snapshot.
func (m *HdrMetadataMapper) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Format != snapshotFormat || payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.cfg = payload.Config
	m.segments = append([]HdrSegment(nil), payload.Segments...)
	m.plans = append([]SegmentPlan(nil), payload.Plans...)
	m.currentMode = payload.CurrentMode
	m.stats = payload.Stats
	return nil
}
