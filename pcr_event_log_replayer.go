package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// PcrEventLogReplayer replays a measured boot event log into shadow registers
// and compares them with a device report.
type PcrEventLogReplayer struct {
	cfg PcrReplayConfig
	mu  sync.Mutex
}

// NewPcrEventLogReplayer builds an empty replayer with the given bounds.
func NewPcrEventLogReplayer(cfg PcrReplayConfig) *PcrEventLogReplayer {
	return &PcrEventLogReplayer{cfg: cfg}
}

// Config returns the bounds the replayer was built with.
func (r *PcrEventLogReplayer) Config() PcrReplayConfig {
	return r.cfg
}

// LoadLog replaces the current log and replays every entry in order.
func (r *PcrEventLogReplayer) LoadLog(entries []PcrEvent) error {
	return errNotImplemented
}

// AppendEvent replays one additional event record.
func (r *PcrEventLogReplayer) AppendEvent(ev PcrEvent) error {
	return errNotImplemented
}

// Shadow returns the current shadow value of one index.
func (r *PcrEventLogReplayer) Shadow(index int) ([]byte, bool) {
	return nil, false
}

// Stage returns the current stage of one index.
func (r *PcrEventLogReplayer) Stage(index int) (int, bool) {
	return 0, false
}

// EventCount returns the number of extended (non-separator) events of one
// index.
func (r *PcrEventLogReplayer) EventCount(index int) int {
	return 0
}

// VerifyReport compares every reported register with the shadow registers.
func (r *PcrEventLogReplayer) VerifyReport(report []PcrReport) (PcrVerdict, error) {
	return PcrVerdict{}, errNotImplemented
}

// Reset clears the log, the shadow registers and the untrusted state.
func (r *PcrEventLogReplayer) Reset() {
}

// Stats reports loaded indices, events, separators and the untrusted state.
func (r *PcrEventLogReplayer) Stats() PcrStats {
	return PcrStats{}
}

// Snapshot exports the complete replay state.
func (r *PcrEventLogReplayer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole replay state from a snapshot.
func (r *PcrEventLogReplayer) Restore(data []byte) error {
	return errNotImplemented
}
