package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-auth-03"
)

func newIdentifierRegistry(maxBytes int) *impl.IdentifierCanonicalRegistry {
	return impl.NewIdentifierCanonicalRegistry(impl.CanonicalConfig{MaxIdentifierBytes: maxBytes})
}

func TestNormalizeFoldsCompatibilityAndCase(t *testing.T) {
	got, err := impl.Normalize("　ＵＳＥＲ＠ＥＸＡＭＰＬＥ．ＣＯＭ　")
	if err != nil {
		t.Fatalf("Normalize full-width failed: %v", err)
	}
	if got != "user@example.com" {
		t.Fatalf("full-width normalization = %q, want user@example.com", got)
	}
	got, err = impl.Normalize("us\u200ber@example\u3002com")
	if err != nil {
		t.Fatalf("Normalize zero-width failed: %v", err)
	}
	if got != "user@example.com" {
		t.Fatalf("zero-width normalization = %q, want user@example.com", got)
	}
	got, err = impl.Normalize("User@Example.COM")
	if err != nil {
		t.Fatalf("Normalize case failed: %v", err)
	}
	if got != "user@example.com" {
		t.Fatalf("case normalization = %q, want user@example.com", got)
	}
}

func TestNormalizeRejectsBlankAndInternalWhitespace(t *testing.T) {
	for _, raw := range []string{"", "   ", "\u3000", "user name@example.com", "user\x00@example.com"} {
		if _, err := impl.Normalize(raw); !errors.Is(err, impl.ErrInvalidIdentifier) {
			t.Fatalf("Normalize(%q) error = %v, want ErrInvalidIdentifier", raw, err)
		}
	}
}

func TestRegisterCreatesReservedRecord(t *testing.T) {
	r := newIdentifierRegistry(64)
	rec, err := r.Register("tenant-a", "User@Example.com", "principal-a")
	if err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	if rec.Status != "reserved" || rec.Canonical != "user@example.com" || rec.Holder != "principal-a" || rec.Tenant != "tenant-a" {
		t.Fatalf("record = %+v, want a reserved tenant-a record held by principal-a", rec)
	}
	if rec.Revision != 1 || len(rec.RawForms) != 1 || rec.RawForms[0] != "User@Example.com" {
		t.Fatalf("record = %+v, want revision 1 with the original raw form", rec)
	}
	looked, ok := r.Lookup("tenant-a", "user@example.com")
	if !ok || looked.Canonical != rec.Canonical || looked.Status != "reserved" {
		t.Fatalf("Lookup = %+v/%v, want the reserved record", looked, ok)
	}
	if stats := r.Stats(); stats.Tenants != 1 || stats.Records != 1 || stats.Reserved != 1 {
		t.Fatalf("stats = %+v, want one tenant, one reserved record", stats)
	}
}

func TestRegisterIsIdempotentForSamePrincipal(t *testing.T) {
	r := newIdentifierRegistry(64)
	first, err := r.Register("tenant-a", "User@Example.com", "principal-a")
	if err != nil {
		t.Fatalf("first Register failed: %v", err)
	}
	second, err := r.Register("tenant-a", "User@Example.com", "principal-a")
	if err != nil {
		t.Fatalf("second Register failed: %v", err)
	}
	if second.Canonical != first.Canonical || second.Revision != first.Revision || len(second.RawForms) != 1 {
		t.Fatalf("second record = %+v, want the unchanged first record", second)
	}
	if stats := r.Stats(); stats.Records != 1 || stats.Reserved != 1 {
		t.Fatalf("stats = %+v, want one record", stats)
	}
}

