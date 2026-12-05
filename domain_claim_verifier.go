package task

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
)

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
// of each domain and the automatic join decision. All state changes happen
// under the single mutex so the conflict verdict for one domain is atomic.
type DomainClaimVerifier struct {
	cfg       VerifierConfig
	mu        sync.Mutex
	claims    map[string]map[string]DomainClaim
	owners    map[string]string
	challenge uint64
}

// NewDomainClaimVerifier builds an empty verifier with the given claim budget.
func NewDomainClaimVerifier(cfg VerifierConfig) *DomainClaimVerifier {
	return &DomainClaimVerifier{
		cfg:    cfg,
		claims: make(map[string]map[string]DomainClaim),
		owners: make(map[string]string),
	}
}

// Config returns the claim budget the verifier was built with.
func (v *DomainClaimVerifier) Config() VerifierConfig {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.cfg
}

// normalizeDomain trims and lowercases the domain and rejects malformed input.
func normalizeDomain(domain string) (string, error) {
	domain = strings.ToLower(strings.TrimSpace(domain))
	if domain == "" {
		return "", ErrInvalidRequest
	}
	if !strings.Contains(domain, ".") ||
		strings.ContainsAny(domain, " \t\r\n") ||
		strings.Contains(domain, "@") ||
		strings.Contains(domain, "/") {
		return "", ErrInvalidRequest
	}
	return domain, nil
}

// normalizeRequest trims the tenant identifier, normalizes the domain and
// rejects malformed input.
func normalizeRequest(tenantID, domain string) (string, string, error) {
	tenantID = strings.TrimSpace(tenantID)
	if tenantID == "" {
		return "", "", ErrInvalidRequest
	}
	domain, err := normalizeDomain(domain)
	if err != nil {
		return "", "", err
	}
	return tenantID, domain, nil
}

// newChallenge derives a unique challenge token from the monotonic sequence
// counter and fresh random bytes, so repeated claims never reuse a token.
func (v *DomainClaimVerifier) newChallenge() string {
	v.challenge++
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return "dcv-challenge-" + strconv.FormatUint(v.challenge, 10)
	}
	return "dcv-challenge-" + strconv.FormatUint(v.challenge, 10) + "-" + hex.EncodeToString(random)
}

