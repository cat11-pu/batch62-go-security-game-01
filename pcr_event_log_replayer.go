package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/gob"
	"errors"
	"sync"
)

// Errors reported while loading, replaying and verifying measured boot event
// logs.
var (
	ErrInvalidEvent    = errors.New("invalid event record")
	ErrSequenceGap     = errors.New("event sequence gap")
	ErrDigestTooLong   = errors.New("event digest exceeds limit")
	ErrEventLimit      = errors.New("event log exceeds limit")
	ErrIndexRange      = errors.New("pcr index out of range")
	ErrNoLog           = errors.New("no event log loaded")
	ErrLogUntrusted    = errors.New("event log untrusted")
	ErrBadReport       = errors.New("malformed register report")
	ErrRegisterMissing = errors.New("reported register missing")
	ErrDigestMismatch  = errors.New("register digest mismatch")
	ErrBadSnapshot     = errors.New("malformed replay snapshot")
)

const (
	minPcrIndex     = 0
	maxPcrIndex     = 23
	shadowSize      = sha256.Size
	separatorType   = "separator"
	snapshotMagic   = "pcr-replay-gob-v1"
	verdictTrusted  = "trusted"
	reasonUntrusted = "event log untrusted"
	reasonNoLog     = "no event log loaded"
	reasonBadReport = "malformed register report"
	reasonMissing   = "reported register missing"
	reasonMismatch  = "register digest mismatch"
)

// PcrReplayConfig carries the bounds applied to one event log. A non-positive
// value means no bound.
type PcrReplayConfig struct {
	MaxEvents      int
	MaxDigestBytes int
}

// PcrEvent is one measured boot event record.
type PcrEvent struct {
	Index    int
	Sequence int
	Type     string
	Digest   []byte
}

// PcrReport is one register value reported by the device.
type PcrReport struct {
	Index  int
	Digest []byte
}

// PcrVerdict is the outcome of comparing shadow registers with a device
// report. Compared is zero whenever the verdict is not trusted.
type PcrVerdict struct {
	Trusted  bool
	Reason   string
	Compared int
	Events   int
	Stages   int
}

// PcrStats reports the replay state.
type PcrStats struct {
	Indices    int
	Events     int
	Separators int
	Loaded     bool
	Untrusted  bool
}

// pcrIndexState is the per-index shadow register and bookkeeping.
type pcrIndexState struct {
	Shadow     [shadowSize]byte
	LastSeq    int
	Stage      int
	EventCount int
}

// snapshotState is the serialized form of the whole replay state.
type snapshotState struct {
	Config     PcrReplayConfig
	Entries    []PcrEvent
	States     map[int]*pcrIndexState
	Separators int
	Untrusted  bool
}

// PcrEventLogReplayer replays a measured boot event log into shadow registers
// and compares them with a device report.
type PcrEventLogReplayer struct {
	cfg        PcrReplayConfig
	mu         sync.Mutex
	entries    []PcrEvent
	states     map[int]*pcrIndexState
	separators int
	untrusted  bool
}

// NewPcrEventLogReplayer builds an empty replayer with the given bounds.
func NewPcrEventLogReplayer(cfg PcrReplayConfig) *PcrEventLogReplayer {
	return &PcrEventLogReplayer{
		cfg:    cfg,
		states: map[int]*pcrIndexState{},
	}
}

// Config returns the bounds the replayer was built with.
func (r *PcrEventLogReplayer) Config() PcrReplayConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

// LoadLog replaces the current log and replays every entry in order.
func (r *PcrEventLogReplayer) LoadLog(entries []PcrEvent) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.untrusted {
		return ErrLogUntrusted
	}

	r.resetLocked()
	for _, ev := range entries {
		if err := r.applyEventLocked(ev); err != nil {
			r.failLocked()
			return err
		}
	}
	return nil
}

// AppendEvent replays one additional event record.
func (r *PcrEventLogReplayer) AppendEvent(ev PcrEvent) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.untrusted {
		return ErrLogUntrusted
	}
	if err := r.applyEventLocked(ev); err != nil {
		r.failLocked()
		return err
	}
	return nil
}

// Shadow returns the current shadow value of one index.
func (r *PcrEventLogReplayer) Shadow(index int) ([]byte, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	state, ok := r.states[index]
	if !ok {
		return nil, false
	}
	return append([]byte(nil), state.Shadow[:]...), true
}

// Stage returns the current stage of one index.
func (r *PcrEventLogReplayer) Stage(index int) (int, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	state, ok := r.states[index]
	if !ok {
		return 0, false
	}
	return state.Stage, true
}

// EventCount returns the number of extended (non-separator) events of one
// index.
func (r *PcrEventLogReplayer) EventCount(index int) int {
	r.mu.Lock()
	defer r.mu.Unlock()

	if state, ok := r.states[index]; ok {
		return state.EventCount
	}
	return 0
}