func TestRegisterMergesRawFormsForSamePrincipal(t *testing.T) {
	r := newIdentifierRegistry(64)
	first, err := r.Register("tenant-a", "User@Example.com", "principal-a")
	if err != nil {
		t.Fatalf("first Register failed: %v", err)
	}
	second, err := r.Register("tenant-a", "ｕｓｅｒ＠ｅｘａｍｐｌｅ．ｃｏｍ", "principal-a")
	if err != nil {
		t.Fatalf("second Register failed: %v", err)
	}
	if second.Canonical != first.Canonical || second.Revision != 2 || len(second.RawForms) != 2 {
		t.Fatalf("merged record = %+v, want one canonical form with two raw forms", second)
	}
	claimants := r.Claimants("tenant-a", first.Canonical)
	if len(claimants) != 1 || claimants[0] != "principal-a" {
		t.Fatalf("claimants = %v, want principal-a only", claimants)
	}
}

func TestRegisterCollisionMarksDisputed(t *testing.T) {
	r := newIdentifierRegistry(64)
	first, err := r.Register("tenant-a", "User@Example.com", "principal-a")
	if err != nil {
		t.Fatalf("first Register failed: %v", err)
	}
	second, err := r.Register("tenant-a", "USER@example.com", "principal-b")
	if !errors.Is(err, impl.ErrIdentifierCollision) {
		t.Fatalf("collision error = %v, want ErrIdentifierCollision", err)
	}
	if second.Status != "disputed" || second.Holder != "principal-a" {
		t.Fatalf("collision record = %+v, want a disputed record still held by principal-a", second)
	}
	claimants := r.Claimants("tenant-a", first.Canonical)
	if len(claimants) != 2 || claimants[0] != "principal-a" || claimants[1] != "principal-b" {
		t.Fatalf("claimants = %v, want principal-a then principal-b", claimants)
	}
	if stats := r.Stats(); stats.Records != 1 || stats.Reserved != 1 {
		t.Fatalf("stats = %+v, want one reserved record", stats)
	}
}

func TestConfirmPromotesReservedRecord(t *testing.T) {
	r := newIdentifierRegistry(64)
	rec, err := r.Register("tenant-a", "User@Example.com", "principal-a")
	if err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	confirmed, err := r.Confirm("tenant-a", rec.Canonical, "principal-a")
	if err != nil {
		t.Fatalf("Confirm failed: %v", err)
	}
	if confirmed.Status != "confirmed" || confirmed.Holder != "principal-a" || confirmed.Revision != 2 {
		t.Fatalf("confirmed record = %+v, want confirmed principal-a at revision 2", confirmed)
	}
	resolved, err := r.Resolve("tenant-a", "USER@EXAMPLE.COM")
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if resolved.Canonical != rec.Canonical || resolved.Holder != "principal-a" {
		t.Fatalf("resolved record = %+v, want %+v", resolved, rec.Canonical)
	}
	if stats := r.Stats(); stats.Confirmed != 1 || stats.Reserved != 0 {
		t.Fatalf("stats = %+v, want one confirmed record", stats)
	}
}

func TestConfirmedRecordCannotBeTaken(t *testing.T) {
	r := newIdentifierRegistry(64)
	rec, err := r.Register("tenant-a", "User@Example.com", "principal-a")
	if err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	if _, err := r.Confirm("tenant-a", rec.Canonical, "principal-a"); err != nil {
		t.Fatalf("Confirm failed: %v", err)
	}
	if _, err := r.Register("tenant-a", "user@example.com", "principal-b"); !errors.Is(err, impl.ErrIdentifierTaken) {
		t.Fatalf("takeover error = %v, want ErrIdentifierTaken", err)
	}
	resolved, err := r.Resolve("tenant-a", "User@Example.com")
	if err != nil || resolved.Holder != "principal-a" {
		t.Fatalf("resolved after takeover = %+v/%v, want principal-a", resolved, err)
	}
}

