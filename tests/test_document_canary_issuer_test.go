package task

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-other-02"
)

var testSigningKey = []byte("unit-test-canary-signing-key-0123456789")

func baseCanaryConfig() impl.CanaryConfig {
	return impl.CanaryConfig{CanaryBytes: 12, MaxDocuments: 4, MaxCanaries: 32}
}

func newIssuer(t *testing.T) *impl.DocumentCanaryIssuer {
	t.Helper()
	issuer := impl.NewDocumentCanaryIssuer(baseCanaryConfig())
	if err := issuer.SetSigningKey(testSigningKey); err != nil {
		t.Fatalf("SetSigningKey failed: %v", err)
	}
	return issuer
}

func mustRegisterDocument(t *testing.T, issuer *impl.DocumentCanaryIssuer, digest string) {
	t.Helper()
	if err := issuer.RegisterDocument(digest); err != nil {
		t.Fatalf("RegisterDocument(%q) failed: %v", digest, err)
	}
}

func mustIssue(t *testing.T, issuer *impl.DocumentCanaryIssuer, digest, recipient string) impl.Distribution {
	t.Helper()
	distribution, err := issuer.Issue(digest, recipient, 0)
	if err != nil {
		t.Fatalf("Issue(%q, %q) failed: %v", digest, recipient, err)
	}
	return distribution
}

func TestRegisterDocumentValidates(t *testing.T) {
	issuer := newIssuer(t)
	if err := issuer.RegisterDocument(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank digest error = %v, want ErrInvalidRequest", err)
	}
	mustRegisterDocument(t, issuer, "doc-a")
	if err := issuer.RegisterDocument("doc-a"); !errors.Is(err, impl.ErrDocumentExists) {
		t.Fatalf("duplicate document error = %v, want ErrDocumentExists", err)
	}
	if _, ok := issuer.Document("doc-a"); !ok {
		t.Fatal("Document missed the registered digest")
	}
}

func TestRegisterDocumentBudget(t *testing.T) {
	cfg := baseCanaryConfig()
	cfg.MaxDocuments = 1
	issuer := impl.NewDocumentCanaryIssuer(cfg)
	if err := issuer.SetSigningKey(testSigningKey); err != nil {
		t.Fatalf("SetSigningKey failed: %v", err)
	}
	mustRegisterDocument(t, issuer, "doc-a")
	if err := issuer.RegisterDocument("doc-b"); !errors.Is(err, impl.ErrDocumentBudget) {
		t.Fatalf("second document error = %v, want ErrDocumentBudget", err)
	}
}

func TestIssueRequiresKeyAndDocument(t *testing.T) {
	issuer := impl.NewDocumentCanaryIssuer(baseCanaryConfig())
	if _, err := issuer.Issue("doc-a", "alice", 0); !errors.Is(err, impl.ErrKeysNotSet) {
		t.Fatalf("issue without key error = %v, want ErrKeysNotSet", err)
	}
	if err := issuer.SetSigningKey(testSigningKey); err != nil {
		t.Fatalf("SetSigningKey failed: %v", err)
	}
	if _, err := issuer.Issue("doc-a", "alice", 0); !errors.Is(err, impl.ErrDocumentUnknown) {
		t.Fatalf("issue for unknown document error = %v, want ErrDocumentUnknown", err)
	}
	mustRegisterDocument(t, issuer, "doc-a")
	if _, err := issuer.Issue("doc-a", " ", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank recipient error = %v, want ErrInvalidRequest", err)
	}
}

func TestIssueDerivesDistinctCanaries(t *testing.T) {
	issuer := newIssuer(t)
	mustRegisterDocument(t, issuer, "doc-a")
	first := mustIssue(t, issuer, "doc-a", "alice")
	second := mustIssue(t, issuer, "doc-a", "bob")
	if first.Canary == second.Canary {
		t.Fatalf("two recipients received the same canary %q", first.Canary)
	}
	if first.State != impl.StateIssued || first.DocumentDigest != "doc-a" || first.Recipient != "alice" {
		t.Fatalf("distribution = %+v, want an issued canary for alice", first)
	}
	if _, ok := issuer.Lookup(first.Canary); !ok {
		t.Fatal("Lookup missed the first canary")
	}
}

func TestVerifyHit(t *testing.T) {
	issuer := newIssuer(t)
	mustRegisterDocument(t, issuer, "doc-a")
	distribution := mustIssue(t, issuer, "doc-a", "alice")
	result, err := issuer.Verify(distribution.Canary)
	if err != nil {
		t.Fatalf("Verify error = %v, want nil", err)
	}
	if result.Status != impl.StatusHit {
		t.Fatalf("status = %q, want %q", result.Status, impl.StatusHit)
	}
	if result.Distribution.Canary != distribution.Canary || result.Distribution.Recipient != "alice" {
		t.Fatalf("distribution = %+v, want the issued canary and recipient", result.Distribution)
	}
	if stats := issuer.Stats(); stats.Hits != 1 {
		t.Fatalf("stats = %+v, want one hit", stats)
	}
}

