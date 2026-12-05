package task

import (
	"encoding/json"
	"errors"
	"math"
	"sync"
)

// Errors reported while metering luminance and driving exposure.
var (
	ErrInvalidRequest = errors.New("invalid exposure request")
	ErrInvalidConfig  = errors.New("invalid exposure config")
	ErrInvalidSample  = errors.New("invalid luminance sample")
	ErrFrameOrder     = errors.New("frame order violated")
	ErrBadSnapshot    = errors.New("malformed exposure snapshot")
)

// ExposureConfig carries the histogram layout and the exposure bounds.
type ExposureConfig struct {
	Bins            int
	TargetLuminance float64
	TargetQuantile  float64
	AdaptRate       float64
	MaxStep         float64
	MinExposure     float64
	MaxExposure     float64
	InitialExposure float64
}

// ExposureState is the committed result of one measurement.
type ExposureState struct {
	Frame    int
	Exposure float64
	Metered  float64
	Target   float64
	Step     float64
}

// ExposureStats reports the counters accumulated across measurements.
type ExposureStats struct {
	Frames            int
	Samples           int
	StepClamps        int
	LimitHits         int
	EmptyMeasurements int
}

const exposureSnapshotMagic = "gsb/batch62-go-game-render-04:exposure-histogram-driver:v1"

type exposureSnapshot struct {
	Magic       string         `json:"magic"`
	Version     int            `json:"version"`
	Config      ExposureConfig `json:"config"`
	Histogram   []int          `json:"histogram"`
	SampleCount int            `json:"sample_count"`
	Exposure    float64        `json:"exposure"`
	LastFrame   int            `json:"last_frame"`
	State       ExposureState  `json:"state"`
	Stats       ExposureStats  `json:"stats"`
}

// ExposureHistogramDriver owns the luminance histogram and the exposure
// adaptation state.
type ExposureHistogramDriver struct {
	mu          sync.Mutex
	cfg         ExposureConfig
	histogram   []int
	sampleCount int
	exposure    float64
	lastFrame   int
	state       ExposureState
	stats       ExposureStats
}

// NewExposureHistogramDriver builds a driver with the given configuration.
func NewExposureHistogramDriver(cfg ExposureConfig) *ExposureHistogramDriver {
	driver := &ExposureHistogramDriver{
		cfg:      cfg,
		exposure: cfg.InitialExposure,
	}
	if cfg.Bins > 0 {
		driver.histogram = make([]int, cfg.Bins)
	}
	return driver
}

// Config returns the configuration the driver was built with.
func (d *ExposureHistogramDriver) Config() ExposureConfig {
	return d.cfg
}

func validExposureConfig(cfg ExposureConfig) bool {
	return cfg.Bins > 0 &&
		isFinitePositive(cfg.TargetLuminance) &&
		!math.IsNaN(cfg.TargetQuantile) &&
		cfg.TargetQuantile >= 0 &&
		cfg.TargetQuantile <= 1 &&
		isFinitePositive(cfg.AdaptRate) &&
		isFinitePositive(cfg.MaxStep) &&
		isFinite(cfg.MinExposure) &&
		isFinite(cfg.MaxExposure) &&
		cfg.MinExposure <= cfg.MaxExposure
}

func validateExposureConfig(cfg ExposureConfig) error {
	if !validExposureConfig(cfg) {
		return ErrInvalidConfig
	}
	return nil
}

func isFinite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

func isFinitePositive(value float64) bool {
	return isFinite(value) && value > 0
}

func validLuminance(value float64) bool {
	return isFinite(value) && value >= 0 && value <= 1
}

func histogramBin(luminance float64, bins int) int {
	bin := int(luminance * float64(bins))
	if bin < 0 {
		return 0
	}
	if bin >= bins {
		return bins - 1
	}
	return bin
}

func cloneInts(values []int) []int {
	if values == nil {
		return nil
	}
	cloned := make([]int, len(values))
	copy(cloned, values)
	return cloned
}

func (d *ExposureHistogramDriver) ensureHistogramLocked() {
	if len(d.histogram) != d.cfg.Bins {
		d.histogram = make([]int, d.cfg.Bins)
	}
}

// AddSample accumulates one luminance sample.
func (d *ExposureHistogramDriver) AddSample(luminance float64) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	if err := validateExposureConfig(d.cfg); err != nil {
		return err
	}
	if !validLuminance(luminance) {
		return ErrInvalidSample
	}
	d.ensureHistogramLocked()
	d.histogram[histogramBin(luminance, d.cfg.Bins)]++
	d.sampleCount++
	return nil
}

// AddSamples accumulates a batch of luminance samples.
func (d *ExposureHistogramDriver) AddSamples(values []float64) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	if err := validateExposureConfig(d.cfg); err != nil {
		return err
	}
	for _, luminance := range values {
		if !validLuminance(luminance) {
			return ErrInvalidSample
		}
	}

	d.ensureHistogramLocked()
	for _, luminance := range values {
		d.histogram[histogramBin(luminance, d.cfg.Bins)]++
		d.sampleCount++
	}
	return nil
}

// SampleCount returns the number of samples in the current window.
func (d *ExposureHistogramDriver) SampleCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.sampleCount
}

// Histogram returns the current per-bin counts.
func (d *ExposureHistogramDriver) Histogram() []int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return cloneInts(d.histogram)
}

// ClearHistogram drops the samples of the current window.
func (d *ExposureHistogramDriver) ClearHistogram() {
	d.mu.Lock()
	defer d.mu.Unlock()
	clear(d.histogram)
	d.sampleCount = 0
}