func TestConfirmRejectsNonClaimant(t *testing.T) {
	r := newIdentifierRegistry(64)
	rec, err := r.Register("tenant-a", "User@Example.com", "principal-a")
	if err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	if _, err := r.Confirm("tenant-a", rec.Canonical, "principal-b"); !errors.Is(err, impl.ErrNotClaimant) {
		t.Fatalf("non-claimant confirm error = %v, want ErrNotClaimant", err)
	}
	if _, err := r.Register("tenant-a", "user@example.com", "principal-b"); !errors.Is(err, impl.ErrIdentifierCollision) {
		t.Fatalf("collision error = %v, want ErrIdentifierCollision", err)
	}
	if _, err := r.Confirm("tenant-a", rec.Canonical, "principal-a"); err != nil {
		t.Fatalf("claimant confirm failed: %v", err)
	}
	if _, err := r.Confirm("tenant-a", rec.Canonical, "principal-b"); !errors.Is(err, impl.ErrIdentifierTaken) {
		t.Fatalf("loser confirm error = %v, want ErrIdentifierTaken", err)
	}
}

func TestRejectBlocksResolution(t *testing.T) {
	r := newIdentifierRegistry(64)
	rec, err := r.Register("tenant-a", "User@Example.com", "principal-a")
	if err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	rejected, err := r.Reject("tenant-a", rec.Canonical)
	if err != nil {
		t.Fatalf("Reject failed: %v", err)
	}
	if rejected.Status != "rejected" || rejected.Revision != 2 || len(rejected.RawForms) != 1 {
		t.Fatalf("rejected record = %+v, want rejected at revision 2", rejected)
	}
	if _, err := r.Resolve("tenant-a", "User@Example.com"); !errors.Is(err, impl.ErrIdentifierRejected) {
		t.Fatalf("resolve rejected error = %v, want ErrIdentifierRejected", err)
	}
	if _, err := r.Confirm("tenant-a", rec.Canonical, "principal-a"); !errors.Is(err, impl.ErrIdentifierRejected) {
		t.Fatalf("confirm rejected error = %v, want ErrIdentifierRejected", err)
	}
	if _, err := r.Register("tenant-a", "User@Example.com", "principal-a"); !errors.Is(err, impl.ErrIdentifierRejected) {
		t.Fatalf("register rejected error = %v, want ErrIdentifierRejected", err)
	}
}

func TestResolveOnlyReturnsConfirmed(t *testing.T) {
	r := newIdentifierRegistry(64)
	if _, err := r.Resolve("tenant-a", "ghost@example.com"); !errors.Is(err, impl.ErrIdentifierUnknown) {
		t.Fatalf("unknown resolve error = %v, want ErrIdentifierUnknown", err)
	}
	rec, err := r.Register("tenant-a", "User@Example.com", "principal-a")
	if err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	if _, err := r.Resolve("tenant-a", "User@Example.com"); !errors.Is(err, impl.ErrIdentifierReserved) {
		t.Fatalf("reserved resolve error = %v, want ErrIdentifierReserved", err)
	}
	if _, err := r.Confirm("tenant-a", rec.Canonical, "principal-a"); err != nil {
		t.Fatalf("Confirm failed: %v", err)
	}
	if _, err := r.Resolve("tenant-a", "User@Example.com"); err != nil {
		t.Fatalf("confirmed resolve failed: %v", err)
	}
}

func TestIdentifierLengthLimitAfterNormalization(t *testing.T) {
	r := newIdentifierRegistry(8)
	if _, err := r.Register("tenant-a", "abcdefghij", "principal-a"); !errors.Is(err, impl.ErrIdentifierTooLong) {
		t.Fatalf("overlong register error = %v, want ErrIdentifierTooLong", err)
	}
	if stats := r.Stats(); stats.Records != 0 {
		t.Fatalf("records after overlong register = %d, want 0", stats.Records)
	}
	if _, err := r.Register("tenant-a", "abcdefgh", "principal-a"); err != nil {
		t.Fatalf("register at the limit failed: %v", err)
	}
}

