package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

const snapshotFormat = "speedrun-split-timer/v1"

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

type timerState uint8

const (
	stateIdle timerState = iota
	stateRunning
	statePaused
	stateFinished
)

type pauseInterval struct {
	start uint64
	end   uint64
}

// SpeedrunSplitTimer owns the current run, its pause intervals and the
// historical best splits. All timing is based on logical frames only.
type SpeedrunSplitTimer struct {
	cfg TimerConfig

	mu         sync.Mutex
	state      timerState
	startFrame uint64
	lastFrame  uint64
	segments   []Split
	segmentPos map[int]int
	pauses     []pauseInterval
	pauseStart uint64
	best       map[int]Split
	runs       int
	finished   int
}

// NewSpeedrunSplitTimer builds an empty timer with the given budgets.
func NewSpeedrunSplitTimer(cfg TimerConfig) *SpeedrunSplitTimer {
	return &SpeedrunSplitTimer{
		cfg:        cfg,
		segmentPos: make(map[int]int),
		best:       make(map[int]Split),
	}
}

// Config returns the budgets the timer was built with.
func (t *SpeedrunSplitTimer) Config() TimerConfig {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.cfg
}

// Start opens a new run at the given logical frame.
func (t *SpeedrunSplitTimer) Start(frame uint64) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.cfg.MaxSegments <= 0 || t.cfg.MaxPauses <= 0 {
		return ErrInvalidRequest
	}
	if t.state != stateIdle {
		return ErrAlreadyRunning
	}

	t.state = stateRunning
	t.startFrame = frame
	t.lastFrame = frame
	t.segments = nil
	t.segmentPos = make(map[int]int)
	t.pauses = nil
	t.runs++
	return nil
}

// Pause opens a pause interval at the given logical frame.
func (t *SpeedrunSplitTimer) Pause(frame uint64) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	switch t.state {
	case stateIdle:
		return ErrNotRunning
	case stateFinished:
		return ErrAlreadyFinished
	case statePaused:
		return ErrAlreadyPaused
	}
	if err := t.checkFrame(frame); err != nil {
		return err
	}
	if len(t.pauses) >= t.cfg.MaxPauses {
		return ErrPauseBudget
	}

	t.state = statePaused
	t.pauseStart = frame
	t.lastFrame = frame
	return nil
}

// Resume closes the open pause interval at the given logical frame.
func (t *SpeedrunSplitTimer) Resume(frame uint64) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	switch t.state {
	case stateIdle:
		return ErrNotRunning
	case stateFinished:
		return ErrAlreadyFinished
	case stateRunning:
		return ErrNotPaused
	}
	if err := t.checkFrame(frame); err != nil {
		return err
	}

	t.appendPause(pauseInterval{start: t.pauseStart, end: frame})
	t.state = stateRunning
	t.lastFrame = frame
	return nil
}

// Checkpoint records one numbered split of the current run.
func (t *SpeedrunSplitTimer) Checkpoint(index int, frame uint64) (Split, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.state == stateFinished {
		return Split{}, nil
	}
	if t.state == stateIdle {
		return Split{}, ErrNotRunning
	}
	if index <= 0 {
		return Split{}, ErrInvalidSplit
	}
	if index > t.cfg.MaxSegments {
		return Split{}, ErrSplitBudget
	}
	if err := t.checkFrame(frame); err != nil {
		return Split{}, err
	}

	t.lastFrame = frame
	if pos, ok := t.segmentPos[index]; ok {
		return t.segments[pos], nil
	}
	if len(t.segments) >= t.cfg.MaxSegments {
		return Split{}, ErrSplitBudget
	}

	elapsed := t.elapsedAt(frame)
	delta := elapsed
	if n := len(t.segments); n > 0 {
		delta = elapsed - t.segments[n-1].Elapsed
	}
	split := Split{
		Index:   index,
		Frame:   frame,
		Elapsed: elapsed,
		Delta:   delta,
	}
	t.segmentPos[index] = len(t.segments)
	t.segments = append(t.segments, split)
	return split, nil
}

// Finish seals the current run and returns its summary.
func (t *SpeedrunSplitTimer) Finish(frame uint64) (RunSummary, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	switch t.state {
	case stateIdle:
		return RunSummary{}, ErrNotRunning
	case stateFinished:
		return RunSummary{}, ErrAlreadyFinished
	}
	if err := t.checkFrame(frame); err != nil {
		return RunSummary{}, err
	}

	t.lastFrame = frame
	if t.state == statePaused {
		t.appendPause(pauseInterval{start: t.pauseStart, end: frame})
	}
	t.state = stateFinished

	total := t.elapsedAt(frame)
	t.sealBest()
	t.finished++

	return RunSummary{
		StartFrame: t.startFrame,
		EndFrame:   frame,
		Total:      total,
		Segments:   len(t.segments),
		Pauses:     t.pauseCount(),
	}, nil
}

