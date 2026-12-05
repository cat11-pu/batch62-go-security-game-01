package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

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

// Profile is one atomic calibration generation of a device. Every generation
// bundles its drift center and dead zone together so Apply can never mix
// parameters from two generations.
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

// sample is one stationary frame appended to an open calibration window.
type sample struct {
	X int `json:"x"`
	Y int `json:"y"`
}

// deviceState is the per-device aggregate guarded by the profiler mutex.
type deviceState struct {
	id               string
	collecting       bool
	samples          []sample
	current          Profile
	hasCurrent       bool
	previous         Profile
	hasPrevious      bool
	generations      int
	submittedSamples int
}

// InputCalibrationProfiler owns per-device sample windows, active profiles and
// the single-slot rollback chain. All public methods serialize on one mutex
// and every generation replacement is a whole-value assignment.
type InputCalibrationProfiler struct {
	cfg     CalibrationConfig
	mu      sync.Mutex
	devices map[string]*deviceState
}

// NewInputCalibrationProfiler builds an empty profiler with the given limits.
func NewInputCalibrationProfiler(cfg CalibrationConfig) *InputCalibrationProfiler {
	return &InputCalibrationProfiler{
		cfg:     cfg,
		devices: make(map[string]*deviceState),
	}
}

// Config returns the limits the profiler was built with.
func (p *InputCalibrationProfiler) Config() CalibrationConfig {
	return p.cfg
}

func validDeviceID(deviceID string) bool {
	return strings.TrimSpace(deviceID) != ""
}

func (c CalibrationConfig) valid() bool {
	return c.SampleFrames > 0 && c.MaxDeadZone > 0 && c.MaxAmplitude > 0
}

// roundHalfAwayFromZero returns the arithmetic mean sum/n rounded to the
// nearest integer; an exact half is rounded away from zero (四舍五入，半值远离零).
func roundHalfAwayFromZero(sum int64, n int) int {
	if n <= 0 {
		return 0
	}
	absSum := sum
	if absSum < 0 {
		absSum = -absSum
	}
	rounded := (absSum + int64(n)/2) / int64(n)
	if sum < 0 {
		return int(-rounded)
	}
	return int(rounded)
}

// outputAxis maps one raw axis through a complete generation curve: remove
// the drift center, apply the symmetric dead-zone knee while preserving the
// sign of the excess, then clamp to the configured amplitude.
func outputAxis(value, center, deadZone, maxAmplitude int) int {
	offset := value - center
	var output int
	switch {
	case offset > deadZone:
		output = offset - deadZone
	case offset < -deadZone:
		output = offset + deadZone
	default:
		output = 0
	}
	if output > maxAmplitude {
		output = maxAmplitude
	}
	if output < -maxAmplitude {
		output = -maxAmplitude
	}
	return output
}

// deviceLocked returns the state for deviceID, creating an empty entry when
// the device is seen for the first time. The caller holds p.mu.
func (p *InputCalibrationProfiler) deviceLocked(deviceID string) *deviceState {
	d := p.devices[deviceID]
	if d == nil {
		d = &deviceState{id: deviceID}
		p.devices[deviceID] = d
	}
	return d
}

// commitLocked installs next as the active generation. The previously active
// generation is parked in the rollback slot. Generation numbers only move
// forward and are never reused. The caller holds p.mu.
func (p *InputCalibrationProfiler) commitLocked(d *deviceState, deviceID string, next Profile) Profile {
	d.generations++
	next.Generation = d.generations
	next.DeviceID = deviceID
	if d.hasCurrent {
		d.previous = d.current
		d.hasPrevious = true
	} else {
		d.previous = Profile{}
		d.hasPrevious = false
	}
	d.current = next
	d.hasCurrent = true
	return next
}

// BeginCalibration opens a fresh sample window for one device. An existing
// active profile stays untouched until a window is committed successfully.
func (p *InputCalibrationProfiler) BeginCalibration(deviceID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !validDeviceID(deviceID) {
		return ErrInvalidRequest
	}
	if !p.cfg.valid() {
		return ErrInvalidRequest
	}
	d := p.deviceLocked(deviceID)
	if d.collecting {
		return ErrAlreadyCollecting
	}
	d.collecting = true
	d.samples = make([]sample, 0, p.cfg.SampleFrames)
	return nil
}

