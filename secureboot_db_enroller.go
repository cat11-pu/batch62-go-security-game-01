package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while enrolling PK, KEK, allowed and forbidden entries and
// while judging boot entries.
var (
	ErrInvalidRequest        = errors.New("invalid request")
	ErrAlreadyInitialized    = errors.New("platform key already enrolled")
	ErrNotInitialized        = errors.New("platform key not enrolled")
	ErrUnknownVariable       = errors.New("unknown secure boot variable")
	ErrSignatureMismatch     = errors.New("self signature mismatch")
	ErrUnauthorizedSigner    = errors.New("unauthorized signer")
	ErrDualSignatureRequired = errors.New("dual signature required")
	ErrRemovalForbidden      = errors.New("entry removal forbidden")
	ErrStaleUpdate           = errors.New("update timestamp not newer")
	ErrEntryBudget           = errors.New("entry budget exhausted")
	ErrBadSnapshot           = errors.New("malformed secure boot snapshot")
)

// SecureBootConfig carries the bounds on the allowed and forbidden entry sets.
// Non-positive values mean no bound.
type SecureBootConfig struct {
	MaxAllowedEntries   int
	MaxForbiddenEntries int
}

// EfiEntry is one certificate or hash entry of a secure boot variable.
type EfiEntry struct {
	Owner       string
	Fingerprint string
	Kind        string
}

// SecureBootUpdate is one signed append package for one variable.
type SecureBootUpdate struct {
	Variable   string
	Signer     string
	Timestamp  int64
	Entries    []EfiEntry
	Signatures []string
	Remove     []string
}

// SecureBootVersion describes one variable after a successful update.
type SecureBootVersion struct {
	Variable  string
	Timestamp int64
	Entries   int
}

// SecureBootVerdict is the boot decision for one entry.
type SecureBootVerdict struct {
	Allowed     bool
	Reason      string
	Fingerprint string
}

// SecureBootStats reports update, rejection and entry totals.
type SecureBootStats struct {
	Updates          int
	Rejections       int
	PkUpdates        int
	KekUpdates       int
	DbUpdates        int
	DbxUpdates       int
	AllowedEntries   int
	ForbiddenEntries int
}

// SecureBootDbEnroller owns the PK, KEK, allowed and forbidden variable states.
type SecureBootDbEnroller struct {
	cfg SecureBootConfig
	mu  sync.Mutex
}

// NewSecureBootDbEnroller builds an empty enroller with the given limits.
func NewSecureBootDbEnroller(cfg SecureBootConfig) *SecureBootDbEnroller {
	return &SecureBootDbEnroller{cfg: cfg}
}

// Config returns the limits the enroller was built with.
func (e *SecureBootDbEnroller) Config() SecureBootConfig {
	return e.cfg
}

// Initialize enrolls the self-signed platform key.
func (e *SecureBootDbEnroller) Initialize(pk EfiEntry, signature string, timestamp int64) (SecureBootVersion, error) {
	return SecureBootVersion{}, errNotImplemented
}

// Apply enrolls one signed append package into one variable.
func (e *SecureBootDbEnroller) Apply(update SecureBootUpdate) (SecureBootVersion, error) {
	return SecureBootVersion{}, errNotImplemented
}

// Entries returns the entries of one variable.
func (e *SecureBootDbEnroller) Entries(variable string) ([]EfiEntry, bool) {
	return nil, false
}

// Version returns the timestamp of one variable.
func (e *SecureBootDbEnroller) Version(variable string) (int64, bool) {
	return 0, false
}

// Judge decides whether one entry may boot.
func (e *SecureBootDbEnroller) Judge(entry EfiEntry) (SecureBootVerdict, error) {
	return SecureBootVerdict{}, errNotImplemented
}

// AuthorizedSigners returns the fingerprints allowed to sign updates.
func (e *SecureBootDbEnroller) AuthorizedSigners() []string {
	return nil
}

// Stats reports the accumulated counters and entry gauges.
func (e *SecureBootDbEnroller) Stats() SecureBootStats {
	return SecureBootStats{}
}

// Snapshot exports variables, versions and counters.
func (e *SecureBootDbEnroller) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole enroller state from a snapshot.
func (e *SecureBootDbEnroller) Restore(data []byte) error {
	return errNotImplemented
}
