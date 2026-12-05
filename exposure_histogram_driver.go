package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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

// ExposureHistogramDriver owns the luminance histogram and the exposure
// adaptation state.
type ExposureHistogramDriver struct {
	cfg ExposureConfig
}

// NewExposureHistogramDriver builds a driver with the given configuration.
func NewExposureHistogramDriver(cfg ExposureConfig) *ExposureHistogramDriver {
	return &ExposureHistogramDriver{cfg: cfg}
}

// Config returns the configuration the driver was built with.
func (d *ExposureHistogramDriver) Config() ExposureConfig {
	return d.cfg
}

// AddSample accumulates one luminance sample.
func (d *ExposureHistogramDriver) AddSample(luminance float64) error {
	return errNotImplemented
}

// AddSamples accumulates a batch of luminance samples.
func (d *ExposureHistogramDriver) AddSamples(values []float64) error {
	return errNotImplemented
}

// SampleCount returns the number of samples in the current window.
func (d *ExposureHistogramDriver) SampleCount() int {
	return 0
}

// Histogram returns the current per-bin counts.
func (d *ExposureHistogramDriver) Histogram() []int {
	return nil
}

// ClearHistogram drops the samples of the current window.
func (d *ExposureHistogramDriver) ClearHistogram() {
}

// Measure consumes the window and advances exposure for the given frame.
func (d *ExposureHistogramDriver) Measure(frame int) (ExposureState, error) {
	return ExposureState{}, errNotImplemented
}

// Exposure returns the current exposure value.
func (d *ExposureHistogramDriver) Exposure() float64 {
	return 0
}

// State returns the last committed measurement state.
func (d *ExposureHistogramDriver) State() ExposureState {
	return ExposureState{}
}

// Stats reports the accumulated metering counters.
func (d *ExposureHistogramDriver) Stats() ExposureStats {
	return ExposureStats{}
}

// Snapshot exports the histogram, exposure state and measurement counters.
func (d *ExposureHistogramDriver) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole driver state from a snapshot.
func (d *ExposureHistogramDriver) Restore(data []byte) error {
	return errNotImplemented
}
