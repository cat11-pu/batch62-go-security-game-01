package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering documents, issuing canaries and revoking
// distributions.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrInvalidConfig   = errors.New("invalid config")
	ErrKeysNotSet      = errors.New("signing key not set")
	ErrDocumentExists  = errors.New("document already registered")
	ErrDocumentUnknown = errors.New("document not registered")
	ErrDocumentBudget  = errors.New("document budget exhausted")
	ErrCanaryBudget    = errors.New("canary budget exhausted")
	ErrCanaryCollision = errors.New("canary collision")
	ErrUnknownCanary   = errors.New("canary unknown")
	ErrInvalidState    = errors.New("invalid distribution state")
	ErrAlreadyRevoked  = errors.New("distribution already revoked")
	ErrBadSnapshot     = errors.New("malformed canary snapshot")
)

// Distribution states.
const (
	StateIssued      = "issued"
	StateDistributed = "distributed"
	StateRevoked     = "revoked"
	StateSuperseded  = "superseded"
)

// Verification statuses.
const (
	StatusHit        = "hit"
	StatusMiss       = "miss"
	StatusRevoked    = "revoked"
	StatusSuperseded = "superseded"
)

// CanaryConfig carries the canary width and registry bounds.
type CanaryConfig struct {
	CanaryBytes  int
	MaxDocuments int
	MaxCanaries  int
}

// DocumentRecord reports one registered document.
type DocumentRecord struct {
	Digest   string
	Canaries int
}

// Distribution is one canary handed to one recipient for one document.
type Distribution struct {
	DocumentDigest string
	Recipient      string
	Canary         string
	IssuedTick     int64
	State          string
	SupersededBy   string
}

// VerifyResult reports one canary verification decision.
type VerifyResult struct {
	Status       string
	Distribution Distribution
}

// CanaryStats reports document, canary and verification totals.
type CanaryStats struct {
	Documents   int
	Issued      int
	Distributed int
	Revoked     int
	Superseded  int
	Verified    int
	Hits        int
	Misses      int
}

// DocumentCanaryIssuer owns registered documents, signed canaries and their
// distribution states.
type DocumentCanaryIssuer struct {
	cfg CanaryConfig
	mu  sync.Mutex
}

// NewDocumentCanaryIssuer builds an empty issuer with the given bounds.
func NewDocumentCanaryIssuer(cfg CanaryConfig) *DocumentCanaryIssuer {
	return &DocumentCanaryIssuer{cfg: cfg}
}

// Config returns the bounds the issuer was built with.
func (i *DocumentCanaryIssuer) Config() CanaryConfig {
	return i.cfg
}

// SetSigningKey installs the key used to sign and verify canaries.
func (i *DocumentCanaryIssuer) SetSigningKey(key []byte) error {
	return errNotImplemented
}

// RegisterDocument records one document digest as issuable.
func (i *DocumentCanaryIssuer) RegisterDocument(digest string) error {
	return errNotImplemented
}

// Document returns one registered document.
func (i *DocumentCanaryIssuer) Document(digest string) (DocumentRecord, bool) {
	return DocumentRecord{}, false
}

// Issue derives and signs a new canary for one recipient.
func (i *DocumentCanaryIssuer) Issue(digest, recipient string, tick int64) (Distribution, error) {
	return Distribution{}, errNotImplemented
}

// MarkDistributed moves one issued canary to the distributed state.
func (i *DocumentCanaryIssuer) MarkDistributed(canary string) error {
	return errNotImplemented
}

// Revoke permanently revokes one distribution.
func (i *DocumentCanaryIssuer) Revoke(canary string) error {
	return errNotImplemented
}

// Verify checks one canary and attributes it to its distribution.
func (i *DocumentCanaryIssuer) Verify(canary string) (VerifyResult, error) {
	return VerifyResult{}, errNotImplemented
}

// Lookup returns one distribution by canary.
func (i *DocumentCanaryIssuer) Lookup(canary string) (Distribution, bool) {
	return Distribution{}, false
}

// Stats reports document, canary and verification totals.
func (i *DocumentCanaryIssuer) Stats() CanaryStats {
	return CanaryStats{}
}

// Reset clears documents, canaries and counters while keeping the config and
// signing key.
func (i *DocumentCanaryIssuer) Reset() {
}

// Snapshot exports documents, canaries, the sequence and counters.
func (i *DocumentCanaryIssuer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the issuer state from a snapshot.
func (i *DocumentCanaryIssuer) Restore(data []byte) error {
	return errNotImplemented
}
