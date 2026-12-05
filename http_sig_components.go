package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering keys and verifying message signatures.
var (
	ErrInvalidKey            = errors.New("invalid signing key")
	ErrKeyExists             = errors.New("signing key already exists")
	ErrKeyUnknown            = errors.New("signing key unknown")
	ErrInvalidComponent      = errors.New("invalid covered component")
	ErrCoveredEmpty          = errors.New("covered component list is empty")
	ErrCoveredBudget         = errors.New("covered component budget exhausted")
	ErrCoveredDuplicate      = errors.New("duplicate covered component")
	ErrComponentMissing      = errors.New("covered component missing from request")
	ErrCoverageMissingDigest = errors.New("request body is not bound to a covered content digest")
	ErrDigestMismatch        = errors.New("content digest does not match the body")
	ErrSignatureMismatch     = errors.New("message signature mismatch")
	ErrCoverageViolation     = errors.New("covered content digest does not match the body")
	ErrBadSnapshot           = errors.New("malformed signature snapshot")
)

// SigConfig carries the bound on covered components per signature.
type SigConfig struct {
	MaxCovered int
}

// SignedRequest is one HTTP message offered for signing or verification.
type SignedRequest struct {
	Method    string
	TargetURI string
	Headers   map[string][]string
	Body      []byte
}

// Signature carries the key id, the covered components and the
// authentication code.
type Signature struct {
	KeyID   string
	Covered []string
	Value   string
}

// SigVerdict records one verification outcome.
type SigVerdict struct {
	Allowed   bool
	Covered   int
	BodyBound bool
}

// SigStats reports key and verification counters.
type SigStats struct {
	Keys              int
	Verified          int
	Allowed           int
	Rejected          int
	DigestChecks      int
	MissingComponents int
}

// HttpSigComponents owns signing keys, the covered component rules and the
// content digest binding.
type HttpSigComponents struct {
	cfg SigConfig
	mu  sync.Mutex
}

// NewHttpSigComponents builds an empty signature guard.
func NewHttpSigComponents(cfg SigConfig) *HttpSigComponents {
	return &HttpSigComponents{cfg: cfg}
}

// Config returns the configuration the guard was built with.
func (g *HttpSigComponents) Config() SigConfig {
	return g.cfg
}

// AddKey registers one signing key and its secret.
func (g *HttpSigComponents) AddKey(keyID, secret string) error {
	return errNotImplemented
}

// RemoveKey drops one signing key.
func (g *HttpSigComponents) RemoveKey(keyID string) error {
	return errNotImplemented
}

// Digest returns the content digest text for one body.
func (g *HttpSigComponents) Digest(body []byte) string {
	return ""
}

// BaseString rebuilds the signature base string from the covered components.
func (g *HttpSigComponents) BaseString(req SignedRequest, covered []string) (string, error) {
	return "", errNotImplemented
}

// Coverage validates the covered component list and the content digest
// binding.
func (g *HttpSigComponents) Coverage(req SignedRequest, covered []string) error {
	return errNotImplemented
}

// Sign produces one message signature.
func (g *HttpSigComponents) Sign(keyID string, req SignedRequest, covered []string) (Signature, error) {
	return Signature{}, errNotImplemented
}

// Verify checks one message signature and its coverage rules.
func (g *HttpSigComponents) Verify(req SignedRequest, sig Signature) (SigVerdict, error) {
	return SigVerdict{}, errNotImplemented
}

// Stats reports key and verification counters.
func (g *HttpSigComponents) Stats() SigStats {
	return SigStats{}
}

// Snapshot exports keys, configuration and counters.
func (g *HttpSigComponents) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole signature guard state from a snapshot.
func (g *HttpSigComponents) Restore(data []byte) error {
	return errNotImplemented
}
