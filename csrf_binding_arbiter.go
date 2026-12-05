package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while issuing and redeeming bound credentials.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrTokenRequired   = errors.New("token required")
	ErrTokenUnknown    = errors.New("token unknown")
	ErrTokenRedeemed   = errors.New("token already redeemed")
	ErrBindingMismatch = errors.New("binding mismatch")
	ErrOriginRejected  = errors.New("origin rejected")
	ErrTokenBudget     = errors.New("token budget exhausted")
	ErrBadSnapshot     = errors.New("malformed snapshot")
)

// CsrfConfig carries the per-session token bound and allowed origins.
type CsrfConfig struct {
	MaxTokensPerSession int
	AllowedOrigins      []string
}

// TokenBinding is the identity a credential is bound to.
type TokenBinding struct {
	SessionID string
	FormID    string
	Operation string
}

// TokenRecord is one issued credential and its redemption state.
type TokenRecord struct {
	Token     string
	SessionID string
	FormID    string
	Operation string
	IssuedAt  time.Time
	Redeemed  bool
}

// RequestContext describes one request that presents a credential.
type RequestContext struct {
	Method    string
	SessionID string
	FormID    string
	Operation string
	Token     string
	Origin    string
	SameSite  bool
	Sensitive bool
}

// CsrfStats reports issuance and redemption counters.
type CsrfStats struct {
	Issued    int
	Redeemed  int
	Rejected  int
	Fallbacks int
}

// CsrfBindingArbiter issues bound credentials and arbitrates state-changing
// requests.
type CsrfBindingArbiter struct {
	cfg    CsrfConfig
	now    time.Time
	seq    int
	tokens map[string]TokenRecord
	stats  CsrfStats
	mu     sync.Mutex
}

// NewCsrfBindingArbiter builds an arbiter with the given configuration.
func NewCsrfBindingArbiter(cfg CsrfConfig) *CsrfBindingArbiter {
	return &CsrfBindingArbiter{cfg: cfg}
}

// Config returns the configuration the arbiter was built with.
func (a *CsrfBindingArbiter) Config() CsrfConfig {
	return a.cfg
}

// SetNow moves the module clock used for issuance records.
func (a *CsrfBindingArbiter) SetNow(now time.Time) {
	a.now = now
}

// Issue creates one credential bound to a session, form instance and
// operation.
func (a *CsrfBindingArbiter) Issue(binding TokenBinding) (string, error) {
	return "", errNotImplemented
}

// Redeem checks a request and consumes its credential when required.
func (a *CsrfBindingArbiter) Redeem(ctx RequestContext) error {
	return errNotImplemented
}

// Validate checks a request without consuming its credential.
func (a *CsrfBindingArbiter) Validate(ctx RequestContext) error {
	return errNotImplemented
}

// Lookup returns one credential record.
func (a *CsrfBindingArbiter) Lookup(token string) (TokenRecord, bool) {
	return TokenRecord{}, false
}

// RevokeSession removes every credential of one session and reports how many
// records were removed.
func (a *CsrfBindingArbiter) RevokeSession(sessionID string) int {
	return 0
}

// ActiveTokens reports unredeemed credentials of one session.
func (a *CsrfBindingArbiter) ActiveTokens(sessionID string) int {
	return 0
}

// Stats reports issuance and redemption counters.
func (a *CsrfBindingArbiter) Stats() CsrfStats {
	return CsrfStats{}
}

// Snapshot exports configuration, sequence, records and counters.
func (a *CsrfBindingArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces configuration, sequence, records and counters.
func (a *CsrfBindingArbiter) Restore(data []byte) error {
	return errNotImplemented
}

// Reset clears every credential and counter.
func (a *CsrfBindingArbiter) Reset() {}
