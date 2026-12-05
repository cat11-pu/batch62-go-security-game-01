package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while verifying software statements and registering callers.
var (
	ErrInvalidRequest       = errors.New("invalid request")
	ErrNoTrustKey           = errors.New("no trust key configured")
	ErrUnknownKey           = errors.New("trust key unknown")
	ErrBadSignature         = errors.New("software statement signature mismatch")
	ErrStatementNotYetValid = errors.New("software statement not yet valid")
	ErrStatementExpired     = errors.New("software statement expired")
	ErrInvalidRedirect      = errors.New("invalid redirect uri")
	ErrRedirectBudget       = errors.New("redirect uri budget exhausted")
	ErrClientNotFound       = errors.New("client not found")
	ErrClientDisabled       = errors.New("client disabled")
	ErrSoftwareKeyConflict  = errors.New("software statement key conflict")
	ErrBadSnapshot          = errors.New("malformed registrar snapshot")
)

// RegistrarConfig carries the redirect URI budget and the accepted schemes.
// An empty scheme list accepts only https.
type RegistrarConfig struct {
	MaxRedirectURIs int
	AllowedSchemes  []string
}

// SoftwareStatement is the signed declaration submitted for dynamic
// registration.
type SoftwareStatement struct {
	SoftwareID   string
	RedirectURIs []string
	KeyID        string
	IssuedAt     time.Time
	ExpiresAt    time.Time
	Signature    []byte
}

// ClientMetadata is one registered caller entry.
type ClientMetadata struct {
	ClientID     string
	SoftwareID   string
	RedirectURIs []string
	KeyID        string
	Status       string
	Revision     int
}

// RegistrarStats reports registered callers by status.
type RegistrarStats struct {
	Clients    int
	Registered int
	Restricted int
	Disabled   int
	Rejected   int
}

// DynamicClientRegistrar owns trust keys, software statement verification and
// the caller records created from accepted statements.
type DynamicClientRegistrar struct {
	cfg RegistrarConfig
	now time.Time
	mu  sync.Mutex
}

// NewDynamicClientRegistrar builds an empty registrar with the given limits.
func NewDynamicClientRegistrar(cfg RegistrarConfig) *DynamicClientRegistrar {
	return &DynamicClientRegistrar{cfg: cfg}
}

// Config returns the limits the registrar was built with.
func (r *DynamicClientRegistrar) Config() RegistrarConfig {
	return r.cfg
}

// SetNow moves the module clock used for statement validity.
func (r *DynamicClientRegistrar) SetNow(now time.Time) {
	r.now = now
}

// SetTrustKey installs or replaces one trust key.
func (r *DynamicClientRegistrar) SetTrustKey(keyID string, key []byte) error {
	return errNotImplemented
}

// VerifyStatement checks the statement signature and its validity window.
func (r *DynamicClientRegistrar) VerifyStatement(statement SoftwareStatement) error {
	return errNotImplemented
}

// Register verifies one statement and converges it onto one caller record by
// software identifier.
func (r *DynamicClientRegistrar) Register(statement SoftwareStatement) (ClientMetadata, error) {
	return ClientMetadata{}, errNotImplemented
}

// Lookup returns one caller record by caller identifier.
func (r *DynamicClientRegistrar) Lookup(clientID string) (ClientMetadata, bool) {
	return ClientMetadata{}, false
}

// LookupBySoftware returns one caller record by software identifier.
func (r *DynamicClientRegistrar) LookupBySoftware(softwareID string) (ClientMetadata, bool) {
	return ClientMetadata{}, false
}

// Restrict moves one caller into the restricted state.
func (r *DynamicClientRegistrar) Restrict(clientID string) (ClientMetadata, error) {
	return ClientMetadata{}, errNotImplemented
}

// Disable moves one caller into the disabled state.
func (r *DynamicClientRegistrar) Disable(clientID string) (ClientMetadata, error) {
	return ClientMetadata{}, errNotImplemented
}

// Stats reports callers by status.
func (r *DynamicClientRegistrar) Stats() RegistrarStats {
	return RegistrarStats{}
}

// Snapshot exports trust keys, caller records and the software index.
func (r *DynamicClientRegistrar) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole registrar state from a snapshot.
func (r *DynamicClientRegistrar) Restore(data []byte) error {
	return errNotImplemented
}
