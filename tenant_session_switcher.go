package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while granting tenant access and switching sessions between
// tenants.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrAccessExists      = errors.New("tenant access already exists")
	ErrAccessUnknown     = errors.New("tenant access unknown")
	ErrAccessMissing     = errors.New("tenant access missing")
	ErrAssuranceTooLow   = errors.New("assurance too low")
	ErrSessionBudget     = errors.New("session budget exhausted")
	ErrSessionInvalid    = errors.New("session invalid")
	ErrSessionRestricted = errors.New("session restricted")
	ErrBadSnapshot       = errors.New("malformed tenant snapshot")
)

// TenantConfig carries the per-subject active session bound and the switch
// history bound. A non-positive value means unlimited.
type TenantConfig struct {
	MaxSessionsPerSubject int
	MaxSwitchHistory      int
}

// TenantAccess is one subject-to-tenant access relation.
type TenantAccess struct {
	TenantID          string
	SubjectID         string
	RequiredAssurance int
}

// TenantSession is one authenticated session bound to one tenant.
type TenantSession struct {
	SessionID  string
	TenantID   string
	SubjectID  string
	Assurance  int
	IssuedAt   time.Time
	Restricted bool
}

// SwitchResult carries the new session and the retired session identifier.
type SwitchResult struct {
	Session           TenantSession
	PreviousSessionID string
}

// TenantStats reports access relations and session accounting.
type TenantStats struct {
	Accesses       int
	ActiveSessions int
	Restricted     int
	Invalidated    int
	Switches       int
	History        int
}

// TenantSessionSwitcher owns access relations, active sessions, invalidated
// session tombstones and switch history.
type TenantSessionSwitcher struct {
	cfg TenantConfig
	now time.Time
	mu  sync.Mutex
}

// NewTenantSessionSwitcher builds an empty switcher with the given config.
func NewTenantSessionSwitcher(cfg TenantConfig) *TenantSessionSwitcher {
	return &TenantSessionSwitcher{cfg: cfg}
}

// Config returns the bounds the switcher was built with.
func (s *TenantSessionSwitcher) Config() TenantConfig {
	return s.cfg
}

// SetNow moves the module clock used for session creation timestamps.
func (s *TenantSessionSwitcher) SetNow(now time.Time) {
	s.now = now
}

// GrantAccess registers one subject-to-tenant access relation.
func (s *TenantSessionSwitcher) GrantAccess(tenantID, subjectID string, requiredAssurance int) error {
	return errNotImplemented
}

// RevokeAccess retires one access relation.
func (s *TenantSessionSwitcher) RevokeAccess(tenantID, subjectID string) error {
	return errNotImplemented
}

// AccessFor returns one access relation.
func (s *TenantSessionSwitcher) AccessFor(tenantID, subjectID string) (TenantAccess, bool) {
	return TenantAccess{}, false
}

// OpenSession creates one session in the given tenant.
func (s *TenantSessionSwitcher) OpenSession(tenantID, subjectID string, assurance int) (TenantSession, error) {
	return TenantSession{}, errNotImplemented
}

// Validate returns one active session.
func (s *TenantSessionSwitcher) Validate(sessionID string) (TenantSession, error) {
	return TenantSession{}, errNotImplemented
}

// Switch retires the source session and creates a session in the target
// tenant.
func (s *TenantSessionSwitcher) Switch(sessionID, targetTenantID string) (SwitchResult, error) {
	return SwitchResult{}, errNotImplemented
}

// RevokeSession retires one active session.
func (s *TenantSessionSwitcher) RevokeSession(sessionID string) error {
	return errNotImplemented
}

// Sessions returns the active sessions of one subject in creation order.
func (s *TenantSessionSwitcher) Sessions(subjectID string) []TenantSession {
	return nil
}

// Stats reports access, session and switch counters.
func (s *TenantSessionSwitcher) Stats() TenantStats {
	return TenantStats{}
}

// Snapshot exports access relations, sessions and switch history.
func (s *TenantSessionSwitcher) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole switcher state from a snapshot.
func (s *TenantSessionSwitcher) Restore(data []byte) error {
	return errNotImplemented
}
