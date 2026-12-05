package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrClaimNotFound     = errors.New("claim not found")
	ErrClaimBudget       = errors.New("claim budget exhausted")
	ErrChallengeMismatch = errors.New("published TXT records do not carry the challenge")
	ErrDomainFrozen      = errors.New("domain already verified by another tenant")
	ErrNotOwner          = errors.New("tenant does not own the claim")
	ErrBadSnapshot       = errors.New("malformed domain claim snapshot")
)

// ClaimStatus is the state of one tenant claim on one email domain.
type ClaimStatus string

const (
	ClaimPending  ClaimStatus = "pending"
	ClaimVerified ClaimStatus = "verified"
	ClaimFrozen   ClaimStatus = "frozen"
)

// VerifierConfig bounds the claims one tenant may hold. A non-positive value
// means no bound.
type VerifierConfig struct {
	MaxClaimsPerTenant int
}

// DomainClaim is one tenant claim together with its challenge token.
type DomainClaim struct {
	TenantID  string
	Domain    string
	Status    ClaimStatus
	Challenge string
}

// ClaimStats reports tenants, domains and claim states.
type ClaimStats struct {
	Tenants  int
	Domains  int
	Pending  int
	Verified int
	Frozen   int
}

// DomainClaimVerifier owns domain claims, challenge tokens, the verified owner
// of each domain and the automatic join decision.
type DomainClaimVerifier struct {
	cfg VerifierConfig
	mu  sync.Mutex
}

// NewDomainClaimVerifier builds an empty verifier with the given claim budget.
func NewDomainClaimVerifier(cfg VerifierConfig) *DomainClaimVerifier {
	return &DomainClaimVerifier{cfg: cfg}
}

// Config returns the claim budget the verifier was built with.
func (v *DomainClaimVerifier) Config() VerifierConfig {
	return v.cfg
}

// BeginClaim starts or returns the claim of one tenant on one domain.
func (v *DomainClaimVerifier) BeginClaim(tenantID, domain string) (DomainClaim, error) {
	return DomainClaim{}, errNotImplemented
}

// Claim returns one tenant claim.
func (v *DomainClaimVerifier) Claim(tenantID, domain string) (DomainClaim, bool) {
	return DomainClaim{}, false
}

// VerifyClaim checks the published TXT records and moves a pending claim to
// verified or frozen.
func (v *DomainClaimVerifier) VerifyClaim(tenantID, domain string, txtRecords []string) (DomainClaim, error) {
	return DomainClaim{}, errNotImplemented
}

// AutoJoin returns the tenant that currently owns the verified domain.
func (v *DomainClaimVerifier) AutoJoin(domain string) (string, bool) {
	return "", false
}

// RevokeClaim removes one claim and, when verified, disables automatic join.
func (v *DomainClaimVerifier) RevokeClaim(tenantID, domain string) error {
	return errNotImplemented
}

// ClaimsByTenant lists the claims of one tenant ordered by domain.
func (v *DomainClaimVerifier) ClaimsByTenant(tenantID string) []DomainClaim {
	return nil
}

// Stats reports tenants, domains and claim states.
func (v *DomainClaimVerifier) Stats() ClaimStats {
	return ClaimStats{}
}

// Snapshot exports claims, verified domain owners, sequence counters and
// statistics.
func (v *DomainClaimVerifier) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole verifier state from a snapshot.
func (v *DomainClaimVerifier) Restore(data []byte) error {
	return errNotImplemented
}
