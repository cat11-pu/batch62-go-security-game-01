package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Pin set states reported by State.
const (
	PinEmpty        = "empty"
	PinConfigured   = "configured"
	PinRotating     = "rotating"
	PinFailedClosed = "failed-closed"
)

// Errors reported while loading, rotating and checking a pin set.
var (
	ErrPinSetTooSmall   = errors.New("pin set requires a current pin and a backup pin")
	ErrPinDuplicate     = errors.New("pin already in set")
	ErrPinSetEmpty      = errors.New("pin set is empty")
	ErrInvalidChain     = errors.New("invalid certificate chain")
	ErrChainMismatch    = errors.New("certificate chain does not match pin set")
	ErrPinFailedClosed  = errors.New("pin set is failed closed")
	ErrInvalidPin       = errors.New("invalid pin")
	ErrPinBudget        = errors.New("pin budget exhausted")
	ErrInvalidPinConfig = errors.New("invalid pin configuration")
	ErrInvalidAdvance   = errors.New("invalid round advance")
	ErrPinNotPinned     = errors.New("pin not in current set")
	ErrBadSnapshot      = errors.New("malformed pin snapshot")
)

// PinConfig carries the pin bound and the coverage length in logical rounds.
type PinConfig struct {
	MaxPins     int
	CoverRounds int
}

// PinVerdict records one chain check outcome.
type PinVerdict struct {
	Matched    bool
	MatchedPin string
	Round      int
}

// Rotation describes the overlap window created by one rotation.
type Rotation struct {
	ActivePin     string
	RetiringPin   string
	RemoveAtRound int
	Pins          []string
}

// PinStats reports the pin set and chain check counters.
type PinStats struct {
	Pins         int
	Round        int
	Rotations    int
	Matches      int
	Mismatches   int
	FailedClosed bool
}

// SpkiPinSetGuard owns the public key pin set, the active and backup pins and
// the rotation coverage window.
type SpkiPinSetGuard struct {
	cfg PinConfig
	mu  sync.Mutex
}

// NewSpkiPinSetGuard builds an empty pin set guard.
func NewSpkiPinSetGuard(cfg PinConfig) *SpkiPinSetGuard {
	return &SpkiPinSetGuard{cfg: cfg}
}

// Config returns the configuration the guard was built with.
func (g *SpkiPinSetGuard) Config() PinConfig {
	return g.cfg
}

// Load installs the current chain pin and the off-chain backup pin.
func (g *SpkiPinSetGuard) Load(chainPin, backupPin string) error {
	return errNotImplemented
}

// Pins returns the current pin set in dictionary order.
func (g *SpkiPinSetGuard) Pins() []string {
	return nil
}

// ActivePin returns the pin currently expected on the chain.
func (g *SpkiPinSetGuard) ActivePin() (string, bool) {
	return "", false
}

// BackupPin returns the off-chain backup pin.
func (g *SpkiPinSetGuard) BackupPin() (string, bool) {
	return "", false
}

// VerifyChain checks one certificate chain against the pin set.
func (g *SpkiPinSetGuard) VerifyChain(chainPins []string) (PinVerdict, error) {
	return PinVerdict{}, errNotImplemented
}

// Rotate adds a new pin before retiring the previous active pin.
func (g *SpkiPinSetGuard) Rotate(newPin string) (Rotation, error) {
	return Rotation{}, errNotImplemented
}

// Advance moves the logical round and removes expired retiring pins.
func (g *SpkiPinSetGuard) Advance(rounds int) (int, error) {
	return 0, errNotImplemented
}

// VerifyConnection checks the pin used by an established connection.
func (g *SpkiPinSetGuard) VerifyConnection(connPin string) error {
	return errNotImplemented
}

// State returns one of the pin set state constants.
func (g *SpkiPinSetGuard) State() string {
	return ""
}

// Stats reports the pin set and chain check counters.
func (g *SpkiPinSetGuard) Stats() PinStats {
	return PinStats{}
}

// Snapshot exports the pin set, round, retiring pins and counters.
func (g *SpkiPinSetGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole pin set state from a snapshot.
func (g *SpkiPinSetGuard) Restore(data []byte) error {
	return errNotImplemented
}
