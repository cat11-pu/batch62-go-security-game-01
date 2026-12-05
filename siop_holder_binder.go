package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrSubjectUnknown    = errors.New("subject has no registered holder key")
	ErrKeyMismatch       = errors.New("holder key does not match the registration")
	ErrKeyNotRegistered  = errors.New("holder key is not registered for the subject")
	ErrSignatureInvalid  = errors.New("holder signature is invalid")
	ErrChallengeNotFound = errors.New("challenge not found")
	ErrChallengeConsumed = errors.New("challenge already consumed")
	ErrChallengeBudget   = errors.New("challenge budget exhausted")
	ErrChallengeMismatch = errors.New("challenge does not belong to the relying party")
	ErrBadSnapshot       = errors.New("malformed holder binder snapshot")
)

// HolderConfig bounds the number of unconsumed challenges kept for one subject.
// A non-positive value means no bound.
type HolderConfig struct {
	MaxActiveChallenges int
}

// HolderKey is the public key material a subject registers and signs with.
type HolderKey struct {
	KeyID     string
	Algorithm string
	Material  string
}

// HolderRegistration is the stable subject-to-key binding.
type HolderRegistration struct {
	Subject     string
	KeyID       string
	Fingerprint string
	Generation  int
}

// Challenge is one relying-party challenge issued for a subject.
type Challenge struct {
	ChallengeID  string
	Subject      string
	RelyingParty string
	Value        string
	Consumed     bool
}

// SelfIssuedToken is a subject-issued assertion that names the holder key and
// challenge it was built for.
type SelfIssuedToken struct {
	Subject        string
	RelyingParty   string
	ChallengeValue string
	PublicKey      HolderKey
	Signature      string
}

// HolderAssertion is the verified result of one self-issued token.
type HolderAssertion struct {
	Subject      string
	KeyID        string
	Fingerprint  string
	RelyingParty string
	Generation   int
}

// HolderStats reports registrations, challenges and verification counters.
type HolderStats struct {
	Subjects         int
	ActiveChallenges int
	Authenticated    int
	Rejected         int
}

// SiopHolderBinder owns holder key registrations and the challenge state used
// to verify self-issued identity tokens.
type SiopHolderBinder struct {
	cfg HolderConfig
	mu  sync.Mutex
}

// NewSiopHolderBinder builds an empty binder with the given challenge budget.
func NewSiopHolderBinder(cfg HolderConfig) *SiopHolderBinder {
	return &SiopHolderBinder{cfg: cfg}
}

// Config returns the challenge budget the binder was built with.
func (b *SiopHolderBinder) Config() HolderConfig {
	return b.cfg
}

// RegisterHolder records the first holder key for a subject. Registering the
// same key again is accepted.
func (b *SiopHolderBinder) RegisterHolder(subject string, key HolderKey) (HolderRegistration, error) {
	return HolderRegistration{}, errNotImplemented
}

// RotateHolderKey replaces the registered holder key after proving knowledge of
// the current key.
func (b *SiopHolderBinder) RotateHolderKey(subject string, currentKey, newKey HolderKey) (HolderRegistration, error) {
	return HolderRegistration{}, errNotImplemented
}

// IssueChallenge creates one challenge for a registered subject and relying
// party.
func (b *SiopHolderBinder) IssueChallenge(subject, relyingParty string) (Challenge, error) {
	return Challenge{}, errNotImplemented
}

// ChallengeStatus returns one challenge by identifier.
func (b *SiopHolderBinder) ChallengeStatus(challengeID string) (Challenge, bool) {
	return Challenge{}, false
}

// VerifyToken checks the holder key binding, the challenge and the signature,
// then consumes the challenge.
func (b *SiopHolderBinder) VerifyToken(token SelfIssuedToken) (HolderAssertion, error) {
	return HolderAssertion{}, errNotImplemented
}

// RevokeSubject removes the registration and every challenge of a subject.
func (b *SiopHolderBinder) RevokeSubject(subject string) error {
	return errNotImplemented
}

// Stats reports registrations, active challenges and verification counters.
func (b *SiopHolderBinder) Stats() HolderStats {
	return HolderStats{}
}

// Snapshot exports registrations, pending and consumed challenges, sequence
// counters and statistics.
func (b *SiopHolderBinder) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole binder state from a snapshot.
func (b *SiopHolderBinder) Restore(data []byte) error {
	return errNotImplemented
}

// Fingerprint derives the stable fingerprint of a holder key.
func Fingerprint(key HolderKey) (string, error) {
	return "", errNotImplemented
}
