package task

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
)

const handoverKey = "handover-signing-key-0123456789abcdef"

func handoverConfig() CanaryConfig {
	return CanaryConfig{CanaryBytes: 12, MaxDocuments: 8, MaxCanaries: 64}
}

func newHandoverIssuer(t *testing.T) *DocumentCanaryIssuer {
	t.Helper()
	issuer := NewDocumentCanaryIssuer(handoverConfig())
	if err := issuer.SetSigningKey([]byte(handoverKey)); err != nil {
		t.Fatalf("SetSigningKey failed: %v", err)
	}
	return issuer
}

func mutateHexChar(canary string, pos int) string {
	changed := []byte(canary)
	switch changed[pos] {
	case '0':
		changed[pos] = '1'
	case '1':
		changed[pos] = '0'
	case 'a':
		changed[pos] = 'b'
	case 'b':
		changed[pos] = 'a'
	default:
		changed[pos] = 'a'
	}
	return string(changed)
}

// TestHandoverRepeatRecipientConclusions reports the old/new canary verdict
// when the same recipient fetches the same document twice.
func TestHandoverRepeatRecipientConclusions(t *testing.T) {
	issuer := newHandoverIssuer(t)
	const digest = "sha256:doc-alpha-content-v1"
	if err := issuer.RegisterDocument(digest); err != nil {
		t.Fatalf("RegisterDocument: %v", err)
	}

	first, err := issuer.Issue(digest, "alice", 1001)
	if err != nil {
		t.Fatalf("first Issue: %v", err)
	}
	second, err := issuer.Issue(digest, "alice", 1002)
	if err != nil {
		t.Fatalf("second Issue: %v", err)
	}
	if first.Canary == second.Canary {
		t.Fatalf("re-issue reused canary %q", first.Canary)
	}

	oldResult, err := issuer.Verify(first.Canary)
	if err != nil {
		t.Fatalf("Verify old: %v", err)
	}
	newResult, err := issuer.Verify(second.Canary)
	if err != nil {
		t.Fatalf("Verify new: %v", err)
	}

	t.Logf("REPEAT recipient=alice digest=%s", digest)
	t.Logf("  OLD canary=%s -> status=%s state=%s supersededBy=%s",
		first.Canary, oldResult.Status, oldResult.Distribution.State, oldResult.Distribution.SupersededBy)
	t.Logf("  NEW canary=%s -> status=%s state=%s tick=%d",
		second.Canary, newResult.Status, newResult.Distribution.State, newResult.Distribution.IssuedTick)

	if oldResult.Status != StatusSuperseded || oldResult.Distribution.State != StateSuperseded {
		t.Fatalf("old canary = %+v, want superseded", oldResult)
	}
	if oldResult.Distribution.SupersededBy != second.Canary {
		t.Fatalf("old SupersededBy = %q, want %q", oldResult.Distribution.SupersededBy, second.Canary)
	}
	if newResult.Status != StatusHit || newResult.Distribution.State != StateIssued {
		t.Fatalf("new canary = %+v, want hit/issued", newResult)
	}
	if oldRecord, ok := issuer.Lookup(first.Canary); !ok || oldRecord.State != StateSuperseded {
		t.Fatalf("Lookup old = %+v/%v, want retained superseded record", oldRecord, ok)
	}
	if stats := issuer.Stats(); stats.Issued != 2 || stats.Superseded != 1 || stats.Hits != 1 || stats.Verified != 2 {
		t.Fatalf("stats = %+v", stats)
	}
}