func TestConcurrentRegistrationCollision(t *testing.T) {
	r := newIdentifierRegistry(64)
	const workers = 16
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		principal := fmt.Sprintf("principal-%d", i)
		wg.Add(1)
		go func(p string) {
			defer wg.Done()
			_, err := r.Register("tenant-a", "Shared@Example.com", p)
			results <- err
		}(principal)
	}
	wg.Wait()
	close(results)

	successes := 0
	collisions := 0
	for err := range results {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, impl.ErrIdentifierCollision):
			collisions++
		default:
			t.Fatalf("concurrent register error = %v, want nil or ErrIdentifierCollision", err)
		}
	}
	if successes != 1 || collisions != workers-1 {
		t.Fatalf("successes/collisions = %d/%d, want 1/%d", successes, collisions, workers-1)
	}
	if claimants := r.Claimants("tenant-a", "shared@example.com"); len(claimants) != workers {
		t.Fatalf("claimants = %d, want %d", len(claimants), workers)
	}
	if stats := r.Stats(); stats.Records != 1 || stats.Reserved != 1 {
		t.Fatalf("stats = %+v, want one reserved record", stats)
	}
}

func TestSnapshotRestorePreservesRecords(t *testing.T) {
	r := newIdentifierRegistry(64)
	confirmed, err := r.Register("tenant-a", "Owner@Example.com", "principal-owner")
	if err != nil {
		t.Fatalf("owner Register failed: %v", err)
	}
	if _, err := r.Confirm("tenant-a", confirmed.Canonical, "principal-owner"); err != nil {
		t.Fatalf("owner Confirm failed: %v", err)
	}
	reserved, err := r.Register("tenant-a", "Pending@Example.com", "principal-pending")
	if err != nil {
		t.Fatalf("pending Register failed: %v", err)
	}
	rejected, err := r.Register("tenant-a", "Blocked@Example.com", "principal-blocked")
	if err != nil {
		t.Fatalf("blocked Register failed: %v", err)
	}
	if _, err := r.Reject("tenant-a", rejected.Canonical); err != nil {
		t.Fatalf("Reject failed: %v", err)
	}

	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewIdentifierCanonicalRegistry(impl.CanonicalConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != r.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), r.Config())
	}
	got, ok := restored.Lookup("tenant-a", "OWNER@example.com")
	if !ok || got.Status != "confirmed" || got.Holder != "principal-owner" {
		t.Fatalf("restored owner = %+v/%v, want confirmed principal-owner", got, ok)
	}
	if _, err := restored.Register("tenant-a", "owner@example.com", "principal-other"); !errors.Is(err, impl.ErrIdentifierTaken) {
		t.Fatalf("takeover after restore error = %v, want ErrIdentifierTaken", err)
	}
	if _, err := restored.Resolve("tenant-a", "Pending@Example.com"); !errors.Is(err, impl.ErrIdentifierReserved) {
		t.Fatalf("pending after restore error = %v, want ErrIdentifierReserved", err)
	}
	if _, err := restored.Resolve("tenant-a", "Blocked@Example.com"); !errors.Is(err, impl.ErrIdentifierRejected) {
		t.Fatalf("blocked after restore error = %v, want ErrIdentifierRejected", err)
	}
	if _, err := restored.Confirm("tenant-a", reserved.Canonical, "principal-pending"); err != nil {
		t.Fatalf("confirm after restore failed: %v", err)
	}
	added, err := restored.Register("tenant-a", "New@Example.com", "principal-new")
	if err != nil {
		t.Fatalf("register after restore failed: %v", err)
	}
	if added.Revision != 1 || added.Status != "reserved" {
		t.Fatalf("new record after restore = %+v, want a fresh reserved record", added)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	r := newIdentifierRegistry(64)
	rec, err := r.Register("tenant-a", "Owner@Example.com", "principal-owner")
	if err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	if _, err := r.Confirm("tenant-a", rec.Canonical, "principal-owner"); err != nil {
		t.Fatalf("Confirm failed: %v", err)
	}
	if err := r.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	if err := r.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil Restore error = %v, want ErrBadSnapshot", err)
	}
	resolved, err := r.Resolve("tenant-a", "owner@example.com")
	if err != nil || resolved.Holder != "principal-owner" {
		t.Fatalf("resolve after bad restore = %+v/%v, want principal-owner", resolved, err)
	}
}
