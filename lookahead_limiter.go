package task

import (
	"bytes"
	"encoding/gob"
	"errors"
	"sync"
)

// Errors reported while feeding blocks and restoring limiter state.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrBadSnapshot    = errors.New("malformed limiter snapshot")
)

// LimiterConfig carries the delay depth, sample ceiling and gain envelope
// bounds. Gains are expressed in thousandths, where 1000 is unity.
type LimiterConfig struct {
	BlockSamples    int
	LookaheadBlocks int
	Ceiling         int
	FloorGain       int
	ReleaseStep     int
}

// LimiterBlock describes one processed block. Ready reports whether the block
// leaving the lookahead delay produced output samples.
type LimiterBlock struct {
	Block       int
	Ready       bool
	Output      []int
	Peak        int
	TargetGain  int
	AppliedGain int
	Clipped     int
}

// LimiterStats reports block, attenuation and clipping counters.
type LimiterStats struct {
	Blocks      int
	Limited     int
	Clipped     int
	DeepestGain int
	Releases    int
}

// delayEntry keeps one input block together with the gain it carried when it
// entered the lookahead delay.
type delayEntry struct {
	Block   int
	Peak    int
	Gain    int
	Samples []int
}

// snapshotDelayEntry is the on-wire representation of a delayed block.
type snapshotDelayEntry struct {
	Block   int
	Peak    int
	Gain    int
	Samples []int
}

// snapshotPayload is the full state that must survive a snapshot round trip.
type snapshotPayload struct {
	Config     LimiterConfig
	Delay      []snapshotDelayEntry
	Gain       int
	BlockCount int
	Stats      LimiterStats
}

const (
	unityGain     = 1000
	snapshotMagic = "LAL1"
)

// LookaheadLimiter owns the delay blocks and the gain reduction envelope.
type LookaheadLimiter struct {
	cfg        LimiterConfig
	mu         sync.Mutex
	delay      []delayEntry
	gain       int
	blockCount int
	limited    int
	clipped    int
	deepest    int
	releases   int
}

// NewLookaheadLimiter builds an empty limiter from the given config.
func NewLookaheadLimiter(cfg LimiterConfig) (*LookaheadLimiter, error) {
	if err := validateConfig(cfg); err != nil {
		return nil, err
	}
	return newLimiter(cfg), nil
}

func validateConfig(cfg LimiterConfig) error {
	if cfg.BlockSamples <= 0 ||
		cfg.LookaheadBlocks < 1 ||
		cfg.Ceiling <= 0 ||
		cfg.FloorGain < 0 || cfg.FloorGain > unityGain ||
		cfg.ReleaseStep <= 0 || cfg.ReleaseStep > unityGain {
		return ErrInvalidRequest
	}
	return nil
}

func newLimiter(cfg LimiterConfig) *LookaheadLimiter {
	return &LookaheadLimiter{
		cfg:     cfg,
		gain:    unityGain,
		deepest: unityGain,
	}
}

// Config returns the configuration the limiter was built with.
func (l *LookaheadLimiter) Config() LimiterConfig {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg
}

// ProcessBlock pushes one input block into the lookahead delay.
func (l *LookaheadLimiter) ProcessBlock(input []int) (LimiterBlock, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if len(input) != l.cfg.BlockSamples {
		return LimiterBlock{}, ErrInvalidRequest
	}
	for _, sample := range input {
		if sample < 0 {
			return LimiterBlock{}, ErrInvalidRequest
		}
	}

	blockNum := l.blockCount
	peak := 0
	for _, sample := range input {
		if sample > peak {
			peak = sample
		}
	}

	target := unityGain
	if peak > l.cfg.Ceiling {
		target = l.cfg.Ceiling * unityGain / peak
		if target < l.cfg.FloorGain {
			target = l.cfg.FloorGain
		}
		// Attack only deepens attenuation; an over-limit block never rebounds.
		if target < l.gain {
			l.gain = target
		}
		l.limited++
		if l.gain < l.deepest {
			l.deepest = l.gain
		}
	} else if l.gain < unityGain {
		// Release happens only on a block whose peak is within the ceiling.
		l.gain += l.cfg.ReleaseStep
		if l.gain > unityGain {
			l.gain = unityGain
		}
		l.releases++
	}

	samples := append([]int(nil), input...)
	entry := delayEntry{
		Block:   blockNum,
		Peak:    peak,
		Gain:    l.gain,
		Samples: samples,
	}
	l.delay = append(l.delay, entry)
	l.blockCount++

	if len(l.delay) <= l.cfg.LookaheadBlocks {
		return LimiterBlock{
			Block:       blockNum,
			Ready:       false,
			Peak:        peak,
			TargetGain:  target,
			AppliedGain: l.gain,
		}, nil
	}

	emitted := l.delay[0]
	l.delay = l.delay[1:]
	return l.render(emitted), nil
}

