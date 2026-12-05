package task

import (
	"errors"
	"testing"

	impl "gsb/batch62-go-safety-auth-19"
)

func newClaimVerifier(max int) *impl.DomainClaimVerifier {
	return impl.NewDomainClaimVerifier(impl.VerifierConfig{MaxClaimsPerTenant: max})
}

func mustBeginClaim(t *testing.T, v *impl.DomainClaimVerifier, tenantID, domain string) impl.DomainClaim {
	t.Helper()
	claim, err := v.BeginClaim(tenantID, domain)
	if err != nil {
		t.Fatalf("BeginClaim(%q, %q) failed: %v", tenantID, domain, err)
	}
	return claim
}

func mustVerifyClaim(t *testing.T, v *impl.DomainClaimVerifier, tenantID, domain string, txtRecords ...string) impl.DomainClaim {
	t.Helper()
	claim, err := v.VerifyClaim(tenantID, domain, txtRecords)
	if err != nil {
		t.Fatalf("VerifyClaim(%q, %q) failed: %v", tenantID, domain, err)
	}
	return claim
}

func TestBeginClaimValidatesAndNormalizes(t *testing.T) {
	v := newClaimVerifier(4)
	if _, err := v.BeginClaim(" ", "example.com"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank tenant error = %v, want ErrInvalidRequest", err)
	}
	if _, err := v.BeginClaim("tenant-a", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank domain error = %v, want ErrInvalidRequest", err)
	}
	if _, err := v.BeginClaim("tenant-a", "nodot"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("domain without dot error = %v, want ErrInvalidRequest", err)
	}
	if _, err := v.BeginClaim("tenant-a", "@example.com"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("domain with at sign error = %v, want ErrInvalidRequest", err)
	}
	claim := mustBeginClaim(t, v, " Tenant-A ", " Example.COM ")
	if claim.TenantID != "Tenant-A" || claim.Domain != "example.com" || claim.Status != impl.ClaimPending || claim.Challenge == "" {
		t.Fatalf("claim = %+v, want Tenant-A on example.com pending with a challenge", claim)
	}
	found, ok := v.Claim("Tenant-A", "EXAMPLE.com")
	if !ok || found.Challenge != claim.Challenge {
		t.Fatalf("Claim = %+v/%v, want the normalized pending claim", found, ok)
	}
}

func TestBeginClaimIsIdempotent(t *testing.T) {
	v := newClaimVerifier(4)
	first := mustBeginClaim(t, v, "tenant-a", "example.com")
	second := mustBeginClaim(t, v, "tenant-a", "example.com")
	if second.Challenge != first.Challenge || second.Status != first.Status || second.Domain != first.Domain {
		t.Fatalf("second claim = %+v, want %+v", second, first)
	}
	stats := v.Stats()
	if stats.Tenants != 1 || stats.Domains != 1 || stats.Pending != 1 || stats.Verified != 0 || stats.Frozen != 0 {
		t.Fatalf("stats = %+v, want one pending claim", stats)
	}
}

func TestBeginClaimAllowsCompetingTenants(t *testing.T) {
	v := newClaimVerifier(4)
	one := mustBeginClaim(t, v, "tenant-a", "example.com")
	two := mustBeginClaim(t, v, "tenant-b", "example.com")
	if one.Challenge == two.Challenge {
		t.Fatalf("competing tenants received the same challenge %q", one.Challenge)
	}
	if one.Status != impl.ClaimPending || two.Status != impl.ClaimPending {
		t.Fatalf("competing claims = %+v/%+v, want both pending", one, two)
	}
	if stats := v.Stats(); stats.Tenants != 2 || stats.Domains != 1 || stats.Pending != 2 {
		t.Fatalf("stats = %+v, want two tenants and two pending claims", stats)
	}
}

func TestBeginClaimBudget(t *testing.T) {
	v := newClaimVerifier(1)
	first := mustBeginClaim(t, v, "tenant-a", "example.com")
	if _, err := v.BeginClaim("tenant-a", "example.org"); !errors.Is(err, impl.ErrClaimBudget) {
		t.Fatalf("second domain error = %v, want ErrClaimBudget", err)
	}
	again := mustBeginClaim(t, v, "tenant-a", "example.com")
	if again.Challenge != first.Challenge {
		t.Fatalf("idempotent claim at budget = %q, want %q", again.Challenge, first.Challenge)
	}
	if stats := v.Stats(); stats.Domains != 1 {
		t.Fatalf("domains = %d, want 1", stats.Domains)
	}
}