// Reset clears the current run while keeping the historical best splits.
func (t *SpeedrunSplitTimer) Reset() error {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.state = stateIdle
	t.startFrame = 0
	t.lastFrame = 0
	t.segments = nil
	t.segmentPos = make(map[int]int)
	t.pauses = nil
	t.pauseStart = 0
	return nil
}

// Best returns the historical best split for one checkpoint index.
func (t *SpeedrunSplitTimer) Best(index int) (Split, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if index <= 0 {
		return Split{}, false
	}
	split, ok := t.best[index]
	return split, ok
}

// Segments returns the splits of the current or last sealed run.
func (t *SpeedrunSplitTimer) Segments() []Split {
	t.mu.Lock()
	defer t.mu.Unlock()

	if len(t.segments) == 0 {
		return nil
	}
	out := make([]Split, len(t.segments))
	copy(out, t.segments)
	return out
}

// TotalFrames returns the elapsed frames of a running run.
func (t *SpeedrunSplitTimer) TotalFrames() (uint64, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.state != stateRunning && t.state != statePaused {
		return 0, false
	}
	return t.elapsedAt(t.lastFrame), true
}

// Stats reports runs, finished runs, splits, pauses and best entries.
func (t *SpeedrunSplitTimer) Stats() TimerStats {
	t.mu.Lock()
	defer t.mu.Unlock()

	return TimerStats{
		Runs:        t.runs,
		Finished:    t.finished,
		Segments:    len(t.segments),
		Pauses:      t.pauseCount(),
		BestEntries: len(t.best),
	}
}

type snapshotPause struct {
	Start uint64 `json:"start"`
	End   uint64 `json:"end"`
}

type snapshotBest struct {
	Split Split `json:"split"`
}

type snapshotState struct {
	Format     string          `json:"format"`
	Config     TimerConfig     `json:"config"`
	State      string          `json:"state"`
	StartFrame uint64          `json:"start_frame"`
	LastFrame  uint64          `json:"last_frame"`
	Segments   []Split         `json:"segments"`
	Pauses     []snapshotPause `json:"pauses"`
	PauseStart *uint64         `json:"pause_start,omitempty"`
	Best       []Split         `json:"best"`
	Runs       int             `json:"runs"`
	Finished   int             `json:"finished"`
}

// Snapshot exports the current run, pause intervals and historical bests.
func (t *SpeedrunSplitTimer) Snapshot() ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	snap := snapshotState{
		Format:     snapshotFormat,
		Config:     t.cfg,
		State:      t.stateName(),
		StartFrame: t.startFrame,
		LastFrame:  t.lastFrame,
		Segments:   append([]Split(nil), t.segments...),
		Runs:       t.runs,
		Finished:   t.finished,
	}
	for _, p := range t.pauses {
		snap.Pauses = append(snap.Pauses, snapshotPause{Start: p.start, End: p.end})
	}
	if t.state == statePaused {
		start := t.pauseStart
		snap.PauseStart = &start
	}
	for index, split := range t.best {
		entry := split
		entry.Index = index
		snap.Best = append(snap.Best, entry)
	}
	sort.Slice(snap.Best, func(i, j int) bool {
		return snap.Best[i].Index < snap.Best[j].Index
	})

	data, err := json.Marshal(snap)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole timer state from a snapshot.
