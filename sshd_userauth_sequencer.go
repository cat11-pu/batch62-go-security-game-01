package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while negotiating and completing userauth submissions.
var (
	ErrInvalidRequest       = errors.New("invalid request")
	ErrSessionExists        = errors.New("session already exists")
	ErrSessionUnknown       = errors.New("session unknown")
	ErrSessionClosed        = errors.New("session closed")
	ErrSessionBudget        = errors.New("session budget exhausted")
	ErrMethodNotOffered     = errors.New("method not offered")
	ErrMethodCompleted      = errors.New("method already completed")
	ErrAlreadyAuthenticated = errors.New("already authenticated")
	ErrProbeRequired        = errors.New("public key probe required")
	ErrBadPassword          = errors.New("bad password")
	ErrBadSignature         = errors.New("bad public key signature")
	ErrBudgetExhausted      = errors.New("failure budget exhausted")
	ErrBadSnapshot          = errors.New("malformed userauth snapshot")
)

// AuthState is the coarse state of one authentication session.
type AuthState string

const (
	StateUnauthenticated AuthState = "unauthenticated"
	StatePartial         AuthState = "partial"
	StateAuthenticated   AuthState = "authenticated"
	StateDisconnected    AuthState = "disconnected"
)

// UserauthConfig carries the allowed methods in priority order, the number of
// distinct methods required for success and the per-session failure budget.
// Keys maps public key identifiers to their shared secret.
type UserauthConfig struct {
	Methods     []string
	Required    int
	MaxFailures int
	MaxSessions int
	Password    string
	Keys        map[string]string
}

// AuthOutcome reports the session state after one submission.
type AuthOutcome struct {
	SessionID        string
	State            AuthState
	Authenticated    bool
	RemainingMethods []string
	FailuresLeft     int
}

// ProbeResult reports whether a public key may be used for signing.
type ProbeResult struct {
	KeyID            string
	Acceptable       bool
	RemainingMethods []string
}

// SessionInfo is a read-only view of one live session.
type SessionInfo struct {
	SessionID       string
	State           AuthState
	Completed       []string
	Remaining       []string
	Failures        int
	Probes          int
	AuthenticatedAt time.Time
}

// UserauthStats is the accounting view of the sequencer.
type UserauthStats struct {
	Sessions      int
	Partial       int
	Authenticated int
	Disconnected  int
	Failures      int
	Probes        int
}

// SshdUserauthSequencer owns method negotiation, partial success and the
// failure budget of authentication sessions.
type SshdUserauthSequencer struct {
	cfg UserauthConfig
	now time.Time
	mu  sync.Mutex
}

// NewSshdUserauthSequencer builds an empty sequencer with the given config.
func NewSshdUserauthSequencer(cfg UserauthConfig) *SshdUserauthSequencer {
	return &SshdUserauthSequencer{cfg: cfg}
}

// Config returns the limits the sequencer was built with.
func (s *SshdUserauthSequencer) Config() UserauthConfig {
	return s.cfg
}

// SetNow moves the module clock used for authentication timestamps.
func (s *SshdUserauthSequencer) SetNow(now time.Time) {
	s.now = now
}

// Begin starts one session and records the methods offered by the peer.
func (s *SshdUserauthSequencer) Begin(sessionID string, offered []string) (SessionInfo, error) {
	return SessionInfo{}, errNotImplemented
}

// NextMethod returns the highest priority remaining method of one session.
func (s *SshdUserauthSequencer) NextMethod(sessionID string) (string, error) {
	return "", errNotImplemented
}

// Methods returns the methods still available to one session.
func (s *SshdUserauthSequencer) Methods(sessionID string) ([]string, error) {
	return nil, errNotImplemented
}

// ProbePublicKey performs a public key query without authenticating.
func (s *SshdUserauthSequencer) ProbePublicKey(sessionID, keyID string) (ProbeResult, error) {
	return ProbeResult{}, errNotImplemented
}

// SubmitSignature completes the public key method after a successful probe.
func (s *SshdUserauthSequencer) SubmitSignature(sessionID, keyID, signature string) (AuthOutcome, error) {
	return AuthOutcome{}, errNotImplemented
}

// SubmitPassword attempts the password method of one session.
func (s *SshdUserauthSequencer) SubmitPassword(sessionID, password string) (AuthOutcome, error) {
	return AuthOutcome{}, errNotImplemented
}

// SubmitNone performs the empty method query, which never authenticates.
func (s *SshdUserauthSequencer) SubmitNone(sessionID string) (AuthOutcome, error) {
	return AuthOutcome{}, errNotImplemented
}

// Info returns the current view of one live session.
func (s *SshdUserauthSequencer) Info(sessionID string) (SessionInfo, bool) {
	return SessionInfo{}, false
}

// Disconnect closes a live session and keeps its identifier tombstoned.
func (s *SshdUserauthSequencer) Disconnect(sessionID string) error {
	return errNotImplemented
}

// Stats reports session and failure counters.
func (s *SshdUserauthSequencer) Stats() UserauthStats {
	return UserauthStats{}
}

// Snapshot exports sessions, probes and tombstones.
func (s *SshdUserauthSequencer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole sequencer state from a snapshot.
func (s *SshdUserauthSequencer) Restore(data []byte) error {
	return errNotImplemented
}