// BeginClaim starts or returns the claim of one tenant on one domain.
func (v *DomainClaimVerifier) BeginClaim(tenantID, domain string) (DomainClaim, error) {
	tenantID, domain, err := normalizeRequest(tenantID, domain)
	if err != nil {
		return DomainClaim{}, err
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	if tenantClaims, ok := v.claims[tenantID]; ok {
		if existing, ok := tenantClaims[domain]; ok {
			return existing, nil
		}
	}
	if v.cfg.MaxClaimsPerTenant > 0 && len(v.claims[tenantID]) >= v.cfg.MaxClaimsPerTenant {
		return DomainClaim{}, ErrClaimBudget
	}

	claim := DomainClaim{
		TenantID:  tenantID,
		Domain:    domain,
		Status:    ClaimPending,
		Challenge: v.newChallenge(),
	}
	if v.claims[tenantID] == nil {
		v.claims[tenantID] = make(map[string]DomainClaim)
	}
	v.claims[tenantID][domain] = claim
	return claim, nil
}

// Claim returns one tenant claim.
func (v *DomainClaimVerifier) Claim(tenantID, domain string) (DomainClaim, bool) {
	tenantID, domain, err := normalizeRequest(tenantID, domain)
	if err != nil {
		return DomainClaim{}, false
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	tenantClaims, ok := v.claims[tenantID]
	if !ok {
		return DomainClaim{}, false
	}
	claim, ok := tenantClaims[domain]
	return claim, ok
}

// VerifyClaim checks the published TXT records and moves a pending claim to
// verified or frozen. The challenge must appear as one complete TXT record.
func (v *DomainClaimVerifier) VerifyClaim(tenantID, domain string, txtRecords []string) (DomainClaim, error) {
	tenantID, domain, err := normalizeRequest(tenantID, domain)
	if err != nil {
		return DomainClaim{}, err
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	tenantClaims, ok := v.claims[tenantID]
	if !ok {
		return DomainClaim{}, ErrClaimNotFound
	}
	claim, ok := tenantClaims[domain]
	if !ok {
		return DomainClaim{}, ErrClaimNotFound
	}

	switch claim.Status {
	case ClaimVerified:
		return claim, nil
	case ClaimFrozen:
		return claim, ErrDomainFrozen
	}

	matched := false
	for _, record := range txtRecords {
		if record == claim.Challenge {
			matched = true
			break
		}
	}
	if !matched {
		return claim, ErrChallengeMismatch
	}

	if owner, exists := v.owners[domain]; exists && owner != tenantID {
		claim.Status = ClaimFrozen
		tenantClaims[domain] = claim
		return claim, ErrDomainFrozen
	}

	claim.Status = ClaimVerified
	tenantClaims[domain] = claim
	v.owners[domain] = tenantID
	return claim, nil
}

// AutoJoin returns the tenant that currently owns the verified domain.
func (v *DomainClaimVerifier) AutoJoin(domain string) (string, bool) {
	domain, err := normalizeDomain(domain)
	if err != nil {
		return "", false
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	owner, ok := v.owners[domain]
	return owner, ok
}

// RevokeClaim removes one claim and, when verified, disables automatic join.
// Frozen claims stay untouched because their tenant never owned the domain.
func (v *DomainClaimVerifier) RevokeClaim(tenantID, domain string) error {
	tenantID, domain, err := normalizeRequest(tenantID, domain)
	if err != nil {
		return err
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	tenantClaims, ok := v.claims[tenantID]
	if !ok {
		return ErrClaimNotFound
	}
	claim, ok := tenantClaims[domain]
	if !ok {
		return ErrClaimNotFound
	}

	if claim.Status == ClaimFrozen {
		return ErrNotOwner
	}

	delete(tenantClaims, domain)
	if len(tenantClaims) == 0 {
		delete(v.claims, tenantID)
	}
	if claim.Status == ClaimVerified && v.owners[domain] == tenantID {
		delete(v.owners, domain)
	}
	return nil
}

// ClaimsByTenant lists the claims of one tenant ordered by domain.
func (v *DomainClaimVerifier) ClaimsByTenant(tenantID string) []DomainClaim {
	tenantID = strings.TrimSpace(tenantID)

	v.mu.Lock()
	defer v.mu.Unlock()

	tenantClaims, ok := v.claims[tenantID]
	claims := make([]DomainClaim, 0, len(tenantClaims))
	if !ok {
		return claims
	}
	for _, claim := range tenantClaims {
		claims = append(claims, claim)
	}
	sort.Slice(claims, func(i, j int) bool {
		return claims[i].Domain < claims[j].Domain
	})
	return claims
}

// Stats reports tenants, domains and claim states.
func (v *DomainClaimVerifier) Stats() ClaimStats {
	v.mu.Lock()
	defer v.mu.Unlock()

	domains := make(map[string]struct{})
	stats := ClaimStats{Tenants: len(v.claims)}
	for _, tenantClaims := range v.claims {
		for _, claim := range tenantClaims {
			domains[claim.Domain] = struct{}{}
			switch claim.Status {
			case ClaimPending:
				stats.Pending++
			case ClaimVerified:
				stats.Verified++
			case ClaimFrozen:
				stats.Frozen++
			}
		}
	}
	stats.Domains = len(domains)
	return stats
}

const snapshotVersion = 1

type claimSnapshot struct {
	Version   int                      `json:"version"`
	Config    VerifierConfig           `json:"config"`
	Claims    map[string][]DomainClaim `json:"claims"`
	Owners    map[string]string        `json:"owners"`
	Challenge uint64                   `json:"challenge"`
}

// Snapshot exports claims, verified domain owners, sequence counters and
// statistics.
func (v *DomainClaimVerifier) Snapshot() ([]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	claims := make(map[string][]DomainClaim, len(v.claims))
	for tenantID, tenantClaims := range v.claims {
		list := make([]DomainClaim, 0, len(tenantClaims))
		for _, claim := range tenantClaims {
			list = append(list, claim)
		}
		sort.Slice(list, func(i, j int) bool {
			return list[i].Domain < list[j].Domain
		})
		claims[tenantID] = list
	}

	snapshot := claimSnapshot{
		Version:   snapshotVersion,
		Config:    v.cfg,
		Claims:    claims,
		Owners:    v.owners,
		Challenge: v.challenge,
	}
	return json.Marshal(snapshot)
}

// Restore replaces the whole verifier state from a snapshot. Malformed payloads
// are rejected before any state is touched.
func (v *DomainClaimVerifier) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot claimSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != snapshotVersion || snapshot.Claims == nil || snapshot.Owners == nil {
		return ErrBadSnapshot
	}

	statuses := map[ClaimStatus]bool{
		ClaimPending:  true,
		ClaimVerified: true,
		ClaimFrozen:   true,
	}
	claims := make(map[string]map[string]DomainClaim, len(snapshot.Claims))
	for tenantID, list := range snapshot.Claims {
		if strings.TrimSpace(tenantID) == "" {
			return ErrBadSnapshot
		}
		tenantClaims := make(map[string]DomainClaim, len(list))
		for _, claim := range list {
			if strings.TrimSpace(claim.TenantID) == "" || claim.TenantID != tenantID {
				return ErrBadSnapshot
			}
			if _, _, err := normalizeRequest(claim.TenantID, claim.Domain); err != nil {
				return ErrBadSnapshot
			}
			if claim.Challenge == "" || !statuses[claim.Status] {
				return ErrBadSnapshot
			}
			if _, exists := tenantClaims[claim.Domain]; exists {
				return ErrBadSnapshot
			}
			tenantClaims[claim.Domain] = claim
		}
		claims[tenantID] = tenantClaims
	}

	owners := make(map[string]string, len(snapshot.Owners))
	for domain, owner := range snapshot.Owners {
		if _, _, err := normalizeRequest(owner, domain); err != nil {
			return ErrBadSnapshot
		}
		tenantClaims, ok := claims[owner]
		if !ok {
			return ErrBadSnapshot
		}
		claim, ok := tenantClaims[domain]
		if !ok || claim.Status != ClaimVerified {
			return ErrBadSnapshot
		}
		owners[domain] = owner
	}
	for tenantID, tenantClaims := range claims {
		for domain, claim := range tenantClaims {
			if claim.Status != ClaimVerified {
				continue
			}
			if owner, ok := owners[domain]; !ok || owner != tenantID {
				return ErrBadSnapshot
			}
		}
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	v.cfg = snapshot.Config
	v.claims = claims
	v.owners = owners
	v.challenge = snapshot.Challenge
	return nil
}