func TestVerifyClaimRequiresChallengeRecord(t *testing.T) {
	v := newClaimVerifier(4)
	claim := mustBeginClaim(t, v, "tenant-a", "example.com")
	if _, err := v.VerifyClaim("tenant-a", "example.com", nil); !errors.Is(err, impl.ErrChallengeMismatch) {
		t.Fatalf("empty TXT error = %v, want ErrChallengeMismatch", err)
	}
	if _, err := v.VerifyClaim("tenant-a", "example.com", []string{"other-value"}); !errors.Is(err, impl.ErrChallengeMismatch) {
		t.Fatalf("wrong TXT error = %v, want ErrChallengeMismatch", err)
	}
	status, ok := v.Claim("tenant-a", "example.com")
	if !ok || status.Status != impl.ClaimPending {
		t.Fatalf("claim after mismatch = %+v/%v, want pending", status, ok)
	}
	if tenant, ok := v.AutoJoin("example.com"); ok || tenant != "" {
		t.Fatalf("AutoJoin after mismatch = %q/%v, want no owner", tenant, ok)
	}
	verified := mustVerifyClaim(t, v, "tenant-a", "example.com", "unrelated", claim.Challenge)
	if verified.Status != impl.ClaimVerified {
		t.Fatalf("verified claim = %+v, want verified", verified)
	}
}

func TestVerifyClaimEnablesAutoJoin(t *testing.T) {
	v := newClaimVerifier(4)
	claim := mustBeginClaim(t, v, "tenant-a", "example.com")
	verified := mustVerifyClaim(t, v, "tenant-a", "example.com", claim.Challenge)
	if verified.Status != impl.ClaimVerified || verified.TenantID != "tenant-a" || verified.Domain != "example.com" {
		t.Fatalf("verified claim = %+v, want tenant-a verified on example.com", verified)
	}
	tenant, ok := v.AutoJoin("EXAMPLE.com")
	if !ok || tenant != "tenant-a" {
		t.Fatalf("AutoJoin = %q/%v, want tenant-a", tenant, ok)
	}
	if tenant, ok := v.AutoJoin("example.org"); ok || tenant != "" {
		t.Fatalf("AutoJoin on unclaimed domain = %q/%v, want no owner", tenant, ok)
	}
	if stats := v.Stats(); stats.Pending != 0 || stats.Verified != 1 {
		t.Fatalf("stats = %+v, want one verified claim", stats)
	}
}

func TestVerifyClaimFreezesLaterTenant(t *testing.T) {
	v := newClaimVerifier(4)
	first := mustBeginClaim(t, v, "tenant-a", "example.com")
	mustVerifyClaim(t, v, "tenant-a", "example.com", first.Challenge)
	second := mustBeginClaim(t, v, "tenant-b", "example.com")
	if _, err := v.VerifyClaim("tenant-b", "example.com", []string{second.Challenge}); !errors.Is(err, impl.ErrDomainFrozen) {
		t.Fatalf("second tenant error = %v, want ErrDomainFrozen", err)
	}
	frozen, ok := v.Claim("tenant-b", "example.com")
	if !ok || frozen.Status != impl.ClaimFrozen {
		t.Fatalf("second claim = %+v/%v, want frozen", frozen, ok)
	}
	if tenant, ok := v.AutoJoin("example.com"); !ok || tenant != "tenant-a" {
		t.Fatalf("AutoJoin after freeze = %q/%v, want tenant-a", tenant, ok)
	}
	stats := v.Stats()
	if stats.Verified != 1 || stats.Frozen != 1 {
		t.Fatalf("stats = %+v, want one verified and one frozen claim", stats)
	}
}

func TestVerifyClaimIsIdempotent(t *testing.T) {
	v := newClaimVerifier(4)
	claim := mustBeginClaim(t, v, "tenant-a", "example.com")
	mustVerifyClaim(t, v, "tenant-a", "example.com", claim.Challenge)
	again := mustVerifyClaim(t, v, "tenant-a", "example.com")
	if again.Status != impl.ClaimVerified || again.Challenge != claim.Challenge {
		t.Fatalf("second verification = %+v, want the verified claim", again)
	}
	if stats := v.Stats(); stats.Verified != 1 || stats.Pending != 0 {
		t.Fatalf("stats after repeat verification = %+v, want one verified claim", stats)
	}
}

