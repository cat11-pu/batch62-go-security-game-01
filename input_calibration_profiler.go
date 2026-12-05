package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while collecting samples, committing profiles and applying
// the calibration curve.
var (
	ErrInvalidRequest       = errors.New("invalid request")
	ErrAlreadyCollecting    = errors.New("calibration already collecting")
	ErrNotCollecting        = errors.New("calibration not collecting")
	ErrSampleIncomplete     = errors.New("sample window incomplete")
	ErrSampleWindowFull     = errors.New("sample window full")
	ErrNoProfile            = errors.New("no active profile")
	ErrNoPreviousGeneration = errors.New("no previous generation")
	ErrBadSnapshot          = errors.New("malformed calibration snapshot")
)

// CalibrationConfig carries the sample window length and the dead zone and
// amplitude ceilings.
type CalibrationConfig struct {
	SampleFrames int
	MaxDeadZone  int
	MaxAmplitude int
}

// Profile is one active calibration generation of a device.
type Profile struct {
	DeviceID   string
	CenterX    int
	CenterY    int
	DeadZone   int
	Generation int
}

// CalibrationStats reports the profiler occupancy.
type CalibrationStats struct {
	Devices        int
	ActiveProfiles int
	Samples        int
	Generations    int
}

// InputCalibrationProfiler owns per-device sample windows, active profiles and
// the rollback chain.
type InputCalibrationProfiler struct {
	cfg CalibrationConfig
	mu  sync.Mutex
}

// NewInputCalibrationProfiler builds an empty profiler with the given limits.
func NewInputCalibrationProfiler(cfg CalibrationConfig) *InputCalibrationProfiler {
	return &InputCalibrationProfiler{cfg: cfg}
}

// Config returns the limits the profiler was built with.
func (p *InputCalibrationProfiler) Config() CalibrationConfig {
	return p.cfg
}

// BeginCalibration opens a sample window for one device.
func (p *InputCalibrationProfiler) BeginCalibration(deviceID string) error {
	return errNotImplemented
}

// AddSample appends one stationary sample frame to the open window.
func (p *InputCalibrationProfiler) AddSample(deviceID string, x, y int) error {
	return errNotImplemented
}

// FinishCalibration commits the full sample window as a new active generation.
func (p *InputCalibrationProfiler) FinishCalibration(deviceID string) (Profile, error) {
	return Profile{}, errNotImplemented
}

// AbortCalibration drops the open sample window.
func (p *InputCalibrationProfiler) AbortCalibration(deviceID string) error {
	return errNotImplemented
}

// SetDeadZone builds and replaces one generation with a new dead zone.
func (p *InputCalibrationProfiler) SetDeadZone(deviceID string, deadZone int) (Profile, error) {
	return Profile{}, errNotImplemented
}

// Apply maps one raw input pair through the active generation curve.
func (p *InputCalibrationProfiler) Apply(deviceID string, x, y int) (int, int, error) {
	return 0, 0, errNotImplemented
}

// Profile returns the active generation of a device.
func (p *InputCalibrationProfiler) Profile(deviceID string) (Profile, bool) {
	return Profile{}, false
}

// Rollback restores the previous generation of a device.
func (p *InputCalibrationProfiler) Rollback(deviceID string) (Profile, error) {
	return Profile{}, errNotImplemented
}

// Generations returns how many generations were committed for a device.
func (p *InputCalibrationProfiler) Generations(deviceID string) int {
	return 0
}

// Stats reports devices, active profiles, samples and generations.
func (p *InputCalibrationProfiler) Stats() CalibrationStats {
	return CalibrationStats{}
}

// Snapshot exports profiles, rollback links, generation counts and windows.
func (p *InputCalibrationProfiler) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole profiler state from a snapshot.
func (p *InputCalibrationProfiler) Restore(data []byte) error {
	return errNotImplemented
}
