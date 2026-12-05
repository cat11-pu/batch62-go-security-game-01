package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while casting, hooking, collecting frame operations and
// resolving line tension.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrInvalidConfig   = errors.New("invalid phase table")
	ErrAlreadyFishing  = errors.New("player already has an active fishing session")
	ErrSessionNotFound = errors.New("fishing session not found")
	ErrNotWaiting      = errors.New("fishing session is not waiting for a bite")
	ErrNotFighting     = errors.New("fishing session is not in the fighting phase")
	ErrSessionClosed   = errors.New("fishing session is already closed")
	ErrOutOfOrder      = errors.New("operation number moved backwards")
	ErrOpBudget        = errors.New("frame operation budget exhausted")
	ErrFrameBackwards  = errors.New("frame moved backwards")
	ErrBadSnapshot     = errors.New("malformed fishing snapshot")
)

// Fish phase kinds used by the derivation table.
const (
	PhaseStruggle = "struggle"
	PhaseRest     = "rest"
)

// Fishing session states reported by FishingSession.State.
const (
	FishWaiting  = "waiting"
	FishFighting = "fighting"
	FishCaught   = "caught"
	FishBroken   = "broken"
	FishEnded    = "ended"
)

// PhaseSpan is one entry of the deterministic fish phase table.
type PhaseSpan struct {
	Kind   string
	Frames int64
}

// FishingConfig carries the tension and reel budgets plus the phase table.
type FishingConfig struct {
	TensionLimit    int
	ReelTarget      int
	ReelGain        int
	StruggleTension int
	MaxOpsPerFrame  int
	PhaseTable      []PhaseSpan
}

// FishingSession is one cast and the fight that follows the bite.
type FishingSession struct {
	PlayerID   string
	CastID     string
	State      string
	CastFrame  int64
	HookFrame  int64
	Phase      string
	Tension    int
	Reel       int
	SettledOps int
	LastOpNo   int64
	PendingOps int
}

// FishingStats reports sessions by state and settled operation counts.
type FishingStats struct {
	Casts    int
	Waiting  int
	Fighting int
	Caught   int
	Broken   int
	Ended    int
	Ops      int
}

// FishingTensionArbiter owns casts, bites and the frame operations that drive
// line tension and reel progress.
type FishingTensionArbiter struct {
	cfg FishingConfig
	mu  sync.Mutex
}

// NewFishingTensionArbiter builds an empty arbiter with the given budgets.
func NewFishingTensionArbiter(cfg FishingConfig) *FishingTensionArbiter {
	return &FishingTensionArbiter{cfg: cfg}
}

// Config returns the budgets the arbiter was built with.
func (a *FishingTensionArbiter) Config() FishingConfig {
	return a.cfg
}

// SetFrame moves the deterministic frame clock forward.
func (a *FishingTensionArbiter) SetFrame(frame int64) error {
	return errNotImplemented
}

// Cast opens one waiting session for a player.
func (a *FishingTensionArbiter) Cast(playerID, castID string) (FishingSession, error) {
	return FishingSession{}, errNotImplemented
}

// Bite turns a waiting session into a fighting session.
func (a *FishingTensionArbiter) Bite(playerID string) (FishingSession, error) {
	return FishingSession{}, errNotImplemented
}

// Reel records one operation number for the current frame.
func (a *FishingTensionArbiter) Reel(playerID string, opNo int64) (FishingSession, error) {
	return FishingSession{}, errNotImplemented
}

// EndCast abandons a waiting or fighting session without a catch.
func (a *FishingTensionArbiter) EndCast(playerID string) (FishingSession, error) {
	return FishingSession{}, errNotImplemented
}

// AdvanceTo resolves frame operations and advances fish phases.
func (a *FishingTensionArbiter) AdvanceTo(frame int64) ([]FishingSession, error) {
	return nil, errNotImplemented
}

// Session returns the latest session of one player.
func (a *FishingTensionArbiter) Session(playerID string) (FishingSession, bool) {
	return FishingSession{}, false
}

// Stats reports session counts and settled operation counts.
func (a *FishingTensionArbiter) Stats() FishingStats {
	return FishingStats{}
}

// Snapshot exports frame position, sessions, pending operations and counters.
func (a *FishingTensionArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *FishingTensionArbiter) Restore(data []byte) error {
	return errNotImplemented
}
