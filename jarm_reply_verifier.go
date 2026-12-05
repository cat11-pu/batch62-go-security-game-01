package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering pending authorizations and verifying
// signed authorization replies.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrInvalidKey         = errors.New("invalid signing key")
	ErrUnknownSigningKey  = errors.New("unknown signing key")
	ErrStateExists        = errors.New("authorization state already exists")
	ErrStateUnknown       = errors.New("authorization state unknown")
	ErrStateUsed          = errors.New("authorization state already used")
	ErrPendingBudget      = errors.New("pending authorization budget exhausted")
	ErrBadRequest         = errors.New("malformed callback request")
	ErrPlainParamsMixed   = errors.New("plain authorization parameters mixed with signed reply")
	ErrBadReply           = errors.New("malformed signed reply")
	ErrAlgorithmRejected  = errors.New("signing algorithm rejected")
	ErrBadSignature       = errors.New("bad reply signature")
	ErrIssuerMismatch     = errors.New("issuer mismatch")
	ErrAudienceMismatch   = errors.New("audience mismatch")
	ErrStateMismatch      = errors.New("state mismatch")
	ErrNonceMismatch      = errors.New("nonce mismatch")
	ErrReplyNotYetValid   = errors.New("reply not yet valid")
	ErrReplyExpired       = errors.New("reply expired")
	ErrReplyWindowTooLong = errors.New("reply validity window too long")
	ErrReplyReplay        = errors.New("signed reply replay")
	ErrUnknownCode        = errors.New("unknown authorization code")
	ErrCodeConsumed       = errors.New("authorization code already consumed")
	ErrBadSnapshot        = errors.New("malformed reply verifier snapshot")
)

// JarmConfig carries the expected issuer, audience, reply validity window and
// the bound on pending authorizations. A non-positive bound means unlimited.
type JarmConfig struct {
	Issuer     string
	Audience   string
	MaxAge     time.Duration
	MaxPending int
}

// PendingAuthorization is one authorization request waiting for its signed
// reply callback.
type PendingAuthorization struct {
	State     string
	Nonce     string
	CreatedAt time.Time
	Used      bool
	Abandoned bool
}

// AuthGrant is the result of a verified signed reply.
type AuthGrant struct {
	Code      string
	Issuer    string
	Subject   string
	IssuedAt  time.Time
	ExpiresAt time.Time
}

// TokenSet is the result of exchanging a one-time authorization code.
type TokenSet struct {
	Subject  string
	Issuer   string
	IssuedAt time.Time
}

// JarmStats reports verifier occupancy and accounting.
type JarmStats struct {
	SigningKeys     int
	Pending         int
	ConsumedReplies int
	ConsumedCodes   int
	Rejections      int
}

// JarmReplyVerifier owns signing keys, pending authorizations, consumed reply
// identifiers and one-time authorization codes.
type JarmReplyVerifier struct {
	cfg JarmConfig
	now time.Time
	mu  sync.Mutex
}

// NewJarmReplyVerifier builds an empty verifier with the given config.
func NewJarmReplyVerifier(cfg JarmConfig) *JarmReplyVerifier {
	return &JarmReplyVerifier{cfg: cfg}
}

// Config returns the expectations the verifier was built with.
func (v *JarmReplyVerifier) Config() JarmConfig {
	return v.cfg
}

// SetNow moves the module clock used for reply validity checks.
func (v *JarmReplyVerifier) SetNow(now time.Time) {
	v.now = now
}

// RegisterSigningKey adds or atomically replaces one signing key.
func (v *JarmReplyVerifier) RegisterSigningKey(keyID, secret string) error {
	return errNotImplemented
}

// RevokeSigningKey removes one signing key.
func (v *JarmReplyVerifier) RevokeSigningKey(keyID string) error {
	return errNotImplemented
}

// BeginAuthorization records one pending authorization request.
func (v *JarmReplyVerifier) BeginAuthorization(state, nonce string) (PendingAuthorization, error) {
	return PendingAuthorization{}, errNotImplemented
}

// AbandonAuthorization releases one pending authorization.
func (v *JarmReplyVerifier) AbandonAuthorization(state string) error {
	return errNotImplemented
}

// LookupAuthorization returns one pending authorization.
func (v *JarmReplyVerifier) LookupAuthorization(state string) (PendingAuthorization, bool) {
	return PendingAuthorization{}, false
}

// HandleCallback verifies one signed reply callback and returns an
// authorization code.
func (v *JarmReplyVerifier) HandleCallback(rawQuery string) (AuthGrant, error) {
	return AuthGrant{}, errNotImplemented
}

// ConsumeCode exchanges one authorization code for a token set exactly once.
func (v *JarmReplyVerifier) ConsumeCode(code string) (TokenSet, error) {
	return TokenSet{}, errNotImplemented
}

// Stats reports pending authorizations, consumed replies and rejections.
func (v *JarmReplyVerifier) Stats() JarmStats {
	return JarmStats{}
}

// Snapshot exports pending authorizations, consumed identifiers and codes.
func (v *JarmReplyVerifier) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole verifier state from a snapshot.
func (v *JarmReplyVerifier) Restore(data []byte) error {
	return errNotImplemented
}
