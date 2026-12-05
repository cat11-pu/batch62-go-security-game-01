package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"sync"
)

// Errors reported while buffering snapshots and sampling the render clock.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrInvalidConfig   = errors.New("invalid interpolation config")
	ErrInvalidSnapshot = errors.New("invalid snapshot")
	ErrTickExists      = errors.New("snapshot tick already exists")
	ErrTickRegression  = errors.New("snapshot tick regression")
	ErrBufferBudget    = errors.New("snapshot buffer budget exhausted")
	ErrNoSnapshot      = errors.New("no snapshot buffered")
	ErrBadSnapshot     = errors.New("malformed interpolation snapshot")
)

const (
	snapshotInterpolationVersion = "batch62-go-game-dev-01/snapshot-interpolation-arbiter-v1"

	sampleModeClamped      = "clamped"
	sampleModeExact        = "exact"
	sampleModeInterpolated = "interpolated"
	sampleModeExtrapolated = "extrapolated"
	sampleModeFrozen       = "frozen"
)

// InterpolationConfig carries the render delay, the extrapolation budget, the
// snapshot buffer bound and the single-tick displacement bound.
type InterpolationConfig struct {
	RenderDelayTicks      int
	MaxExtrapolationTicks int
	MaxSnapshots          int
	MaxStepPerTick        float64
}

// PeerSnapshot is one authoritative position keyed by a logical tick.
type PeerSnapshot struct {
	Tick int
	X    float64
	Y    float64
}

// RenderSample is one sampled position on the render timeline.
type RenderSample struct {
	Tick       int
	X          float64
	Y          float64
	Mode       string
	SourceTick int
}

// InterpolationStats reports submission and sampling counters.
type InterpolationStats struct {
	Submitted    int
	Accepted     int
	Rejected     int
	Dropped      int
	Extrapolated int
	Frozen       int
	Teleports    int
	Samples      int
}

type persistedArbiter struct {
	Version          string              `json:"version"`
	Config           InterpolationConfig `json:"config"`
	Snapshots        []PeerSnapshot      `json:"snapshots"`
	RenderTick       int                 `json:"renderTick"`
	Frozen           bool                `json:"frozen"`
	FrozenTick       int                 `json:"frozenTick"`
	FrozenSourceTick int                 `json:"frozenSourceTick"`
	FrozenX          float64             `json:"frozenX"`
	FrozenY          float64             `json:"frozenY"`
	ResumeTick       int                 `json:"resumeTick,omitempty"`
	Stats            InterpolationStats  `json:"stats"`
}

// SnapshotInterpolationArbiter owns the tick-ordered snapshot buffer and the
// render sampling clock.
type SnapshotInterpolationArbiter struct {
	cfg InterpolationConfig
	mu  sync.Mutex

	snapshots  []PeerSnapshot
	renderTick int

	frozen           bool
	frozenTick       int
	frozenSourceTick int
	frozenX          float64
	frozenY          float64
	resumeTick       int

	stats InterpolationStats
}

// NewSnapshotInterpolationArbiter builds an empty arbiter with the given
// interpolation limits.
func NewSnapshotInterpolationArbiter(cfg InterpolationConfig) *SnapshotInterpolationArbiter {
	return &SnapshotInterpolationArbiter{cfg: cfg}
}

