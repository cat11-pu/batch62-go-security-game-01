package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while establishing contexts and validating received
// sequence numbers.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrContextExists   = errors.New("context already exists")
	ErrNotEstablished  = errors.New("context not established")
	ErrContextBudget   = errors.New("context budget exhausted")
	ErrContextClosed   = errors.New("context closed")
	ErrEpochRetired    = errors.New("epoch retired")
	ErrEpochUnknown    = errors.New("unknown epoch")
	ErrInvalidSequence = errors.New("invalid sequence number")
	ErrReplay          = errors.New("replayed sequence number")
	ErrWindowJump      = errors.New("sequence jump beyond window")
	ErrPacketBudget    = errors.New("packet budget exhausted")
	ErrBadSnapshot     = errors.New("malformed OSCORE snapshot")
)

// OscoreConfig carries the replay window width, context budget and accepted
// packet budget.
type OscoreConfig struct {
	WindowSize   int
	MaxContexts  int
	PacketBudget int
}

// ReplayWindow is the visible state of one receive window.
type ReplayWindow struct {
	Highest uint64
	Count   int
	Bits    uint64
}

// OscoreContextInfo describes one security context.
type OscoreContextInfo struct {
	ContextID      string
	Epoch          int
	SenderSequence uint64
	PreviousEpoch  int
	Established    bool
	Closed         bool
	Switches       int
}

// ReceiveResult reports one receive attempt.
type ReceiveResult struct {
	Accepted bool
	Replay   bool
	Previous bool
	Epoch    int
	Sequence uint64
	Highest  uint64
}

// OscoreStats reports context and packet counters.
type OscoreStats struct {
	Contexts        int
	Established     int
	Accepted        int
	Rejected        int
	RetiredAccepted int
	Switches        int
}

// OscoreContextGuard owns OSCORE security contexts, sender sequences and the
// replay windows used for current and read-only epochs.
type OscoreContextGuard struct {
	cfg OscoreConfig
	mu  sync.Mutex
}

// NewOscoreContextGuard builds an empty guard with the given configuration.
func NewOscoreContextGuard(cfg OscoreConfig) *OscoreContextGuard {
	return &OscoreContextGuard{cfg: cfg}
}

// Config returns the limits the guard was built with.
func (g *OscoreContextGuard) Config() OscoreConfig {
	return g.cfg
}

// Establish creates one security context at the given epoch.
func (g *OscoreContextGuard) Establish(contextID string, epoch int) error {
	return errNotImplemented
}

// SwitchEpoch retires the current epoch into a read-only window and starts the
// next epoch.
func (g *OscoreContextGuard) SwitchEpoch(contextID string) (int, error) {
	return 0, errNotImplemented
}

// NextSenderSequence consumes and returns the next sending sequence number of
// the current epoch.
func (g *OscoreContextGuard) NextSenderSequence(contextID string) (uint64, error) {
	return 0, errNotImplemented
}

// Receive validates one received sequence number for the given epoch.
func (g *OscoreContextGuard) Receive(contextID string, epoch int, sequence uint64) (ReceiveResult, error) {
	return ReceiveResult{}, errNotImplemented
}

// Window returns the current receive window of one context.
func (g *OscoreContextGuard) Window(contextID string) (ReplayWindow, bool) {
	return ReplayWindow{}, false
}

// Lookup returns the state summary of one context.
func (g *OscoreContextGuard) Lookup(contextID string) (OscoreContextInfo, bool) {
	return OscoreContextInfo{}, false
}

// Close closes one context. Closing twice is accepted.
func (g *OscoreContextGuard) Close(contextID string) error {
	return errNotImplemented
}

// Stats reports context, packet and epoch counters.
func (g *OscoreContextGuard) Stats() OscoreStats {
	return OscoreStats{}
}

// Snapshot exports contexts, epochs, sender sequences, windows and counters.
func (g *OscoreContextGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot.
func (g *OscoreContextGuard) Restore(data []byte) error {
	return errNotImplemented
}