// AddSample appends one stationary frame to the open window in frame order.
// A window accepts exactly SampleFrames frames; the next frame is rejected.
func (p *InputCalibrationProfiler) AddSample(deviceID string, x, y int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !validDeviceID(deviceID) {
		return ErrInvalidRequest
	}
	d := p.devices[deviceID]
	if d == nil || !d.collecting {
		return ErrNotCollecting
	}
	if len(d.samples) >= p.cfg.SampleFrames {
		return ErrSampleWindowFull
	}
	d.samples = append(d.samples, sample{X: x, Y: y})
	return nil
}

// FinishCalibration computes the drift center of the full window and commits
// it as one new atomic generation. An incomplete window is left collecting.
func (p *InputCalibrationProfiler) FinishCalibration(deviceID string) (Profile, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !validDeviceID(deviceID) {
		return Profile{}, ErrInvalidRequest
	}
	d := p.devices[deviceID]
	if d == nil || !d.collecting {
		return Profile{}, ErrNotCollecting
	}
	if len(d.samples) < p.cfg.SampleFrames {
		return Profile{}, ErrSampleIncomplete
	}
	var sumX, sumY int64
	for _, frame := range d.samples {
		sumX += int64(frame.X)
		sumY += int64(frame.Y)
	}
	centerX := roundHalfAwayFromZero(sumX, len(d.samples))
	centerY := roundHalfAwayFromZero(sumY, len(d.samples))
	// Recalibration refreshes the center but keeps the tuned dead zone of the
	// current generation so the curve parameters never split across gens.
	deadZone := 0
	if d.hasCurrent {
		deadZone = d.current.DeadZone
	}
	committed := p.commitLocked(d, deviceID, Profile{
		CenterX:  centerX,
		CenterY:  centerY,
		DeadZone: deadZone,
	})
	d.submittedSamples += len(d.samples)
	d.collecting = false
	d.samples = nil
	return committed, nil
}

// AbortCalibration discards the open window. Discarded samples never join a
// later calibration.
func (p *InputCalibrationProfiler) AbortCalibration(deviceID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !validDeviceID(deviceID) {
		return ErrInvalidRequest
	}
	d := p.devices[deviceID]
	if d == nil || !d.collecting {
		return ErrNotCollecting
	}
	d.collecting = false
	d.samples = nil
	return nil
}

// SetDeadZone builds a new generation from the active center and the requested
// dead zone and replaces the active generation atomically.
func (p *InputCalibrationProfiler) SetDeadZone(deviceID string, deadZone int) (Profile, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !validDeviceID(deviceID) {
		return Profile{}, ErrInvalidRequest
	}
	if deadZone < 0 || deadZone > p.cfg.MaxDeadZone {
		return Profile{}, ErrInvalidRequest
	}
	d := p.devices[deviceID]
	if d == nil || !d.hasCurrent {
		return Profile{}, ErrNoProfile
	}
	next := d.current
	next.DeadZone = deadZone
	return p.commitLocked(d, deviceID, next), nil
}

// Apply maps one raw input pair through the single active generation.
func (p *InputCalibrationProfiler) Apply(deviceID string, x, y int) (int, int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !validDeviceID(deviceID) {
		return 0, 0, ErrInvalidRequest
	}
	d := p.devices[deviceID]
	if d == nil || !d.hasCurrent {
		return 0, 0, ErrNoProfile
	}
	active := d.current
	outX := outputAxis(x, active.CenterX, active.DeadZone, p.cfg.MaxAmplitude)
	outY := outputAxis(y, active.CenterY, active.DeadZone, p.cfg.MaxAmplitude)
	return outX, outY, nil
}

// Profile returns the active generation of a device.
func (p *InputCalibrationProfiler) Profile(deviceID string) (Profile, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	d := p.devices[deviceID]
	if d == nil || !d.hasCurrent {
		return Profile{}, false
	}
	return d.current, true
}

// Rollback restores the single previous generation. The rollback slot is
// consumed; the generation counter and the active values otherwise remain.
func (p *InputCalibrationProfiler) Rollback(deviceID string) (Profile, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !validDeviceID(deviceID) {
		return Profile{}, ErrInvalidRequest
	}
	d := p.devices[deviceID]
	if d == nil || !d.hasPrevious {
		return Profile{}, ErrNoPreviousGeneration
	}
	rolledBack := d.previous
	d.current = rolledBack
	d.hasCurrent = true
	d.previous = Profile{}
	d.hasPrevious = false
	return rolledBack, nil
}

