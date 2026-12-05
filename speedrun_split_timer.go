package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while timing a run, pausing it and recording splits.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrAlreadyRunning  = errors.New("run already started")
	ErrNotRunning      = errors.New("run not started")
	ErrFrameOrder      = errors.New("frame order violated")
	ErrAlreadyPaused   = errors.New("run already paused")
	ErrNotPaused       = errors.New("run not paused")
	ErrPauseBudget     = errors.New("pause budget exceeded")
	ErrInvalidSplit    = errors.New("invalid checkpoint index")
	ErrSplitBudget     = errors.New("split budget exceeded")
	ErrAlreadyFinished = errors.New("run already finished")
	ErrBadSnapshot     = errors.New("malformed timer snapshot")
)

// TimerConfig carries the segment count and pause interval budgets.
type TimerConfig struct {
	MaxSegments int
	MaxPauses   int
}

// Split is one checkpoint recorded in the current run.
type Split struct {
	Index   int
	Frame   uint64
	Elapsed uint64
	Delta   uint64
}

// RunSummary describes one finished run.
type RunSummary struct {
	StartFrame uint64
	EndFrame   uint64
	Total      uint64
	Segments   int
	Pauses     int
}

// TimerStats reports run, split and pause counters.
type TimerStats struct {
	Runs        int
	Finished    int
	Segments    int
	Pauses      int
	BestEntries int
}

// SpeedrunSplitTimer owns the current run, its pause intervals and the
// historical best splits.
type SpeedrunSplitTimer struct {
	cfg TimerConfig
	mu  sync.Mutex
}

// NewSpeedrunSplitTimer builds an empty timer with the given budgets.
func NewSpeedrunSplitTimer(cfg TimerConfig) *SpeedrunSplitTimer {
	return &SpeedrunSplitTimer{cfg: cfg}
}

// Config returns the budgets the timer was built with.
func (t *SpeedrunSplitTimer) Config() TimerConfig {
	return t.cfg
}

// Start opens a new run at the given logical frame.
func (t *SpeedrunSplitTimer) Start(frame uint64) error {
	return errNotImplemented
}

// Pause opens a pause interval at the given logical frame.
func (t *SpeedrunSplitTimer) Pause(frame uint64) error {
	return errNotImplemented
}

// Resume closes the open pause interval at the given logical frame.
func (t *SpeedrunSplitTimer) Resume(frame uint64) error {
	return errNotImplemented
}

// Checkpoint records one numbered split of the current run.
func (t *SpeedrunSplitTimer) Checkpoint(index int, frame uint64) (Split, error) {
	return Split{}, errNotImplemented
}

// Finish seals the current run and returns its summary.
func (t *SpeedrunSplitTimer) Finish(frame uint64) (RunSummary, error) {
	return RunSummary{}, errNotImplemented
}

// Reset clears the current run while keeping the historical best splits.
func (t *SpeedrunSplitTimer) Reset() error {
	return errNotImplemented
}

// Best returns the historical best split for one checkpoint index.
func (t *SpeedrunSplitTimer) Best(index int) (Split, bool) {
	return Split{}, false
}

// Segments returns the splits of the current or last sealed run.
func (t *SpeedrunSplitTimer) Segments() []Split {
	return nil
}

// TotalFrames returns the elapsed frames of a running run.
func (t *SpeedrunSplitTimer) TotalFrames() (uint64, bool) {
	return 0, false
}

// Stats reports runs, finished runs, splits, pauses and best entries.
func (t *SpeedrunSplitTimer) Stats() TimerStats {
	return TimerStats{}
}

// Snapshot exports the current run, pause intervals and historical bests.
func (t *SpeedrunSplitTimer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole timer state from a snapshot.
func (t *SpeedrunSplitTimer) Restore(data []byte) error {
	return errNotImplemented
}
