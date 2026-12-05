package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while syncing the authoritative engine (SNMPv3 USM).
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrEngineUnknown  = errors.New("engine not discovered")
	ErrEngineMismatch = errors.New("engine identifier mismatch")
	ErrEngineStale    = errors.New("engine state stale")
	ErrBootRegression = errors.New("engine boot count regressed")
	ErrOutsideWindow  = errors.New("engine time outside window")
	ErrUserNotFound   = errors.New("user not found")
	ErrUserExists     = errors.New("user already exists")
	ErrUserBudget     = errors.New("user budget exhausted")
	ErrAuthMismatch   = errors.New("localized key mismatch")
	ErrUserLocked     = errors.New("user locked")
	ErrBadSnapshot    = errors.New("malformed USM snapshot")
)

// UsmConfig carries the permitted engine time skew, user budget and
// consecutive failure budget.
type UsmConfig struct {
	TimeWindow      int64
	MaxUsers        int
	MaxAuthFailures int
}

// EngineState is the authoritative engine known to the guard.
type EngineState struct {
	EngineID   string
	Boots      int
	EngineTime int64
	Discovered bool
	Stale      bool
	UpdatedAt  time.Time
}

// UsmUser is one user of the user security model.
type UsmUser struct {
	UserName     string
	LocalizedKey string
	EngineID     string
	AuthFailures int
	Locked       bool
}

// UsmRequest is one authenticated request presented to the guard.
type UsmRequest struct {
	EngineID   string
	UserName   string
	Boots      int
	EngineTime int64
	Key        string
}

// AuthResult reports the outcome of one authenticated request.
type AuthResult struct {
	Authenticated bool
	EngineID      string
	Boots         int
	EngineTime    int64
	UserName      string
}

// UsmStats reports engine, user and request counters.
type UsmStats struct {
	Users        int
	Accepted     int
	Rejected     int
	Discoveries  int
	AuthFailures int
	LockedUsers  int
}

// SnmpUsmGuard owns the authoritative engine state and the users whose
// localized keys depend on that engine identifier.
type SnmpUsmGuard struct {
	cfg UsmConfig
	now time.Time
	mu  sync.Mutex
}

// NewSnmpUsmGuard builds an empty guard with the given configuration.
func NewSnmpUsmGuard(cfg UsmConfig) *SnmpUsmGuard {
	return &SnmpUsmGuard{cfg: cfg}
}

// Config returns the limits the guard was built with.
func (g *SnmpUsmGuard) Config() UsmConfig {
	return g.cfg
}

// SetNow moves the module clock used for engine update records.
func (g *SnmpUsmGuard) SetNow(now time.Time) {
	g.mu.Lock()
	g.now = now
	g.mu.Unlock()
}

// Discover records one unauthenticated announcement of the authoritative
// engine.
func (g *SnmpUsmGuard) Discover(engineID string, boots int, engineTime int64) (EngineState, error) {
	return EngineState{}, errNotImplemented
}

// AddUser registers one user and localizes its credential against the current
// engine identifier.
func (g *SnmpUsmGuard) AddUser(userName, credential string) (UsmUser, error) {
	return UsmUser{}, errNotImplemented
}

// RemoveUser removes one user.
func (g *SnmpUsmGuard) RemoveUser(userName string) error {
	return errNotImplemented
}

// LocalizeKey returns the localized key of one user for the current engine.
func (g *SnmpUsmGuard) LocalizeKey(userName string) (string, error) {
	return "", errNotImplemented
}

// Authenticate validates one authenticated request.
func (g *SnmpUsmGuard) Authenticate(req UsmRequest) (AuthResult, error) {
	return AuthResult{}, errNotImplemented
}

// LookupEngine returns the authoritative engine state.
func (g *SnmpUsmGuard) LookupEngine() (EngineState, bool) {
	return EngineState{}, false
}

// LookupUser returns one registered user.
func (g *SnmpUsmGuard) LookupUser(userName string) (UsmUser, bool) {
	return UsmUser{}, false
}

// Stats reports engine, user and request counters.
func (g *SnmpUsmGuard) Stats() UsmStats {
	return UsmStats{}
}

// Snapshot exports the engine state, users, localized keys and counters.
func (g *SnmpUsmGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot.
func (g *SnmpUsmGuard) Restore(data []byte) error {
	return errNotImplemented
}
