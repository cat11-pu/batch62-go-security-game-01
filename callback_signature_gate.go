package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering keys and verifying callbacks.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrKeyExists         = errors.New("callback key already registered")
	ErrKeyUnknown        = errors.New("callback key unknown")
	ErrKeyRetired        = errors.New("callback key retired")
	ErrStaleTimestamp    = errors.New("callback timestamp outside the window")
	ErrSignatureMismatch = errors.New("callback signature mismatch")
	ErrReplay            = errors.New("callback signature already consumed")
	ErrReplayBudget      = errors.New("replay set budget exhausted")
	ErrBadSnapshot       = errors.New("malformed callback snapshot")
)

// SignatureConfig carries the accepted timestamp window and the replay set
// bound. A non-positive replay bound means no bound.
type SignatureConfig struct {
	Window           int64
	MaxReplayEntries int
}

// CallbackKey is one shared key of one generation.
type CallbackKey struct {
	ID         string
	Secret     string
	Generation int
}

// KeyInfo describes one registered key without exposing its secret.
type KeyInfo struct {
	ID         string
	Generation int
	Retired    bool
}

// CallbackRequest is one callback presented for verification.
type CallbackRequest struct {
	KeyID     string
	Method    string
	Path      string
	Body      []byte
	Timestamp int64
	Signature string
}

// CallbackVerdict is the admission decision for one callback.
type CallbackVerdict struct {
	Accepted bool
	KeyID    string
	Path     string
	Reason   string
}

// SignatureStats reports key, verification and replay counters.
type SignatureStats struct {
	Keys          int
	ActiveKeys    int
	Accepted      uint64
	Rejected      uint64
	Replays       uint64
	ReplayEntries int
}

// CallbackSignatureGate owns registered key generations, the module clock and
// the replay set.
type CallbackSignatureGate struct {
	cfg SignatureConfig
	mu  sync.Mutex
}

// NewCallbackSignatureGate builds an empty gate with the given limits.
func NewCallbackSignatureGate(cfg SignatureConfig) *CallbackSignatureGate {
	return &CallbackSignatureGate{cfg: cfg}
}

// Config returns the limits the gate was built with.
func (g *CallbackSignatureGate) Config() SignatureConfig {
	return g.cfg
}

// SetNow moves the module clock used for timestamp and replay decisions.
func (g *CallbackSignatureGate) SetNow(now int64) {
}

// RegisterKey registers one key generation.
func (g *CallbackSignatureGate) RegisterKey(key CallbackKey) error {
	return errNotImplemented
}

// RetireKey retires one key generation.
func (g *CallbackSignatureGate) RetireKey(keyID string) error {
	return errNotImplemented
}

// KeyInfo returns one registered key without its secret.
func (g *CallbackSignatureGate) KeyInfo(keyID string) (KeyInfo, bool) {
	return KeyInfo{}, false
}

// Compute produces the signature a callback with these fields must carry.
func (g *CallbackSignatureGate) Compute(method, path string, body []byte, timestamp int64, keyID string) (string, error) {
	return "", errNotImplemented
}

// Verify adjudicates one callback.
func (g *CallbackSignatureGate) Verify(req CallbackRequest) (CallbackVerdict, error) {
	return CallbackVerdict{}, errNotImplemented
}

// Stats reports key, verification and replay counters.
func (g *CallbackSignatureGate) Stats() SignatureStats {
	return SignatureStats{}
}

// Snapshot exports keys, clock, replay set and counters.
func (g *CallbackSignatureGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole gate state from a snapshot.
func (g *CallbackSignatureGate) Restore(data []byte) error {
	return errNotImplemented
}