// VerifyReport compares every reported register with the shadow registers.
func (r *PcrEventLogReplayer) VerifyReport(report []PcrReport) (PcrVerdict, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.untrusted {
		return PcrVerdict{Reason: reasonUntrusted}, ErrLogUntrusted
	}
	if len(r.entries) == 0 {
		return PcrVerdict{Reason: reasonNoLog}, ErrNoLog
	}
	if len(report) == 0 {
		return PcrVerdict{Reason: reasonBadReport}, ErrBadReport
	}

	seen := make(map[int]struct{}, len(report))
	for _, item := range report {
		if _, dup := seen[item.Index]; dup {
			return PcrVerdict{Reason: reasonBadReport}, ErrBadReport
		}
		seen[item.Index] = struct{}{}
		if len(item.Digest) != shadowSize {
			return PcrVerdict{Reason: reasonBadReport}, ErrBadReport
		}
	}

	events := 0
	for _, state := range r.states {
		events += state.EventCount
	}

	for index := range r.states {
		if _, covered := seen[index]; !covered {
			return PcrVerdict{
				Reason: reasonMissing,
				Events: events,
				Stages: r.separators,
			}, ErrRegisterMissing
		}
	}

	zeroDigest := make([]byte, shadowSize)
	for _, item := range report {
		state, ok := r.states[item.Index]
		if !ok || bytes.Equal(item.Digest, zeroDigest) || !bytes.Equal(item.Digest, state.Shadow[:]) {
			return PcrVerdict{
				Reason: reasonMismatch,
				Events: events,
				Stages: r.separators,
			}, ErrDigestMismatch
		}
	}

	return PcrVerdict{
		Trusted:  true,
		Reason:   verdictTrusted,
		Compared: len(report),
		Events:   events,
		Stages:   r.separators,
	}, nil
}

// Reset clears the log, the shadow registers and the untrusted state.
func (r *PcrEventLogReplayer) Reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.resetLocked()
}

// Stats reports loaded indices, events, separators and the untrusted state.
func (r *PcrEventLogReplayer) Stats() PcrStats {
	r.mu.Lock()
	defer r.mu.Unlock()

	events := 0
	for _, state := range r.states {
		events += state.EventCount
	}
	return PcrStats{
		Indices:    len(r.states),
		Events:     events,
		Separators: r.separators,
		Loaded:     len(r.entries) > 0,
		Untrusted:  r.untrusted,
	}
}

// Snapshot exports the complete replay state.
func (r *PcrEventLogReplayer) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	payload := snapshotState{
		Config:     r.cfg,
		Entries:    cloneEvents(r.entries),
		States:     cloneStates(r.states),
		Separators: r.separators,
		Untrusted:  r.untrusted,
	}

	var buffer bytes.Buffer
	buffer.WriteString(snapshotMagic)
	if err := gob.NewEncoder(&buffer).Encode(&payload); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

// Restore replaces the whole replay state from a snapshot.
func (r *PcrEventLogReplayer) Restore(data []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if len(data) <= len(snapshotMagic) || string(data[:len(snapshotMagic)]) != snapshotMagic {
		return ErrBadSnapshot
	}

	var payload snapshotState
	if err := gob.NewDecoder(bytes.NewReader(data[len(snapshotMagic):])).Decode(&payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.States == nil {
		return ErrBadSnapshot
	}
	for index, state := range payload.States {
		if index < minPcrIndex || index > maxPcrIndex || state == nil || state.Stage < 1 || state.LastSeq < 0 || state.EventCount < 0 {
			return ErrBadSnapshot
		}
	}

	r.cfg = payload.Config
	r.entries = cloneEvents(payload.Entries)
	r.states = cloneStates(payload.States)
	r.separators = payload.Separators
	r.untrusted = payload.Untrusted
	return nil
}

// resetLocked drops every replayed record and shadow register.
func (r *PcrEventLogReplayer) resetLocked() {
	r.entries = nil
	r.states = map[int]*pcrIndexState{}
	r.separators = 0
	r.untrusted = false
}

// failLocked enters the terminal untrusted state and discards partial results.
func (r *PcrEventLogReplayer) failLocked() {
	r.entries = nil
	r.states = map[int]*pcrIndexState{}
	r.separators = 0
	r.untrusted = true
}

// applyEventLocked validates and replays one record into its shadow register.
func (r *PcrEventLogReplayer) applyEventLocked(ev PcrEvent) error {
	if ev.Index < minPcrIndex || ev.Index > maxPcrIndex {
		return ErrIndexRange
	}
	if r.cfg.MaxEvents > 0 && len(r.entries) >= r.cfg.MaxEvents {
		return ErrEventLimit
	}

	isSeparator := ev.Type == separatorType
	digestLen := len(ev.Digest)
	if isSeparator {
		if digestLen != 0 {
			return ErrInvalidEvent
		}
	} else {
		if digestLen == 0 {
			return ErrInvalidEvent
		}
		if r.cfg.MaxDigestBytes > 0 && digestLen > r.cfg.MaxDigestBytes {
			return ErrDigestTooLong
		}
	}

	state, ok := r.states[ev.Index]
	if !ok {
		if ev.Sequence != 1 {
			return ErrSequenceGap
		}
		state = &pcrIndexState{Stage: 1}
		r.states[ev.Index] = state
	} else if ev.Sequence != state.LastSeq+1 {
		return ErrSequenceGap
	}

	if isSeparator {
		state.Stage++
		r.separators++
	} else {
		hasher := sha256.New()
		hasher.Write(state.Shadow[:])
		hasher.Write(ev.Digest)
		copy(state.Shadow[:], hasher.Sum(nil))
		state.EventCount++
	}
	state.LastSeq = ev.Sequence

	r.entries = append(r.entries, cloneEvent(ev))
	return nil
}

func cloneEvent(ev PcrEvent) PcrEvent {
	clone := ev
	if ev.Digest != nil {
		clone.Digest = append([]byte(nil), ev.Digest...)
	}
	return clone
}

func cloneEvents(entries []PcrEvent) []PcrEvent {
	if entries == nil {
		return nil
	}
	cloned := make([]PcrEvent, len(entries))
	for i, ev := range entries {
		cloned[i] = cloneEvent(ev)
	}
	return cloned
}

func cloneStates(states map[int]*pcrIndexState) map[int]*pcrIndexState {
	cloned := make(map[int]*pcrIndexState, len(states))
	for index, state := range states {
		copyState := *state
		cloned[index] = &copyState
	}
	return cloned
}