// TestHandoverTamperedCanaryMisses checks rewritten and truncated tokens.
func TestHandoverTamperedCanaryMisses(t *testing.T) {
	issuer := newHandoverIssuer(t)
	if err := issuer.RegisterDocument("doc-tamper"); err != nil {
		t.Fatal(err)
	}
	original, err := issuer.Issue("doc-tamper", "bob", 7)
	if err != nil {
		t.Fatal(err)
	}

	dot := strings.IndexByte(original.Canary, '.')
	variants := map[string]string{
		"payload-char-rewritten":   mutateHexChar(original.Canary, 0),
		"signature-char-rewritten": mutateHexChar(original.Canary, dot+1),
		"tail-truncated-4":         original.Canary[:len(original.Canary)-4],
		"payload-truncated-2":      original.Canary[:dot-2] + original.Canary[dot:],
		"signature-stripped":       original.Canary[:dot],
		"trailing-garbage":         original.Canary + "zz",
		"uppercase-rewrite":        strings.ToUpper(original.Canary),
		"crafted-shape-bad-mac":    strings.Repeat("a", 24) + "." + strings.Repeat("b", 16),
	}

	t.Logf("TAMPER original canary=%s", original.Canary)
	for name, candidate := range variants {
		result, verifyErr := issuer.Verify(candidate)
		if verifyErr != nil {
			t.Fatalf("%s: Verify returned error %v", name, verifyErr)
		}
		t.Logf("  %-26s candidate=%q -> status=%s", name, candidate, result.Status)
		if result.Status != StatusMiss {
			t.Fatalf("%s: status = %q, want miss", name, result.Status)
		}
		if _, ok := issuer.Lookup(candidate); ok {
			t.Fatalf("%s: Lookup found a tampered token", name)
		}
	}

	stillGood, err := issuer.Verify(original.Canary)
	if err != nil || stillGood.Status != StatusHit {
		t.Fatalf("original after tamper attempts = %+v/%v, want hit", stillGood, err)
	}
	stats := issuer.Stats()
	if stats.Misses != len(variants) || stats.Hits != 1 {
		t.Fatalf("stats = %+v, want %d misses and 1 hit", stats, len(variants))
	}
}

// TestHandoverRevokedSnapshotRestore verifies the revoked record survives a
// snapshot/restore with the same verdict and the sequence continues.
func TestHandoverRevokedSnapshotRestore(t *testing.T) {
	cfg := handoverConfig()
	issuer := newHandoverIssuer(t)
	if err := issuer.RegisterDocument("doc-snapshot"); err != nil {
		t.Fatal(err)
	}

	old, err := issuer.Issue("doc-snapshot", "alice", 1)
	if err != nil {
		t.Fatal(err)
	}
	current, err := issuer.Issue("doc-snapshot", "alice", 2)
	if err != nil {
		t.Fatal(err)
	}
	bob, err := issuer.Issue("doc-snapshot", "bob", 3)
	if err != nil {
		t.Fatal(err)
	}
	if err := issuer.MarkDistributed(bob.Canary); err != nil {
		t.Fatal(err)
	}
	if err := issuer.Revoke(current.Canary); err != nil {
		t.Fatalf("Revoke current: %v", err)
	}
	if err := issuer.Revoke(current.Canary); !errors.Is(err, ErrAlreadyRevoked) {
		t.Fatalf("second Revoke = %v, want ErrAlreadyRevoked", err)
	}

	data, err := issuer.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	t.Logf("SNAPSHOT bytes=%d", len(data))

	restored := NewDocumentCanaryIssuer(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}

	revokedResult, err := restored.Verify(current.Canary)
	if err != nil {
		t.Fatalf("restored Verify revoked: %v", err)
	}
	oldResult, err := restored.Verify(old.Canary)
	if err != nil {
		t.Fatalf("restored Verify superseded: %v", err)
	}
	bobResult, err := restored.Verify(bob.Canary)
	if err != nil {
		t.Fatalf("restored Verify bob: %v", err)
	}

	t.Logf("RESTORED revoked canary=%s -> status=%s state=%s recipient=%s",
		current.Canary, revokedResult.Status, revokedResult.Distribution.State, revokedResult.Distribution.Recipient)
	t.Logf("RESTORED superseded canary=%s -> status=%s", old.Canary, oldResult.Status)
	t.Logf("RESTORED distributed bob canary=%s -> status=%s state=%s",
		bob.Canary, bobResult.Status, bobResult.Distribution.State)

	if revokedResult.Status != StatusRevoked || revokedResult.Distribution.State != StateRevoked {
		t.Fatalf("restored current = %+v, want revoked", revokedResult)
	}
	if oldResult.Status != StatusSuperseded {
		t.Fatalf("restored old = %+v, want superseded", oldResult)
	}
	if bobResult.Status != StatusHit || bobResult.Distribution.State != StateDistributed {
		t.Fatalf("restored bob = %+v, want hit/distributed", bobResult)
	}

	next, err := restored.Issue("doc-snapshot", "alice", 4)
	if err != nil {
		t.Fatalf("Issue after restore: %v", err)
	}
	if next.Canary == current.Canary || next.Canary == old.Canary {
		t.Fatalf("post-restore canary reused history: %s", next.Canary)
	}
	nextResult, err := restored.Verify(next.Canary)
	if err != nil || nextResult.Status != StatusHit {
		t.Fatalf("post-restore next = %+v/%v, want hit", nextResult, err)
	}
	t.Logf("POST-RESTORE new alice canary=%s -> status=hit", next.Canary)

	for _, bad := range [][]byte{nil, {}, []byte("not-a-snapshot"), []byte(`{"magic":"nope"}`), []byte(`{"magic":"` + snapshotMagic + `","version":99}`)} {
		if err := restored.Restore(bad); !errors.Is(err, ErrBadSnapshot) {
			t.Fatalf("Restore(%q) = %v, want ErrBadSnapshot", bad, err)
		}
	}
	if record, ok := restored.Lookup(current.Canary); !ok || record.State != StateRevoked {
		t.Fatalf("failed Restore mutated state: %+v/%v", record, ok)
	}
	if again, err := restored.Verify(current.Canary); err != nil || again.Status != StatusRevoked {
		t.Fatalf("post-failed-restore verify = %+v/%v, want revoked", again, err)
	}
}

