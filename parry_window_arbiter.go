package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while starting guards and settling incoming hits.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrAlreadyGuarding = errors.New("defender is already guarding")
	ErrNotGuarding     = errors.New("defender is not guarding")
	ErrGuardExpired    = errors.New("guard window elapsed")
	ErrAttackConflict  = errors.New("attack number already settled for another defender")
	ErrFrameBackwards  = errors.New("frame moved backwards")
	ErrBadSnapshot     = errors.New("malformed parry snapshot")
)

// Guard phases reported by GuardState.Phase.
const (
	GuardPhaseParry   = "parry"
	GuardPhaseBlock   = "block"
	GuardPhaseExpired = "expired"
	GuardPhaseEnded   = "ended"
)

// Hit kinds reported by HitResult.Kind.
const (
	HitParry      = "parry"
	HitBlock      = "block"
	HitGuardBreak = "guard_break"
)

// ParryConfig carries the frame windows and guard value budgets.
type ParryConfig struct {
	ParryFrames      int
	BlockFrames      int
	GuardLimit       int
	BlockCost        int
	ParryCost        int
	ConsecutiveLimit int
	CounterFrames    int64
}

// GuardState is the observable defence state of one defender.
type GuardState struct {
	DefenderID         string
	StartFrame         int64
	Phase              string
	Active             bool
	GuardValue         int
	ConsecutiveParries int
	CounterUntilFrame  int64
}

// HitResult is the outcome of one incoming attack.
type HitResult struct {
	DefenderID         string
	AttackNo           int64
	Kind               string
	Frame              int64
	GuardValue         int
	CounterUntilFrame  int64
	ConsecutiveParries int
}

// ParryStats reports guards and settled hit counts.
type ParryStats struct {
	Guarding int
	Parries  int
	Blocks   int
	Breaks   int
	Expired  int
}

// ParryWindowArbiter owns per-frame guard windows, parry counts, counter
// windows and guard value.
type ParryWindowArbiter struct {
	cfg ParryConfig
	mu  sync.Mutex
}

// NewParryWindowArbiter builds an empty arbiter with the given windows.
func NewParryWindowArbiter(cfg ParryConfig) *ParryWindowArbiter {
	return &ParryWindowArbiter{cfg: cfg}
}

// Config returns the windows the arbiter was built with.
func (a *ParryWindowArbiter) Config() ParryConfig {
	return a.cfg
}

// SetFrame moves the deterministic frame clock forward.
func (a *ParryWindowArbiter) SetFrame(frame int64) error {
	return errNotImplemented
}

// StartBlock begins one guard window for a defender.
func (a *ParryWindowArbiter) StartBlock(defenderID string) (GuardState, error) {
	return GuardState{}, errNotImplemented
}

// EndGuard closes the current guard window.
func (a *ParryWindowArbiter) EndGuard(defenderID string) error {
	return errNotImplemented
}

// IncomingHit settles one attack against the defender guard window.
func (a *ParryWindowArbiter) IncomingHit(defenderID string, attackNo int64) (HitResult, error) {
	return HitResult{}, errNotImplemented
}

// GuardState returns the current guard state of one defender.
func (a *ParryWindowArbiter) GuardState(defenderID string) (GuardState, bool) {
	return GuardState{}, false
}

// CounterUntil reports whether a counter window is open and its end frame.
func (a *ParryWindowArbiter) CounterUntil(defenderID string) (int64, bool) {
	return 0, false
}

// AdvanceTo moves the frame clock and expires finished guard windows.
func (a *ParryWindowArbiter) AdvanceTo(frame int64) error {
	return errNotImplemented
}

// Stats reports guard and settled hit counts.
func (a *ParryWindowArbiter) Stats() ParryStats {
	return ParryStats{}
}

// Snapshot exports frame position, guards and settled attack numbers.
func (a *ParryWindowArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *ParryWindowArbiter) Restore(data []byte) error {
	return errNotImplemented
}