// Config returns the limits the arbiter was built with.
func (a *SnapshotInterpolationArbiter) Config() InterpolationConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// SubmitSnapshot appends one authoritative snapshot. Snapshots must arrive in
// strictly increasing tick order and a repeated tick keeps the first one.
func (a *SnapshotInterpolationArbiter) SubmitSnapshot(tick int, x, y float64) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.stats.Submitted++

	if tick <= 0 || !finiteFloat(x) || !finiteFloat(y) {
		a.stats.Rejected++
		return ErrInvalidSnapshot
	}
	if !validInterpolationConfig(a.cfg) {
		a.stats.Rejected++
		return ErrInvalidConfig
	}

	if len(a.snapshots) > 0 {
		latest := a.snapshots[len(a.snapshots)-1]
		if tick == latest.Tick {
			a.stats.Dropped++
			return ErrTickExists
		}
		if tick < latest.Tick {
			a.stats.Rejected++
			return ErrTickRegression
		}
	}

	if len(a.snapshots) >= a.cfg.MaxSnapshots {
		a.stats.Rejected++
		return ErrBufferBudget
	}

	if len(a.snapshots) > 0 && isTeleport(a.snapshots[len(a.snapshots)-1], PeerSnapshot{Tick: tick, X: x, Y: y}, a.cfg.MaxStepPerTick) {
		a.stats.Teleports++
		a.snapshots = []PeerSnapshot{{Tick: tick, X: x, Y: y}}
		a.clearFreezeState()
		a.stats.Accepted++
		return nil
	}

	a.snapshots = append(a.snapshots, PeerSnapshot{Tick: tick, X: x, Y: y})
	a.stats.Accepted++

	if a.frozen && a.resumeTick == 0 {
		a.resumeTick = tick
	}
	return nil
}

// Latest returns the newest buffered snapshot.
func (a *SnapshotInterpolationArbiter) Latest() (PeerSnapshot, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.snapshots) == 0 {
		return PeerSnapshot{}, false
	}
	return a.snapshots[len(a.snapshots)-1], true
}

// Buffered reports how many snapshots are currently buffered.
func (a *SnapshotInterpolationArbiter) Buffered() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.snapshots)
}

// SampleAt samples the peer position at one render tick, applying the fixed
// render delay.
func (a *SnapshotInterpolationArbiter) SampleAt(renderTick int) (RenderSample, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.sampleAtLocked(renderTick)
}

// AdvanceRender advances the render clock by one frame and samples it.
func (a *SnapshotInterpolationArbiter) AdvanceRender() (RenderSample, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !validInterpolationConfig(a.cfg) {
		return RenderSample{}, ErrInvalidConfig
	}

	a.renderTick++
	return a.sampleAtLocked(a.renderTick)
}

// Reset clears the buffer, the render clock and all counters.
func (a *SnapshotInterpolationArbiter) Reset() error {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.snapshots = nil
	a.renderTick = 0
	a.stats = InterpolationStats{}
	a.clearFreezeState()
	return nil
}

// Stats reports the accumulated counters.
func (a *SnapshotInterpolationArbiter) Stats() InterpolationStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stats
}

// Export serialises the buffer, the render clock, the freeze state and the
// counters.
func (a *SnapshotInterpolationArbiter) Export() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	payload := persistedArbiter{
		Version:          snapshotInterpolationVersion,
		Config:           a.cfg,
		Snapshots:        append([]PeerSnapshot(nil), a.snapshots...),
		RenderTick:       a.renderTick,
		Frozen:           a.frozen,
		FrozenTick:       a.frozenTick,
		FrozenSourceTick: a.frozenSourceTick,
		FrozenX:          a.frozenX,
		FrozenY:          a.frozenY,
		ResumeTick:       a.resumeTick,
		Stats:            a.stats,
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole arbiter state from an exported snapshot.
func (a *SnapshotInterpolationArbiter) Restore(data []byte) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return ErrBadSnapshot
	}

	var payload persistedArbiter
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Version != snapshotInterpolationVersion || !validInterpolationConfig(payload.Config) || payload.RenderTick < 0 {
		return ErrBadSnapshot
	}

	snapshots := make([]PeerSnapshot, 0, len(payload.Snapshots))
	for index, snapshot := range payload.Snapshots {
		if snapshot.Tick <= 0 || !finiteFloat(snapshot.X) || !finiteFloat(snapshot.Y) {
			return ErrBadSnapshot
		}
		if index > 0 && snapshot.Tick <= snapshots[index-1].Tick {
			return ErrBadSnapshot
		}
		snapshots = append(snapshots, snapshot)
	}
	if len(snapshots) > payload.Config.MaxSnapshots {
		return ErrBadSnapshot
	}

	if !validStats(payload.Stats) {
		return ErrBadSnapshot
	}
	if payload.Frozen {
		if len(snapshots) == 0 || payload.FrozenTick < 0 || payload.FrozenSourceTick <= 0 ||
			!finiteFloat(payload.FrozenX) || !finiteFloat(payload.FrozenY) {
			return ErrBadSnapshot
		}
	}
	if payload.ResumeTick != 0 && (payload.ResumeTick <= 0 || !payload.Frozen) {
		return ErrBadSnapshot
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	a.cfg = payload.Config
	a.snapshots = snapshots
	a.renderTick = payload.RenderTick
	a.stats = payload.Stats
	a.frozen = payload.Frozen
	a.frozenTick = payload.FrozenTick
	a.frozenSourceTick = payload.FrozenSourceTick
	a.frozenX = payload.FrozenX
	a.frozenY = payload.FrozenY
	a.resumeTick = payload.ResumeTick
	return nil
}