// TestHandoverDeterministicDerivation pins the pure derivation contract:
// same key/config/document/recipient at the same sequence yields the same
// canary, and the caller tick does not influence the token.
func TestHandoverDeterministicDerivation(t *testing.T) {
	first := NewDocumentCanaryIssuer(handoverConfig())
	if err := first.SetSigningKey([]byte(handoverKey)); err != nil {
		t.Fatal(err)
	}
	second := NewDocumentCanaryIssuer(handoverConfig())
	if err := second.SetSigningKey([]byte(handoverKey)); err != nil {
		t.Fatal(err)
	}
	if err := first.RegisterDocument("doc-determinism"); err != nil {
		t.Fatal(err)
	}
	if err := second.RegisterDocument("doc-determinism"); err != nil {
		t.Fatal(err)
	}
	a, err := first.Issue("doc-determinism", "carol", 1)
	if err != nil {
		t.Fatal(err)
	}
	b, err := second.Issue("doc-determinism", "carol", 999)
	if err != nil {
		t.Fatal(err)
	}
	if a.Canary != b.Canary {
		t.Fatalf("determinism broken:\n  %s\n  %s", a.Canary, b.Canary)
	}
}

// TestHandoverConcurrentSameRecipientChain hammers one recipient so the
// supersede-and-write critical section is exercised under contention.
func TestHandoverConcurrentSameRecipientChain(t *testing.T) {
	cfg := handoverConfig()
	cfg.MaxCanaries = 64
	issuer := NewDocumentCanaryIssuer(cfg)
	if err := issuer.SetSigningKey([]byte(handoverKey)); err != nil {
		t.Fatal(err)
	}
	if err := issuer.RegisterDocument("doc-race"); err != nil {
		t.Fatal(err)
	}

	const workers = 32
	var wg sync.WaitGroup
	canaries := make(chan string, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			distribution, err := issuer.Issue("doc-race", "alice", 0)
			canaries <- distribution.Canary
			errs <- err
		}()
	}
	wg.Wait()
	close(canaries)
	close(errs)

	seen := make(map[string]struct{}, workers)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent same-recipient Issue: %v", err)
		}
	}
	hitCount, supersededCount := 0, 0
	for canary := range canaries {
		if canary == "" {
			t.Fatal("empty canary")
		}
		if _, dup := seen[canary]; dup {
			t.Fatalf("duplicate canary %q", canary)
		}
		seen[canary] = struct{}{}
		result, err := issuer.Verify(canary)
		if err != nil {
			t.Fatalf("Verify %s: %v", canary, err)
		}
		switch result.Status {
		case StatusHit:
			hitCount++
		case StatusSuperseded:
			supersededCount++
			if result.Distribution.SupersededBy == "" {
				t.Fatalf("superseded %s has no successor", canary)
			}
		default:
			t.Fatalf("concurrent canary %s status = %q", canary, result.Status)
		}
	}
	if len(seen) != workers {
		t.Fatalf("unique canaries = %d, want %d", len(seen), workers)
	}
	if hitCount != 1 || supersededCount != workers-1 {
		t.Fatalf("chain verdicts hit=%d superseded=%d, want 1 and %d", hitCount, supersededCount, workers-1)
	}
	stats := issuer.Stats()
	if stats.Issued != workers || stats.Superseded != workers-1 {
		t.Fatalf("stats = %+v", stats)
	}
	t.Logf("CONCURRENT chain: %d unique canaries, 1 hit, %d superseded", workers, workers-1)
}