func TestRevokeClaimDisablesAutoJoin(t *testing.T) {
	v := newClaimVerifier(4)
	claim := mustBeginClaim(t, v, "tenant-a", "example.com")
	mustVerifyClaim(t, v, "tenant-a", "example.com", claim.Challenge)
	if err := v.RevokeClaim("tenant-a", "example.com"); err != nil {
		t.Fatalf("RevokeClaim failed: %v", err)
	}
	if tenant, ok := v.AutoJoin("example.com"); ok || tenant != "" {
		t.Fatalf("AutoJoin after revoke = %q/%v, want no owner", tenant, ok)
	}
	if _, ok := v.Claim("tenant-a", "example.com"); ok {
		t.Fatal("revoked claim is still present")
	}
	if err := v.RevokeClaim("tenant-a", "example.com"); !errors.Is(err, impl.ErrClaimNotFound) {
		t.Fatalf("second revoke error = %v, want ErrClaimNotFound", err)
	}
	stats := v.Stats()
	if stats.Verified != 0 || stats.Pending != 0 || stats.Frozen != 0 {
		t.Fatalf("stats after revoke = %+v, want no claims", stats)
	}
}

func TestRevokeFrozenClaimRejected(t *testing.T) {
	v := newClaimVerifier(4)
	first := mustBeginClaim(t, v, "tenant-a", "example.com")
	mustVerifyClaim(t, v, "tenant-a", "example.com", first.Challenge)
	second := mustBeginClaim(t, v, "tenant-b", "example.com")
	if _, err := v.VerifyClaim("tenant-b", "example.com", []string{second.Challenge}); !errors.Is(err, impl.ErrDomainFrozen) {
		t.Fatalf("freeze error = %v, want ErrDomainFrozen", err)
	}
	if err := v.RevokeClaim("tenant-b", "example.com"); !errors.Is(err, impl.ErrNotOwner) {
		t.Fatalf("frozen revoke error = %v, want ErrNotOwner", err)
	}
	if tenant, ok := v.AutoJoin("example.com"); !ok || tenant != "tenant-a" {
		t.Fatalf("AutoJoin after frozen revoke = %q/%v, want tenant-a", tenant, ok)
	}
	frozen, ok := v.Claim("tenant-b", "example.com")
	if !ok || frozen.Status != impl.ClaimFrozen {
		t.Fatalf("frozen claim = %+v/%v, want still frozen", frozen, ok)
	}
}

func TestVerifyAfterRevokeNeedsFreshChallenge(t *testing.T) {
	v := newClaimVerifier(4)
	old := mustBeginClaim(t, v, "tenant-a", "example.com")
	mustVerifyClaim(t, v, "tenant-a", "example.com", old.Challenge)
	if err := v.RevokeClaim("tenant-a", "example.com"); err != nil {
		t.Fatalf("RevokeClaim failed: %v", err)
	}
	fresh := mustBeginClaim(t, v, "tenant-a", "example.com")
	if fresh.Challenge == old.Challenge {
		t.Fatalf("fresh claim reused the old challenge %q", old.Challenge)
	}
	if _, err := v.VerifyClaim("tenant-a", "example.com", []string{old.Challenge}); !errors.Is(err, impl.ErrChallengeMismatch) {
		t.Fatalf("old challenge error = %v, want ErrChallengeMismatch", err)
	}
	verified := mustVerifyClaim(t, v, "tenant-a", "example.com", fresh.Challenge)
	if verified.Status != impl.ClaimVerified {
		t.Fatalf("fresh claim = %+v, want verified", verified)
	}
}

