package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while issuing and redeeming pre-authorized credential offers.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrInvalidKey         = errors.New("invalid holder key")
	ErrUnknownHolderKey   = errors.New("unknown holder key")
	ErrOfferExists        = errors.New("offer already exists")
	ErrOfferNotFound      = errors.New("offer not found")
	ErrOfferBudget        = errors.New("pending offer budget exhausted")
	ErrOfferExhausted     = errors.New("offer exhausted")
	ErrOfferWithdrawn     = errors.New("offer withdrawn")
	ErrChallengeActive    = errors.New("proof challenge already active")
	ErrChallengeRequired  = errors.New("proof challenge required")
	ErrChallengeMismatch  = errors.New("proof challenge mismatch")
	ErrBadTransactionCode = errors.New("bad transaction code")
	ErrBadProof           = errors.New("bad holder proof")
	ErrBadSnapshot        = errors.New("malformed offer snapshot")
)

// OfferState is the state of one credential offer.
type OfferState string

const (
	OfferPending   OfferState = "pending"
	OfferExhausted OfferState = "exhausted"
	OfferWithdrawn OfferState = "withdrawn"
)

// OfferConfig carries the per-offer issuance bound and the pending-offer
// bound. Non-positive values disable the corresponding bound, except
// MaxIssuesPerOffer, which defaults to one.
type OfferConfig struct {
	MaxIssuesPerOffer int
	MaxPendingOffers  int
}

// OfferInput describes one offer to register.
type OfferInput struct {
	OfferID         string
	CredentialType  string
	TransactionCode string
	HolderKeyID     string
}

// CredentialOffer is the public view of one offer.
type CredentialOffer struct {
	OfferID        string
	CredentialType string
	HolderKeyID    string
	State          OfferState
	Issues         int
	Remaining      int
	Failures       int
	CreatedAt      time.Time
}

// ProofChallenge is one single-use holder proof challenge.
type ProofChallenge struct {
	OfferID   string
	Challenge string
	IssuedAt  time.Time
}

// HolderProof carries the holder key identifier and its proof signature.
type HolderProof struct {
	KeyID     string
	Signature string
}

// Issuance is one credential issued from an offer.
type Issuance struct {
	CredentialID   string
	OfferID        string
	CredentialType string
	IssuedAt       time.Time
}

// OfferStats reports offer and issuance accounting.
type OfferStats struct {
	Offers       int
	Pending      int
	Exhausted    int
	Withdrawn    int
	Issued       int
	FailedProofs int
}

// CredentialOfferRedeemer owns holder keys, offers, challenges and issued
// credential identifiers.
type CredentialOfferRedeemer struct {
	cfg OfferConfig
	now time.Time
	mu  sync.Mutex
}

// NewCredentialOfferRedeemer builds an empty redeemer with the given config.
func NewCredentialOfferRedeemer(cfg OfferConfig) *CredentialOfferRedeemer {
	return &CredentialOfferRedeemer{cfg: cfg}
}

// Config returns the bounds the redeemer was built with.
func (r *CredentialOfferRedeemer) Config() OfferConfig {
	return r.cfg
}

// SetNow moves the module clock used for challenge and issuance timestamps.
func (r *CredentialOfferRedeemer) SetNow(now time.Time) {
	r.now = now
}

// RegisterHolderKey adds or atomically replaces one holder key.
func (r *CredentialOfferRedeemer) RegisterHolderKey(keyID, secret string) error {
	return errNotImplemented
}

// RevokeHolderKey removes one holder key.
func (r *CredentialOfferRedeemer) RevokeHolderKey(keyID string) error {
	return errNotImplemented
}

// IssueOffer registers one pre-authorized credential offer.
func (r *CredentialOfferRedeemer) IssueOffer(input OfferInput) (CredentialOffer, error) {
	return CredentialOffer{}, errNotImplemented
}

// LookupOffer returns the public view of one offer.
func (r *CredentialOfferRedeemer) LookupOffer(offerID string) (CredentialOffer, bool) {
	return CredentialOffer{}, false
}

// BeginProof issues a single-use challenge for one offer.
func (r *CredentialOfferRedeemer) BeginProof(offerID string) (ProofChallenge, error) {
	return ProofChallenge{}, errNotImplemented
}

// Redeem validates the transaction code and holder proof and issues one
// credential.
func (r *CredentialOfferRedeemer) Redeem(offerID, transactionCode string, proof HolderProof) (Issuance, error) {
	return Issuance{}, errNotImplemented
}

// WithdrawOffer retires one pending offer.
func (r *CredentialOfferRedeemer) WithdrawOffer(offerID string) error {
	return errNotImplemented
}

// Stats reports offer and issuance counters.
func (r *CredentialOfferRedeemer) Stats() OfferStats {
	return OfferStats{}
}

// Snapshot exports offers, challenges and issuance counters.
func (r *CredentialOfferRedeemer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole redeemer state from a snapshot.
func (r *CredentialOfferRedeemer) Restore(data []byte) error {
	return errNotImplemented
}
