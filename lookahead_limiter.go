package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// LookaheadLimiter owns the delay blocks and the gain reduction envelope.
type LookaheadLimiter struct {
	cfg LimiterConfig
	mu  sync.Mutex
}

// NewLookaheadLimiter builds an empty limiter from the given config.
func NewLookaheadLimiter(cfg LimiterConfig) (*LookaheadLimiter, error) {
	return nil, errNotImplemented
}

// Config returns the configuration the limiter was built with.
func (l *LookaheadLimiter) Config() LimiterConfig {
	return LimiterConfig{}
}

// ProcessBlock pushes one input block into the lookahead delay.
func (l *LookaheadLimiter) ProcessBlock(input []int) (LimiterBlock, error) {
	return LimiterBlock{}, errNotImplemented
}

// Flush drains every block still held in the lookahead delay.
func (l *LookaheadLimiter) Flush() []LimiterBlock {
	return nil
}

// Gain returns the current gain in thousandths.
func (l *LookaheadLimiter) Gain() int {
	return 0
}

// PendingDelay reports how many blocks are still inside the lookahead delay.
func (l *LookaheadLimiter) PendingDelay() int {
	return 0
}

// BlockCount reports how many input blocks have been accepted.
func (l *LookaheadLimiter) BlockCount() int {
	return 0
}

// Stats reports attenuation and clipping counters.
func (l *LookaheadLimiter) Stats() LimiterStats {
	return LimiterStats{}
}

// Reset clears the delay, envelope and counters but keeps the configuration.
func (l *LookaheadLimiter) Reset() {}

// Snapshot exports delay blocks, the envelope and all counters.
func (l *LookaheadLimiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the limiter state from a snapshot.
func (l *LookaheadLimiter) Restore(data []byte) error {
	return errNotImplemented
}