func TestClaimsByTenantSorted(t *testing.T) {
	v := newClaimVerifier(4)
	mustBeginClaim(t, v, "tenant-a", "zeta.com")
	mustBeginClaim(t, v, "tenant-a", "alpha.com")
	mustBeginClaim(t, v, "tenant-a", "beta.com")
	mustBeginClaim(t, v, "tenant-b", "other.com")
	claims := v.ClaimsByTenant("tenant-a")
	if len(claims) != 3 {
		t.Fatalf("claims = %d, want 3", len(claims))
	}
	if claims[0].Domain != "alpha.com" || claims[1].Domain != "beta.com" || claims[2].Domain != "zeta.com" {
		t.Fatalf("claim order = %q/%q/%q, want alpha/beta/zeta", claims[0].Domain, claims[1].Domain, claims[2].Domain)
	}
	for _, claim := range claims {
		if claim.TenantID != "tenant-a" {
			t.Fatalf("claim tenant = %q, want tenant-a", claim.TenantID)
		}
	}
	if other := v.ClaimsByTenant("tenant-ghost"); len(other) != 0 {
		t.Fatalf("unknown tenant claims = %d, want 0", len(other))
	}
}

func TestStatsCountsClaimStatuses(t *testing.T) {
	v := newClaimVerifier(8)
	first := mustBeginClaim(t, v, "tenant-a", "alpha.com")
	mustVerifyClaim(t, v, "tenant-a", "alpha.com", first.Challenge)
	second := mustBeginClaim(t, v, "tenant-b", "alpha.com")
	if _, err := v.VerifyClaim("tenant-b", "alpha.com", []string{second.Challenge}); !errors.Is(err, impl.ErrDomainFrozen) {
		t.Fatalf("freeze error = %v, want ErrDomainFrozen", err)
	}
	mustBeginClaim(t, v, "tenant-b", "beta.com")
	stats := v.Stats()
	if stats.Tenants != 2 || stats.Domains != 2 {
		t.Fatalf("stats identity = %+v, want two tenants and two domains", stats)
	}
	if stats.Verified != 1 || stats.Frozen != 1 || stats.Pending != 1 {
		t.Fatalf("stats states = %+v, want one verified, one frozen and one pending", stats)
	}
}

func TestSnapshotRestorePreservesClaimsAndOwners(t *testing.T) {
	v := newClaimVerifier(8)
	first := mustBeginClaim(t, v, "tenant-a", "alpha.com")
	mustVerifyClaim(t, v, "tenant-a", "alpha.com", first.Challenge)
	second := mustBeginClaim(t, v, "tenant-b", "alpha.com")
	if _, err := v.VerifyClaim("tenant-b", "alpha.com", []string{second.Challenge}); !errors.Is(err, impl.ErrDomainFrozen) {
		t.Fatalf("freeze error = %v, want ErrDomainFrozen", err)
	}
	pending := mustBeginClaim(t, v, "tenant-b", "beta.com")
	before := v.Stats()
	data, err := v.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newClaimVerifier(99)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != v.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), v.Config())
	}
	if after := restored.Stats(); after != before {
		t.Fatalf("restored stats = %+v, want %+v", after, before)
	}
	if tenant, ok := restored.AutoJoin("alpha.com"); !ok || tenant != "tenant-a" {
		t.Fatalf("restored AutoJoin = %q/%v, want tenant-a", tenant, ok)
	}
	frozen, ok := restored.Claim("tenant-b", "alpha.com")
	if !ok || frozen.Status != impl.ClaimFrozen {
		t.Fatalf("restored frozen claim = %+v/%v, want frozen", frozen, ok)
	}
	if verified := mustVerifyClaim(t, restored, "tenant-b", "beta.com", pending.Challenge); verified.Status != impl.ClaimVerified {
		t.Fatalf("restored pending claim = %+v, want verified", verified)
	}
	if tenant, ok := restored.AutoJoin("beta.com"); !ok || tenant != "tenant-b" {
		t.Fatalf("AutoJoin after restored verification = %q/%v, want tenant-b", tenant, ok)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	v := newClaimVerifier(8)
	claim := mustBeginClaim(t, v, "tenant-a", "alpha.com")
	mustVerifyClaim(t, v, "tenant-a", "alpha.com", claim.Challenge)
	before := v.Stats()
	if err := v.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := v.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after := v.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	if tenant, ok := v.AutoJoin("alpha.com"); !ok || tenant != "tenant-a" {
		t.Fatalf("AutoJoin after bad restore = %q/%v, want tenant-a", tenant, ok)
	}
	status, ok := v.Claim("tenant-a", "alpha.com")
	if !ok || status.Status != impl.ClaimVerified || status.Challenge != claim.Challenge {
		t.Fatalf("claim after bad restore = %+v/%v, want the verified claim", status, ok)
	}
}