func (d *ExposureHistogramDriver) selectQuantileBinLocked(total int) int {
	targetRank := d.cfg.TargetQuantile * float64(total)
	cumulative := 0
	for bin, count := range d.histogram {
		cumulative += count
		if float64(cumulative) > targetRank {
			return bin
		}
	}
	for bin := len(d.histogram) - 1; bin >= 0; bin-- {
		if d.histogram[bin] > 0 {
			return bin
		}
	}
	return len(d.histogram) - 1
}

// Measure consumes the window and advances exposure for the given frame.
func (d *ExposureHistogramDriver) Measure(frame int) (ExposureState, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if err := validateExposureConfig(d.cfg); err != nil {
		return ExposureState{}, err
	}
	if frame <= d.lastFrame {
		return ExposureState{}, ErrFrameOrder
	}

	frameDelta := frame - d.lastFrame
	d.lastFrame = frame
	d.stats.Frames++

	if d.sampleCount == 0 {
		d.stats.EmptyMeasurements++
		d.state = ExposureState{
			Frame:    frame,
			Exposure: d.exposure,
		}
		return d.state, nil
	}

	totalSamples := d.sampleCount
	selectedBin := d.selectQuantileBinLocked(totalSamples)
	binCenter := (float64(selectedBin) + 0.5) / float64(d.cfg.Bins)
	meteredLuminance := binCenter
	targetExposure := d.cfg.TargetLuminance / meteredLuminance

	adaptation := d.cfg.AdaptRate * float64(frameDelta)
	if adaptation > 1 {
		adaptation = 1
	}

	previousExposure := d.exposure
	step := (targetExposure - previousExposure) * adaptation
	if math.Abs(step) > d.cfg.MaxStep {
		step = math.Copysign(d.cfg.MaxStep, step)
		d.stats.StepClamps++
	}

	nextExposure := previousExposure + step
	limitHit := nextExposure < d.cfg.MinExposure || nextExposure > d.cfg.MaxExposure
	if nextExposure < d.cfg.MinExposure {
		nextExposure = d.cfg.MinExposure
	}
	if nextExposure > d.cfg.MaxExposure {
		nextExposure = d.cfg.MaxExposure
	}
	if limitHit {
		d.stats.LimitHits++
	}

	d.exposure = nextExposure
	d.stats.Samples += totalSamples
	d.histogram = make([]int, d.cfg.Bins)
	d.sampleCount = 0

	d.state = ExposureState{
		Frame:    frame,
		Exposure: nextExposure,
		Metered:  meteredLuminance,
		Target:   targetExposure,
		Step:     step,
	}
	return d.state, nil
}

// Exposure returns the current exposure value.
func (d *ExposureHistogramDriver) Exposure() float64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.exposure
}

// State returns the last committed measurement state.
func (d *ExposureHistogramDriver) State() ExposureState {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.state
}

// Stats reports the accumulated metering counters.
func (d *ExposureHistogramDriver) Stats() ExposureStats {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.stats
}

// Snapshot exports the histogram, exposure state and measurement counters.
func (d *ExposureHistogramDriver) Snapshot() ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if err := validateExposureConfig(d.cfg); err != nil {
		return nil, err
	}

	snapshot := exposureSnapshot{
		Magic:       exposureSnapshotMagic,
		Version:     1,
		Config:      d.cfg,
		Histogram:   cloneInts(d.histogram),
		SampleCount: d.sampleCount,
		Exposure:    d.exposure,
		LastFrame:   d.lastFrame,
		State:       d.state,
		Stats:       d.stats,
	}
	return json.Marshal(snapshot)
}

// Restore replaces the whole driver state from a snapshot.
func (d *ExposureHistogramDriver) Restore(data []byte) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	if len(data) == 0 {
		return ErrBadSnapshot
	}
	if err := validateExposureConfig(d.cfg); err != nil {
		return err
	}

	var snapshot exposureSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Magic != exposureSnapshotMagic || snapshot.Version != 1 {
		return ErrBadSnapshot
	}
	if err := validateExposureConfig(snapshot.Config); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Config != d.cfg {
		return ErrBadSnapshot
	}
	if len(snapshot.Histogram) != d.cfg.Bins {
		return ErrBadSnapshot
	}

	histogramTotal := 0
	for _, count := range snapshot.Histogram {
		if count < 0 {
			return ErrBadSnapshot
		}
		histogramTotal += count
	}
	if snapshot.SampleCount != histogramTotal {
		return ErrBadSnapshot
	}
	if !isFinite(snapshot.Exposure) ||
		!isFinite(snapshot.State.Exposure) ||
		!isFinite(snapshot.State.Metered) ||
		!isFinite(snapshot.State.Target) ||
		!isFinite(snapshot.State.Step) {
		return ErrBadSnapshot
	}
	if snapshot.Stats.Frames < 0 ||
		snapshot.Stats.Samples < 0 ||
		snapshot.Stats.StepClamps < 0 ||
		snapshot.Stats.LimitHits < 0 ||
		snapshot.Stats.EmptyMeasurements < 0 {
		return ErrBadSnapshot
	}

	d.histogram = cloneInts(snapshot.Histogram)
	d.sampleCount = snapshot.SampleCount
	d.exposure = snapshot.Exposure
	d.lastFrame = snapshot.LastFrame
	d.state = snapshot.State
	d.stats = snapshot.Stats
	return nil
}