func (a *SnapshotInterpolationArbiter) sampleAtLocked(renderTick int) (RenderSample, error) {
	if !validInterpolationConfig(a.cfg) {
		return RenderSample{}, ErrInvalidConfig
	}
	if len(a.snapshots) == 0 {
		return RenderSample{}, ErrNoSnapshot
	}

	sampleTick := renderTick - a.cfg.RenderDelayTicks
	if sampleTick < 0 {
		sampleTick = 0
	}

	if a.frozen && a.resumeTick != 0 && sampleTick >= a.resumeTick {
		a.clearFreezeState()
	}
	if a.frozen && a.resumeTick != 0 && sampleTick >= a.frozenTick && sampleTick < a.resumeTick {
		return a.recordSample(RenderSample{
			Tick:       sampleTick,
			X:          a.frozenX,
			Y:          a.frozenY,
			Mode:       sampleModeFrozen,
			SourceTick: a.frozenSourceTick,
		}), nil
	}

	first := a.snapshots[0]
	latest := a.snapshots[len(a.snapshots)-1]

	if sampleTick <= first.Tick {
		if sampleTick == first.Tick {
			return a.recordSample(RenderSample{
				Tick:       sampleTick,
				X:          first.X,
				Y:          first.Y,
				Mode:       sampleModeExact,
				SourceTick: first.Tick,
			}), nil
		}
		return a.recordSample(RenderSample{
			Tick:       sampleTick,
			X:          first.X,
			Y:          first.Y,
			Mode:       sampleModeClamped,
			SourceTick: first.Tick,
		}), nil
	}

	if sampleTick == latest.Tick {
		return a.recordSample(RenderSample{
			Tick:       sampleTick,
			X:          latest.X,
			Y:          latest.Y,
			Mode:       sampleModeExact,
			SourceTick: latest.Tick,
		}), nil
	}

	if sampleTick > latest.Tick {
		return a.sampleAfterLatestLocked(sampleTick), nil
	}

	for index := 0; index < len(a.snapshots)-1; index++ {
		left := a.snapshots[index]
		right := a.snapshots[index+1]
		if sampleTick == left.Tick {
			return a.recordSample(RenderSample{
				Tick:       sampleTick,
				X:          left.X,
				Y:          left.Y,
				Mode:       sampleModeExact,
				SourceTick: left.Tick,
			}), nil
		}
		if sampleTick == right.Tick {
			return a.recordSample(RenderSample{
				Tick:       sampleTick,
				X:          right.X,
				Y:          right.Y,
				Mode:       sampleModeExact,
				SourceTick: right.Tick,
			}), nil
		}
		if sampleTick > left.Tick && sampleTick < right.Tick {
			ratio := float64(sampleTick-left.Tick) / float64(right.Tick-left.Tick)
			return a.recordSample(RenderSample{
				Tick:       sampleTick,
				X:          left.X + (right.X-left.X)*ratio,
				Y:          left.Y + (right.Y-left.Y)*ratio,
				Mode:       sampleModeInterpolated,
				SourceTick: left.Tick,
			}), nil
		}
	}

	return RenderSample{}, ErrInvalidRequest
}

