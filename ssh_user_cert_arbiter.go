package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while enrolling issuers, revoking certificate serials and
// admitting user certificate sessions.
var (
	ErrInvalidRequest        = errors.New("invalid request")
	ErrIssuerUnknown         = errors.New("issuer unknown")
	ErrIssuerExists          = errors.New("issuer generation already registered")
	ErrIssuerRetired         = errors.New("issuer retired")
	ErrGenerationMismatch    = errors.New("certificate generation mismatch")
	ErrGenerationRegression  = errors.New("issuer generation regression")
	ErrPrincipalNotAllowed   = errors.New("principal not allowed")
	ErrRevocationBudget      = errors.New("revocation set budget exhausted")
	ErrSerialRevoked         = errors.New("certificate serial revoked")
	ErrCertNotYetValid       = errors.New("certificate not yet valid")
	ErrCertExpired           = errors.New("certificate expired")
	ErrMissingCriticalOption = errors.New("missing critical option")
	ErrUnknownCriticalOption = errors.New("unknown critical option")
	ErrAddressMismatch       = errors.New("source address mismatch")
	ErrSessionBudget         = errors.New("session budget exhausted")
	ErrSessionUnknown        = errors.New("session unknown")
	ErrBadSnapshot           = errors.New("malformed certificate snapshot")
)

// SshCertConfig carries the per-issuer revocation bound and the per-principal
// active session bound. Non-positive values mean no bound.
type SshCertConfig struct {
	MaxRevokedPerIssuer     int
	MaxSessionsPerPrincipal int
}

// SshIssuer describes the current generation of one trusted issuer.
type SshIssuer struct {
	IssuerID   string
	Generation int
	Retired    bool
	Principals int
	Revoked    int
}

// SshCert is one user certificate declaration.
type SshCert struct {
	IssuerID        string
	Generation      int
	Serial          int
	Principal       string
	ValidFrom       int64
	ValidUntil      int64
	CriticalOptions map[string]string
}

// SshSessionRequest carries the session facts fixed at admission time.
type SshSessionRequest struct {
	SourceAddress string
}

// SshAdmission is one admitted user certificate session.
type SshAdmission struct {
	SessionID     string
	IssuerID      string
	Generation    int
	Serial        int
	Principal     string
	SourceAddress string
	ForcedCommand string
	CreatedAt     int64
	Active        bool
}

// SshStats reports issuer, revocation and session totals.
type SshStats struct {
	Issuers        int
	RetiredIssuers int
	Admissions     int
	Rejections     int
	Revocations    int
	ActiveSessions int
	Terminated     int
}

// SshUserCertArbiter owns issuer generations, principal allowlists, revocation
// sets and admitted sessions.
type SshUserCertArbiter struct {
	cfg SshCertConfig
	mu  sync.Mutex
}

// NewSshUserCertArbiter builds an empty arbiter with the given limits.
func NewSshUserCertArbiter(cfg SshCertConfig) *SshUserCertArbiter {
	return &SshUserCertArbiter{cfg: cfg}
}

// Config returns the limits the arbiter was built with.
func (a *SshUserCertArbiter) Config() SshCertConfig {
	return a.cfg
}

// RegisterIssuer enrolls a new issuer generation with its principal allowlist.
func (a *SshUserCertArbiter) RegisterIssuer(issuerID string, generation int, principals []string) (SshIssuer, error) {
	return SshIssuer{}, errNotImplemented
}

// RetireIssuer retires every generation of one issuer for new sessions and
// returns the current generation.
func (a *SshUserCertArbiter) RetireIssuer(issuerID string) (int, error) {
	return 0, errNotImplemented
}

// RevokeSerial adds one certificate serial to the revocation set of one
// issuer generation.
func (a *SshUserCertArbiter) RevokeSerial(issuerID string, generation, serial int) error {
	return errNotImplemented
}

// IssuerInfo returns the current generation of one issuer.
func (a *SshUserCertArbiter) IssuerInfo(issuerID string) (SshIssuer, bool) {
	return SshIssuer{}, false
}

// IsRevoked reports whether one serial is in the revocation set of exactly one
// issuer generation.
func (a *SshUserCertArbiter) IsRevoked(issuerID string, generation, serial int) bool {
	return false
}

// Admit checks one certificate against the issuer generation, validity window,
// revocation sets and critical options, then creates a session.
func (a *SshUserCertArbiter) Admit(cert SshCert, req SshSessionRequest, now int64) (SshAdmission, error) {
	return SshAdmission{}, errNotImplemented
}

// Terminate closes one active session.
func (a *SshUserCertArbiter) Terminate(sessionID string) error {
	return errNotImplemented
}

// LookupSession returns one admitted session.
func (a *SshUserCertArbiter) LookupSession(sessionID string) (SshAdmission, bool) {
	return SshAdmission{}, false
}

// ActiveSessions counts the active sessions of one principal.
func (a *SshUserCertArbiter) ActiveSessions(principal string) int {
	return 0
}

// Stats reports the accumulated counters.
func (a *SshUserCertArbiter) Stats() SshStats {
	return SshStats{}
}

// Snapshot exports issuer generations, revocation sets, sessions and counters.
func (a *SshUserCertArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *SshUserCertArbiter) Restore(data []byte) error {
	return errNotImplemented
}