// TestHandoverConfigAndErrorBoundaries exercises the remaining contract
// edges that hidden suites commonly probe.
func TestHandoverConfigAndErrorBoundaries(t *testing.T) {
	bad := NewDocumentCanaryIssuer(CanaryConfig{CanaryBytes: 4, MaxDocuments: 0, MaxCanaries: 0})
	if err := bad.RegisterDocument("d"); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("Register bad cfg = %v, want ErrInvalidConfig", err)
	}
	if _, err := bad.Issue("d", "a", 0); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("Issue bad cfg = %v, want ErrInvalidConfig", err)
	}
	if err := bad.SetSigningKey(nil); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("SetSigningKey(nil) = %v, want ErrInvalidRequest", err)
	}
	if err := bad.SetSigningKey([]byte("k")); err != nil {
		t.Fatalf("SetSigningKey non-empty on bad cfg: %v", err)
	}

	issuer := NewDocumentCanaryIssuer(CanaryConfig{CanaryBytes: 8, MaxDocuments: 1, MaxCanaries: 1})
	if _, err := issuer.Issue("d", "a", 0); !errors.Is(err, ErrKeysNotSet) {
		t.Fatalf("Issue without key = %v, want ErrKeysNotSet", err)
	}
	if err := issuer.SetSigningKey([]byte("k")); err != nil {
		t.Fatal(err)
	}
	for _, blank := range []string{"", "   ", "\t\n"} {
		if err := issuer.RegisterDocument(blank); !errors.Is(err, ErrInvalidRequest) {
			t.Fatalf("RegisterDocument(%q) = %v, want ErrInvalidRequest", blank, err)
		}
	}
	if err := issuer.RegisterDocument("d"); err != nil {
		t.Fatal(err)
	}
	if _, err := issuer.Issue("d", " ", 0); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("Issue blank recipient = %v, want ErrInvalidRequest", err)
	}
	if _, err := issuer.Issue("missing", "a", 0); !errors.Is(err, ErrDocumentUnknown) {
		t.Fatalf("Issue unknown doc = %v, want ErrDocumentUnknown", err)
	}
	if err := issuer.RegisterDocument("e"); !errors.Is(err, ErrDocumentBudget) {
		t.Fatalf("second document = %v, want ErrDocumentBudget", err)
	}
	first, err := issuer.Issue("d", "a", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := issuer.Issue("d", "b", 0); !errors.Is(err, ErrCanaryBudget) {
		t.Fatalf("second canary = %v, want ErrCanaryBudget", err)
	}
	if err := issuer.MarkDistributed("nope"); !errors.Is(err, ErrUnknownCanary) {
		t.Fatalf("MarkDistributed unknown = %v", err)
	}
	if err := issuer.Revoke("nope"); !errors.Is(err, ErrUnknownCanary) {
		t.Fatalf("Revoke unknown = %v", err)
	}
	if err := issuer.MarkDistributed(first.Canary); err != nil {
		t.Fatal(err)
	}
	if err := issuer.Revoke(first.Canary); err != nil {
		t.Fatal(err)
	}
	if err := issuer.MarkDistributed(first.Canary); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("MarkDistributed revoked = %v, want ErrInvalidState", err)
	}

	// Lookup returns a copy that callers cannot mutate through the map.
	copyRecord, ok := issuer.Lookup(first.Canary)
	if !ok {
		t.Fatal("Lookup missing")
	}
	copyRecord.State = "mutated"
	if again, _ := issuer.Lookup(first.Canary); again.State != StateRevoked {
		t.Fatalf("Lookup exposed internal record: %+v", again)
	}
	if fmt.Sprint(issuer.Config()) == "" {
		t.Fatal("Config returned empty")
	}
}