func (a *SnapshotInterpolationArbiter) sampleAfterLatestLocked(sampleTick int) RenderSample {
	latest := a.snapshots[len(a.snapshots)-1]
	elapsed := sampleTick - latest.Tick
	budget := a.cfg.MaxExtrapolationTicks
	if budget < 0 {
		budget = 0
	}

	velocityX, velocityY := a.extrapolationVelocityLocked()
	if elapsed <= budget {
		return a.recordSample(RenderSample{
			Tick:       sampleTick,
			X:          latest.X + velocityX*float64(elapsed),
			Y:          latest.Y + velocityY*float64(elapsed),
			Mode:       sampleModeExtrapolated,
			SourceTick: latest.Tick,
		})
	}

	frozenX := latest.X + velocityX*float64(budget)
	frozenY := latest.Y + velocityY*float64(budget)
	a.frozen = true
	a.frozenTick = latest.Tick + budget
	a.frozenSourceTick = latest.Tick
	a.frozenX = frozenX
	a.frozenY = frozenY

	return a.recordSample(RenderSample{
		Tick:       sampleTick,
		X:          frozenX,
		Y:          frozenY,
		Mode:       sampleModeFrozen,
		SourceTick: latest.Tick,
	})
}

func (a *SnapshotInterpolationArbiter) extrapolationVelocityLocked() (float64, float64) {
	latest := a.snapshots[len(a.snapshots)-1]
	if len(a.snapshots) < 2 {
		return 0, 0
	}

	previous := a.snapshots[len(a.snapshots)-2]
	tickInterval := float64(latest.Tick - previous.Tick)
	if tickInterval <= 0 {
		return 0, 0
	}

	velocityX := (latest.X - previous.X) / tickInterval
	velocityY := (latest.Y - previous.Y) / tickInterval
	speed := math.Hypot(velocityX, velocityY)
	if speed > a.cfg.MaxStepPerTick && speed > 0 {
		scale := a.cfg.MaxStepPerTick / speed
		velocityX *= scale
		velocityY *= scale
	}
	return velocityX, velocityY
}

func (a *SnapshotInterpolationArbiter) recordSample(sample RenderSample) RenderSample {
	a.stats.Samples++
	switch sample.Mode {
	case sampleModeExtrapolated:
		a.stats.Extrapolated++
	case sampleModeFrozen:
		a.stats.Frozen++
	}
	return sample
}

func (a *SnapshotInterpolationArbiter) clearFreezeState() {
	a.frozen = false
	a.frozenTick = 0
	a.frozenSourceTick = 0
	a.frozenX = 0
	a.frozenY = 0
	a.resumeTick = 0
}

func isTeleport(previous, next PeerSnapshot, maxStepPerTick float64) bool {
	tickInterval := next.Tick - previous.Tick
	if tickInterval <= 0 {
		return false
	}
	limit := maxStepPerTick * float64(tickInterval)
	return math.Hypot(next.X-previous.X, next.Y-previous.Y) > limit
}

func validInterpolationConfig(cfg InterpolationConfig) bool {
	return cfg.RenderDelayTicks >= 0 &&
		cfg.MaxSnapshots > 0 &&
		finiteFloat(cfg.MaxStepPerTick) &&
		cfg.MaxStepPerTick > 0
}

func validStats(stats InterpolationStats) bool {
	return stats.Submitted >= 0 &&
		stats.Accepted >= 0 &&
		stats.Rejected >= 0 &&
		stats.Dropped >= 0 &&
		stats.Extrapolated >= 0 &&
		stats.Frozen >= 0 &&
		stats.Teleports >= 0 &&
		stats.Samples >= 0
}

func finiteFloat(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}