func TestMarkDistributed(t *testing.T) {
	issuer := newIssuer(t)
	mustRegisterDocument(t, issuer, "doc-a")
	distribution := mustIssue(t, issuer, "doc-a", "alice")
	if err := issuer.MarkDistributed(distribution.Canary); err != nil {
		t.Fatalf("MarkDistributed error = %v, want nil", err)
	}
	record, ok := issuer.Lookup(distribution.Canary)
	if !ok || record.State != impl.StateDistributed {
		t.Fatalf("record = %+v/%v, want the distributed state", record, ok)
	}
	result, err := issuer.Verify(distribution.Canary)
	if err != nil || result.Status != impl.StatusHit || result.Distribution.State != impl.StateDistributed {
		t.Fatalf("verification = %+v/%v, want a hit in the distributed state", result, err)
	}
}

func TestMarkDistributedRejectsInvalidState(t *testing.T) {
	issuer := newIssuer(t)
	mustRegisterDocument(t, issuer, "doc-a")
	distribution := mustIssue(t, issuer, "doc-a", "alice")
	if err := issuer.MarkDistributed(distribution.Canary); err != nil {
		t.Fatalf("first MarkDistributed error = %v, want nil", err)
	}
	if err := issuer.MarkDistributed(distribution.Canary); !errors.Is(err, impl.ErrInvalidState) {
		t.Fatalf("second MarkDistributed error = %v, want ErrInvalidState", err)
	}
	if err := issuer.MarkDistributed("missing-canary"); !errors.Is(err, impl.ErrUnknownCanary) {
		t.Fatalf("unknown canary error = %v, want ErrUnknownCanary", err)
	}
}

func TestRevokeKeepsRecord(t *testing.T) {
	issuer := newIssuer(t)
	mustRegisterDocument(t, issuer, "doc-a")
	distribution := mustIssue(t, issuer, "doc-a", "alice")
	if err := issuer.Revoke(distribution.Canary); err != nil {
		t.Fatalf("Revoke error = %v, want nil", err)
	}
	result, err := issuer.Verify(distribution.Canary)
	if err != nil {
		t.Fatalf("Verify error = %v, want nil", err)
	}
	if result.Status != impl.StatusRevoked || result.Distribution.Canary != distribution.Canary {
		t.Fatalf("verification = %+v, want the revoked distribution", result)
	}
	record, ok := issuer.Lookup(distribution.Canary)
	if !ok || record.State != impl.StateRevoked {
		t.Fatalf("record = %+v/%v, want a retained revoked record", record, ok)
	}
	if stats := issuer.Stats(); stats.Revoked != 1 {
		t.Fatalf("stats = %+v, want one revoked distribution", stats)
	}
}

func TestSecondRevokeRejected(t *testing.T) {
	issuer := newIssuer(t)
	mustRegisterDocument(t, issuer, "doc-a")
	distribution := mustIssue(t, issuer, "doc-a", "alice")
	if err := issuer.Revoke(distribution.Canary); err != nil {
		t.Fatalf("first Revoke error = %v, want nil", err)
	}
	if err := issuer.Revoke(distribution.Canary); !errors.Is(err, impl.ErrAlreadyRevoked) {
		t.Fatalf("second Revoke error = %v, want ErrAlreadyRevoked", err)
	}
	record, ok := issuer.Lookup(distribution.Canary)
	if !ok || record.State != impl.StateRevoked {
		t.Fatalf("record = %+v/%v, want the revoked state to remain", record, ok)
	}
	if stats := issuer.Stats(); stats.Revoked != 1 {
		t.Fatalf("stats = %+v, want the revocation counted once", stats)
	}
}

func TestVerifyUnknownCanaryMisses(t *testing.T) {
	issuer := newIssuer(t)
	mustRegisterDocument(t, issuer, "doc-a")
	unknown := strings.Repeat("a", 24) + "." + strings.Repeat("b", 16)
	result, err := issuer.Verify(unknown)
	if err != nil {
		t.Fatalf("Verify error = %v, want nil", err)
	}
	if result.Status != impl.StatusMiss {
		t.Fatalf("status = %q, want %q", result.Status, impl.StatusMiss)
	}
	if _, ok := issuer.Lookup(unknown); ok {
		t.Fatal("Lookup found an unregistered canary")
	}
}

func TestReissueAfterRevokeKeepsOldRevoked(t *testing.T) {
	issuer := newIssuer(t)
	mustRegisterDocument(t, issuer, "doc-a")
	first := mustIssue(t, issuer, "doc-a", "alice")
	if err := issuer.Revoke(first.Canary); err != nil {
		t.Fatalf("Revoke error = %v, want nil", err)
	}
	second := mustIssue(t, issuer, "doc-a", "alice")
	if second.Canary == first.Canary {
		t.Fatalf("re-issue reused the canary %q", first.Canary)
	}
	oldResult, err := issuer.Verify(first.Canary)
	if err != nil || oldResult.Status != impl.StatusRevoked {
		t.Fatalf("old canary verification = %+v/%v, want revoked", oldResult, err)
	}
	newResult, err := issuer.Verify(second.Canary)
	if err != nil || newResult.Status != impl.StatusHit {
		t.Fatalf("new canary verification = %+v/%v, want hit", newResult, err)
	}
}

