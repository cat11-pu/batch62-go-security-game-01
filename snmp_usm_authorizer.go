package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while discovering authoritative engines, localizing user
// credentials and authorizing authenticated requests.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrEngineUnknown   = errors.New("engine unknown")
	ErrEngineClock     = errors.New("engine clock outside window")
	ErrResyncRequired  = errors.New("engine resync required")
	ErrResyncExhausted = errors.New("engine resync already used")
	ErrPeerMismatch    = errors.New("peer address mismatch")
	ErrUserUnknown     = errors.New("user unknown")
	ErrUserRevoked     = errors.New("user revoked")
	ErrUserBudget      = errors.New("user budget exhausted")
	ErrAuthFailed      = errors.New("authentication digest mismatch")
	ErrCredentialClash = errors.New("credential conflicts with localized user")
	ErrReadOnly        = errors.New("write operation requires authentication")
	ErrBadSnapshot     = errors.New("malformed usm snapshot")
)

// UsmConfig carries the replay window width, the allowed engine clock skew and
// the per-engine user bound. Non-positive values select the documented
// defaults.
type UsmConfig struct {
	ReplayWindow      int
	MaxClockSkew      int
	MaxUsersPerEngine int
}

// UsmDiscoveryRequest is one authoritative engine discovery probe.
type UsmDiscoveryRequest struct {
	EngineID   string
	Address    string
	Boots      int
	EngineTime int
}

// UsmEngineSnapshot describes the confirmed state of one authoritative engine.
type UsmEngineSnapshot struct {
	EngineID   string
	Address    string
	Boots      int
	EngineTime int
	Resynced   bool
	Users      int
}

// UsmUserInfo describes one localized user of one engine.
type UsmUserInfo struct {
	EngineID  string
	UserName  string
	Localized string
	Watermark int
	Active    bool
}

// UsmMessage is one inbound security-model message.
type UsmMessage struct {
	EngineID      string
	Address       string
	UserName      string
	Boots         int
	EngineTime    int
	RequestID     int
	Authenticated bool
	Private       bool
	Write         bool
	Digest        string
}

// UsmOutcome reports the decision taken for one inbound message.
type UsmOutcome struct {
	Accepted  bool
	ReadOnly  bool
	Reason    string
	Watermark int
}

// UsmStats reports discovery, localization and authorization totals.
type UsmStats struct {
	Discoveries   int
	Localizations int
	Accepted      int
	Dropped       int
	Rejected      int
	Revocations   int
}

// SnmpUsmAuthorizer owns the authoritative engine snapshots, the localized
// user table and the per-user request identifier watermarks.
type SnmpUsmAuthorizer struct {
	cfg UsmConfig
	mu  sync.Mutex
}

// NewSnmpUsmAuthorizer builds an empty authorizer with the given limits.
func NewSnmpUsmAuthorizer(cfg UsmConfig) *SnmpUsmAuthorizer {
	return &SnmpUsmAuthorizer{cfg: cfg}
}

// Config returns the limits the authorizer was built with.
func (a *SnmpUsmAuthorizer) Config() UsmConfig {
	return a.cfg
}

// Discover registers or refreshes one authoritative engine read-only snapshot.
func (a *SnmpUsmAuthorizer) Discover(req UsmDiscoveryRequest) (UsmEngineSnapshot, error) {
	return UsmEngineSnapshot{}, errNotImplemented
}

// EngineSnapshot returns the confirmed snapshot of one engine.
func (a *SnmpUsmAuthorizer) EngineSnapshot(engineID string) (UsmEngineSnapshot, bool) {
	return UsmEngineSnapshot{}, false
}

// LocalizeUser derives the engine-localized credential of one user.
func (a *SnmpUsmAuthorizer) LocalizeUser(engineID, userName, credential string) (UsmUserInfo, error) {
	return UsmUserInfo{}, errNotImplemented
}

// RevokeUser removes one localized user from the accepting set.
func (a *SnmpUsmAuthorizer) RevokeUser(engineID, userName string) error {
	return errNotImplemented
}

// UserInfo returns the localized record of one user.
func (a *SnmpUsmAuthorizer) UserInfo(engineID, userName string) (UsmUserInfo, bool) {
	return UsmUserInfo{}, false
}

// Authorize decides one inbound message against the engine snapshot, the user
// table and the replay window.
func (a *SnmpUsmAuthorizer) Authorize(msg UsmMessage) (UsmOutcome, error) {
	return UsmOutcome{}, errNotImplemented
}

// Stats reports the accumulated counters.
func (a *SnmpUsmAuthorizer) Stats() UsmStats {
	return UsmStats{}
}

// Snapshot exports engines, users, watermarks and counters.
func (a *SnmpUsmAuthorizer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole authorizer state from a snapshot.
func (a *SnmpUsmAuthorizer) Restore(data []byte) error {
	return errNotImplemented
}