// Generations returns the monotonic number of generations committed for a
// device, including generations that were rolled back from.
func (p *InputCalibrationProfiler) Generations(deviceID string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	d := p.devices[deviceID]
	if d == nil {
		return 0
	}
	return d.generations
}

// Stats reports devices, active profiles, submitted samples and total
// generations across all devices.
func (p *InputCalibrationProfiler) Stats() CalibrationStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	stats := CalibrationStats{Devices: len(p.devices)}
	for _, d := range p.devices {
		if d.hasCurrent {
			stats.ActiveProfiles++
		}
		stats.Samples += d.submittedSamples
		stats.Generations += d.generations
	}
	return stats
}

const (
	snapshotMagic   = "gsb/batch62-go-game-other-01/calibration-snapshot"
	snapshotVersion = 1
)

// snapshotFile is the versioned, standard-library JSON payload written by
// Snapshot and accepted by Restore.
type snapshotFile struct {
	Magic   string           `json:"magic"`
	Version int              `json:"version"`
	Devices []deviceSnapshot `json:"devices"`
}

type deviceSnapshot struct {
	ID               string   `json:"id"`
	Collecting       bool     `json:"collecting"`
	Samples          []sample `json:"samples"`
	Current          Profile  `json:"current"`
	HasCurrent       bool     `json:"has_current"`
	Previous         Profile  `json:"previous"`
	HasPrevious      bool     `json:"has_previous"`
	Generations      int      `json:"generations"`
	SubmittedSamples int      `json:"submitted_samples"`
}

// Snapshot exports every device's current and previous generation, the
// monotonic generation count and any open collection window.
func (p *InputCalibrationProfiler) Snapshot() ([]byte, error) {
	p.mu.Lock()
	file := snapshotFile{
		Magic:   snapshotMagic,
		Version: snapshotVersion,
		Devices: make([]deviceSnapshot, 0, len(p.devices)),
	}
	for _, d := range p.devices {
		wire := deviceSnapshot{
			ID:               d.id,
			Collecting:       d.collecting,
			Samples:          append([]sample(nil), d.samples...),
			Current:          d.current,
			HasCurrent:       d.hasCurrent,
			Previous:         d.previous,
			HasPrevious:      d.hasPrevious,
			Generations:      d.generations,
			SubmittedSamples: d.submittedSamples,
		}
		file.Devices = append(file.Devices, wire)
	}
	p.mu.Unlock()
	return json.Marshal(file)
}

// Restore replaces the whole profiler state from a snapshot. Any empty or
// unrecognizable payload leaves the existing state untouched.
func (p *InputCalibrationProfiler) Restore(data []byte) error {
	if len(strings.TrimSpace(string(data))) == 0 {
		return ErrBadSnapshot
	}
	var file snapshotFile
	if err := json.Unmarshal(data, &file); err != nil {
		return ErrBadSnapshot
	}
	if file.Magic != snapshotMagic || file.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	rebuilt := make(map[string]*deviceState, len(file.Devices))
	for _, wire := range file.Devices {
		if !validDeviceID(wire.ID) {
			return ErrBadSnapshot
		}
		if _, exists := rebuilt[wire.ID]; exists {
			return ErrBadSnapshot
		}
		if wire.Generations < 0 || wire.SubmittedSamples < 0 {
			return ErrBadSnapshot
		}
		if wire.HasCurrent && wire.Current.Generation <= 0 {
			return ErrBadSnapshot
		}
		if wire.HasPrevious && wire.Previous.Generation <= 0 {
			return ErrBadSnapshot
		}
		rebuilt[wire.ID] = &deviceState{
			id:               wire.ID,
			collecting:       wire.Collecting,
			samples:          append([]sample(nil), wire.Samples...),
			current:          wire.Current,
			hasCurrent:       wire.HasCurrent,
			previous:         wire.Previous,
			hasPrevious:      wire.HasPrevious,
			generations:      wire.Generations,
			submittedSamples: wire.SubmittedSamples,
		}
	}
	p.mu.Lock()
	p.devices = rebuilt
	p.mu.Unlock()
	return nil
}