func (t *SpeedrunSplitTimer) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snap snapshotState
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Format != snapshotFormat {
		return ErrBadSnapshot
	}

	state, ok := parseStateName(snap.State)
	if !ok {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(&snap, state); err != nil {
		return ErrBadSnapshot
	}

	pauses := make([]pauseInterval, len(snap.Pauses))
	for i, p := range snap.Pauses {
		pauses[i] = pauseInterval{start: p.Start, end: p.End}
	}
	segments := append([]Split(nil), snap.Segments...)
	segmentPos := make(map[int]int, len(segments))
	for i, split := range segments {
		segmentPos[split.Index] = i
	}
	best := make(map[int]Split, len(snap.Best))
	for _, split := range snap.Best {
		best[split.Index] = split
	}

	pauseStart := uint64(0)
	if snap.PauseStart != nil {
		pauseStart = *snap.PauseStart
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	t.cfg = snap.Config
	t.state = state
	t.startFrame = snap.StartFrame
	t.lastFrame = snap.LastFrame
	t.segments = segments
	t.segmentPos = segmentPos
	t.pauses = pauses
	t.pauseStart = pauseStart
	t.best = best
	t.runs = snap.Runs
	t.finished = snap.Finished
	return nil
}

func (t *SpeedrunSplitTimer) checkFrame(frame uint64) error {
	if frame < t.startFrame || frame < t.lastFrame {
		return ErrFrameOrder
	}
	return nil
}

func (t *SpeedrunSplitTimer) elapsedAt(frame uint64) uint64 {
	raw := frame - t.startFrame
	removed := uint64(0)
	for _, p := range t.pauses {
		if p.start >= frame {
			break
		}
		end := p.end
		if end > frame {
			end = frame
		}
		if p.start < end {
			removed += end - p.start
		}
	}
	if t.state == statePaused && frame >= t.pauseStart {
		removed += frame - t.pauseStart
	}
	if removed > raw {
		return 0
	}
	return raw - removed
}

func (t *SpeedrunSplitTimer) appendPause(p pauseInterval) {
	t.pauses = append(t.pauses, p)
	out := t.pauses[:0]
	for _, current := range t.pauses {
		if len(out) == 0 || current.start > out[len(out)-1].end {
			out = append(out, current)
			continue
		}
		if current.end > out[len(out)-1].end {
			out[len(out)-1].end = current.end
		}
	}
	t.pauses = out
}

func (t *SpeedrunSplitTimer) pauseCount() int {
	count := len(t.pauses)
	if t.state == statePaused {
		if count == 0 || t.pauseStart > t.pauses[count-1].end {
			count++
		}
	}
	return count
}

func (t *SpeedrunSplitTimer) sealBest() {
	for _, split := range t.segments {
		old, ok := t.best[split.Index]
		if !ok || split.Delta < old.Delta {
			t.best[split.Index] = split
		}
	}
}

func (t *SpeedrunSplitTimer) stateName() string {
	switch t.state {
	case stateRunning:
		return "running"
	case statePaused:
		return "paused"
	case stateFinished:
		return "finished"
	default:
		return "idle"
	}
}

func parseStateName(name string) (timerState, bool) {
	switch name {
	case "idle":
		return stateIdle, true
	case "running":
		return stateRunning, true
	case "paused":
		return statePaused, true
	case "finished":
		return stateFinished, true
	default:
		return stateIdle, false
	}
}

func validateSnapshot(snap *snapshotState, state timerState) error {
	if snap.Runs < 0 || snap.Finished < 0 || snap.Finished > snap.Runs {
		return ErrBadSnapshot
	}
	if state == stateIdle {
		if snap.PauseStart != nil || snap.StartFrame != 0 || snap.LastFrame != 0 || len(snap.Segments) != 0 || len(snap.Pauses) != 0 {
			return ErrBadSnapshot
		}
	} else {
		if snap.Config.MaxSegments <= 0 || snap.Config.MaxPauses <= 0 {
			return ErrBadSnapshot
		}
		if snap.LastFrame < snap.StartFrame {
			return ErrBadSnapshot
		}
	}
	if len(snap.Segments) > snap.Config.MaxSegments && snap.Config.MaxSegments > 0 {
		return ErrBadSnapshot
	}
	if len(snap.Pauses) > snap.Config.MaxPauses && snap.Config.MaxPauses > 0 {
		return ErrBadSnapshot
	}

	seen := make(map[int]bool, len(snap.Segments))
	var lastFrame uint64
	for i, split := range snap.Segments {
		if split.Index <= 0 || (snap.Config.MaxSegments > 0 && split.Index > snap.Config.MaxSegments) || seen[split.Index] {
			return ErrBadSnapshot
		}
		if split.Frame < snap.StartFrame || (i > 0 && split.Frame < lastFrame) {
			return ErrBadSnapshot
		}
		seen[split.Index] = true
		lastFrame = split.Frame
	}

	var lastPauseEnd uint64
	for i, p := range snap.Pauses {
		if p.Start < snap.StartFrame || p.End < p.Start {
			return ErrBadSnapshot
		}
		if i > 0 && p.Start <= lastPauseEnd {
			return ErrBadSnapshot
		}
		if p.End > snap.LastFrame {
			return ErrBadSnapshot
		}
		lastPauseEnd = p.End
	}
	if state == statePaused {
		if snap.PauseStart == nil || *snap.PauseStart < snap.StartFrame || *snap.PauseStart > snap.LastFrame {
			return ErrBadSnapshot
		}
		if len(snap.Pauses) > 0 && *snap.PauseStart < snap.Pauses[len(snap.Pauses)-1].End {
			return ErrBadSnapshot
		}
	} else if snap.PauseStart != nil {
		return ErrBadSnapshot
	}
	if state == stateFinished && len(snap.Pauses) > 0 && snap.Pauses[len(snap.Pauses)-1].End > snap.LastFrame {
		return ErrBadSnapshot
	}

	for _, split := range snap.Best {
		if split.Index <= 0 || (snap.Config.MaxSegments > 0 && split.Index > snap.Config.MaxSegments) {
			return ErrBadSnapshot
		}
	}
	return nil
}