// render scales and clips a delayed block using the gain it carried on entry.
func (l *LookaheadLimiter) render(entry delayEntry) LimiterBlock {
	output := make([]int, len(entry.Samples))
	clipped := 0
	for i, sample := range entry.Samples {
		scaled := sample * entry.Gain / unityGain
		if scaled > l.cfg.Ceiling {
			scaled = l.cfg.Ceiling
			clipped++
		}
		output[i] = scaled
	}
	l.clipped += clipped
	return LimiterBlock{
		Block:       entry.Block,
		Ready:       true,
		Output:      output,
		Peak:        entry.Peak,
		TargetGain:  entry.Gain,
		AppliedGain: entry.Gain,
		Clipped:     clipped,
	}
}

// Flush drains every block still held in the lookahead delay.
func (l *LookaheadLimiter) Flush() []LimiterBlock {
	l.mu.Lock()
	defer l.mu.Unlock()

	drained := make([]LimiterBlock, 0, len(l.delay))
	for _, entry := range l.delay {
		drained = append(drained, l.render(entry))
	}
	l.delay = nil
	return drained
}

// Gain returns the current gain in thousandths.
func (l *LookaheadLimiter) Gain() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.gain
}

// PendingDelay reports how many blocks are still inside the lookahead delay.
func (l *LookaheadLimiter) PendingDelay() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.delay)
}

// BlockCount reports how many input blocks have been accepted.
func (l *LookaheadLimiter) BlockCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.blockCount
}

// Stats reports attenuation and clipping counters.
func (l *LookaheadLimiter) Stats() LimiterStats {
	l.mu.Lock()
	defer l.mu.Unlock()
	return LimiterStats{
		Blocks:      l.blockCount,
		Limited:     l.limited,
		Clipped:     l.clipped,
		DeepestGain: l.deepest,
		Releases:    l.releases,
	}
}

// Reset clears the delay, envelope and counters but keeps the configuration.
func (l *LookaheadLimiter) Reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.delay = nil
	l.gain = unityGain
	l.blockCount = 0
	l.limited = 0
	l.clipped = 0
	l.deepest = unityGain
	l.releases = 0
}

// Snapshot exports delay blocks, the envelope and all counters.
func (l *LookaheadLimiter) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	payload := snapshotPayload{
		Config:     l.cfg,
		Delay:      make([]snapshotDelayEntry, len(l.delay)),
		Gain:       l.gain,
		BlockCount: l.blockCount,
		Stats: LimiterStats{
			Blocks:      l.blockCount,
			Limited:     l.limited,
			Clipped:     l.clipped,
			DeepestGain: l.deepest,
			Releases:    l.releases,
		},
	}
	for i, entry := range l.delay {
		payload.Delay[i] = snapshotDelayEntry{
			Block:   entry.Block,
			Peak:    entry.Peak,
			Gain:    entry.Gain,
			Samples: append([]int(nil), entry.Samples...),
		}
	}

	var buffer bytes.Buffer
	buffer.WriteString(snapshotMagic)
	if err := gob.NewEncoder(&buffer).Encode(&payload); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

// Restore replaces the limiter state from a snapshot.
func (l *LookaheadLimiter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	reader := bytes.NewReader(data)
	magic := make([]byte, len(snapshotMagic))
	if n, err := reader.Read(magic); err != nil || n != len(snapshotMagic) || string(magic) != snapshotMagic {
		return ErrBadSnapshot
	}
	if err := gob.NewDecoder(reader).Decode(&payload); err != nil {
		return ErrBadSnapshot
	}
	if err := validateConfig(payload.Config); err != nil {
		return ErrBadSnapshot
	}
	if payload.Gain < payload.Config.FloorGain || payload.Gain > unityGain {
		return ErrBadSnapshot
	}
	if len(payload.Delay) > payload.Config.LookaheadBlocks {
		return ErrBadSnapshot
	}
	for _, entry := range payload.Delay {
		if len(entry.Samples) != payload.Config.BlockSamples || entry.Gain < payload.Config.FloorGain || entry.Gain > unityGain {
			return ErrBadSnapshot
		}
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	l.cfg = payload.Config
	l.delay = make([]delayEntry, len(payload.Delay))
	for i, entry := range payload.Delay {
		l.delay[i] = delayEntry{
			Block:   entry.Block,
			Peak:    entry.Peak,
			Gain:    entry.Gain,
			Samples: append([]int(nil), entry.Samples...),
		}
	}
	l.gain = payload.Gain
	l.blockCount = payload.BlockCount
	l.limited = payload.Stats.Limited
	l.clipped = payload.Stats.Clipped
	l.deepest = payload.Stats.DeepestGain
	l.releases = payload.Stats.Releases
	return nil
}