func TestStatsAndReset(t *testing.T) {
	issuer := newIssuer(t)
	mustRegisterDocument(t, issuer, "doc-a")
	distribution := mustIssue(t, issuer, "doc-a", "alice")
	if _, err := issuer.Verify(distribution.Canary); err != nil {
		t.Fatalf("Verify error = %v, want nil", err)
	}
	stats := issuer.Stats()
	if stats.Documents != 1 || stats.Issued != 1 || stats.Hits != 1 {
		t.Fatalf("stats = %+v, want one document, one issued canary and one hit", stats)
	}
	issuer.Reset()
	if stats := issuer.Stats(); stats != (impl.CanaryStats{}) {
		t.Fatalf("stats after Reset = %+v, want zero", stats)
	}
	if _, ok := issuer.Document("doc-a"); ok {
		t.Fatal("Reset kept a registered document")
	}
	if _, ok := issuer.Lookup(distribution.Canary); ok {
		t.Fatal("Reset kept a canary")
	}
	mustRegisterDocument(t, issuer, "doc-b")
	if _, err := issuer.Issue("doc-b", "alice", 0); err != nil {
		t.Fatalf("Issue after Reset error = %v, want the signing key to survive", err)
	}
}

func TestSnapshotRestorePreservesState(t *testing.T) {
	issuer := newIssuer(t)
	mustRegisterDocument(t, issuer, "doc-a")
	revoked := mustIssue(t, issuer, "doc-a", "alice")
	if err := issuer.Revoke(revoked.Canary); err != nil {
		t.Fatalf("Revoke error = %v, want nil", err)
	}
	active := mustIssue(t, issuer, "doc-a", "alice")
	data, err := issuer.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot error = %v, want nil", err)
	}
	restored := impl.NewDocumentCanaryIssuer(baseCanaryConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore error = %v, want nil", err)
	}
	oldResult, err := restored.Verify(revoked.Canary)
	if err != nil || oldResult.Status != impl.StatusRevoked {
		t.Fatalf("restored old canary = %+v/%v, want revoked", oldResult, err)
	}
	activeResult, err := restored.Verify(active.Canary)
	if err != nil || activeResult.Status != impl.StatusHit {
		t.Fatalf("restored active canary = %+v/%v, want hit", activeResult, err)
	}
	next := mustIssue(t, restored, "doc-a", "alice")
	if next.Canary == active.Canary {
		t.Fatal("restored issuer reused a previous canary")
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.Lookup(active.Canary); !ok {
		t.Fatal("malformed restore discarded the existing canaries")
	}
}

func TestConcurrentIssueProducesUniqueCanaries(t *testing.T) {
	issuer := newIssuer(t)
	mustRegisterDocument(t, issuer, "doc-a")
	const workers = 16
	var wg sync.WaitGroup
	canaries := make(chan string, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			distribution, err := issuer.Issue("doc-a", fmt.Sprintf("peer-%d", index), 0)
			canaries <- distribution.Canary
			errs <- err
		}(i)
	}
	wg.Wait()
	close(canaries)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent issue error = %v, want nil", err)
		}
	}
	seen := make(map[string]bool, workers)
	for canary := range canaries {
		if canary == "" {
			t.Fatal("concurrent issue returned an empty canary")
		}
		if seen[canary] {
			t.Fatalf("duplicate canary %q", canary)
		}
		seen[canary] = true
	}
	if len(seen) != workers {
		t.Fatalf("unique canaries = %d, want %d", len(seen), workers)
	}
	if stats := issuer.Stats(); stats.Issued != workers {
		t.Fatalf("stats = %+v, want %d issued canaries", stats, workers)
	}
}

func TestConfigAndCanaryBudget(t *testing.T) {
	bad := impl.NewDocumentCanaryIssuer(impl.CanaryConfig{CanaryBytes: 2, MaxDocuments: 1, MaxCanaries: 1})
	if err := bad.RegisterDocument("doc-a"); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("bad config error = %v, want ErrInvalidConfig", err)
	}
	cfg := baseCanaryConfig()
	cfg.MaxCanaries = 1
	issuer := impl.NewDocumentCanaryIssuer(cfg)
	if err := issuer.SetSigningKey(testSigningKey); err != nil {
		t.Fatalf("SetSigningKey failed: %v", err)
	}
	mustRegisterDocument(t, issuer, "doc-a")
	mustIssue(t, issuer, "doc-a", "alice")
	if _, err := issuer.Issue("doc-a", "bob", 0); !errors.Is(err, impl.ErrCanaryBudget) {
		t.Fatalf("second canary error = %v, want ErrCanaryBudget", err)
	}
}
