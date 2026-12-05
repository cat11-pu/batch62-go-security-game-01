package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch62-go-safety-net-01"
)

var hstsNow = time.Date(2026, 10, 6, 9, 15, 0, 0, time.UTC)

func newHstsStore(maxHosts int, allowPreload bool) *impl.HstsPolicyStore {
	s := impl.NewHstsPolicyStore(impl.HstsConfig{MaxHosts: maxHosts, AllowPreload: allowPreload})
	s.SetNow(hstsNow)
	return s
}

func mustHstsApply(t *testing.T, s *impl.HstsPolicyStore, host string, maxAge int64, include bool) impl.HstsPolicy {
	t.Helper()
	policy, err := s.Apply(host, maxAge, include)
	if err != nil {
		t.Fatalf("Apply(%q, %d, %v) failed: %v", host, maxAge, include, err)
	}
	return policy
}

func TestApplyValidatesHostAndMaxAge(t *testing.T) {
	s := newHstsStore(4, false)
	badHosts := []string{"", "   ", "https://example.com", "example.com/path", "example.com?x=1", "example.com#frag"}
	for _, host := range badHosts {
		if _, err := s.Apply(host, 10, false); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("Apply(%q, 10) error = %v, want ErrInvalidRequest", host, err)
		}
	}
	if _, err := s.Apply("example.com", -1, false); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative max-age error = %v, want ErrInvalidRequest", err)
	}
	if stats := s.Stats(); stats.Hosts != 0 {
		t.Fatalf("stats after invalid applies = %+v, want no hosts", stats)
	}
}

func TestApplyCreatesPolicy(t *testing.T) {
	s := newHstsStore(4, false)
	policy := mustHstsApply(t, s, "example.com", 3600, false)
	if policy.Host != "example.com" || policy.MaxAge != 3600 || policy.IncludeSubDomains || policy.Preload {
		t.Fatalf("created policy = %+v, want plain 3600 second policy", policy)
	}
	if policy.Generation != 1 {
		t.Fatalf("generation = %d, want 1", policy.Generation)
	}
	if !policy.StoredAt.Equal(hstsNow) {
		t.Fatalf("stored at = %v, want %v", policy.StoredAt, hstsNow)
	}
	if !policy.ExpiresAt.Equal(hstsNow.Add(3600 * time.Second)) {
		t.Fatalf("expires at = %v, want %v", policy.ExpiresAt, hstsNow.Add(3600*time.Second))
	}
	looked, ok := s.Lookup("example.com")
	if !ok || looked.MaxAge != 3600 || looked.Generation != 1 {
		t.Fatalf("Lookup = %+v/%v, want the created policy", looked, ok)
	}
	if stats := s.Stats(); stats.Hosts != 1 || stats.Preloaded != 0 {
		t.Fatalf("stats = %+v, want one plain host", stats)
	}
}

func TestApplyEqualValuesIsIdempotent(t *testing.T) {
	s := newHstsStore(4, false)
	first := mustHstsApply(t, s, "example.com", 3600, false)
	s.SetNow(hstsNow.Add(45 * time.Minute))
	second := mustHstsApply(t, s, "example.com", 3600, false)
	if second.Generation != first.Generation {
		t.Fatalf("generation = %d, want %d", second.Generation, first.Generation)
	}
	if !second.StoredAt.Equal(first.StoredAt) || !second.ExpiresAt.Equal(first.ExpiresAt) {
		t.Fatalf("repeat apply changed lifetime: %+v vs %+v", second, first)
	}
	if stats := s.Stats(); stats.Hosts != 1 || stats.NarrowingRejected != 0 {
		t.Fatalf("stats after repeat apply = %+v, want one host and no rejection", stats)
	}
}

func TestApplyRejectsMaxAgeDecrease(t *testing.T) {
	s := newHstsStore(4, false)
	first := mustHstsApply(t, s, "example.com", 7200, true)
	s.SetNow(hstsNow.Add(10 * time.Minute))
	if _, err := s.Apply("example.com", 60, false); !errors.Is(err, impl.ErrNarrowing) {
		t.Fatalf("shorter max-age error = %v, want ErrNarrowing", err)
	}
	looked, ok := s.Lookup("example.com")
	if !ok || looked.MaxAge != 7200 || !looked.IncludeSubDomains || looked.Generation != first.Generation {
		t.Fatalf("policy after rejected narrowing = %+v/%v, want unchanged %+v", looked, ok, first)
	}
	if stats := s.Stats(); stats.NarrowingRejected != 1 || stats.Hosts != 1 {
		t.Fatalf("stats after narrowing = %+v, want one host and one rejection", stats)
	}
}

func TestApplyRejectsSubdomainNarrowing(t *testing.T) {
	s := newHstsStore(4, false)
	first := mustHstsApply(t, s, "example.com", 3600, true)
	if _, err := s.Apply("example.com", 7200, false); !errors.Is(err, impl.ErrNarrowing) {
		t.Fatalf("subdomain narrowing error = %v, want ErrNarrowing", err)
	}
	looked, ok := s.Lookup("example.com")
	if !ok || !looked.IncludeSubDomains || looked.MaxAge != 3600 || looked.Generation != first.Generation {
		t.Fatalf("policy after subdomain narrowing = %+v/%v, want unchanged", looked, ok)
	}
}

func TestApplyExtendsMaxAgeAndSubdomains(t *testing.T) {
	s := newHstsStore(4, false)
	first := mustHstsApply(t, s, "example.com", 3600, false)
	later := hstsNow.Add(30 * time.Minute)
	s.SetNow(later)
	second := mustHstsApply(t, s, "example.com", 7200, true)
	if second.MaxAge != 7200 || !second.IncludeSubDomains {
		t.Fatalf("extended policy = %+v, want 7200 seconds with subdomains", second)
	}
	if second.Generation != first.Generation+1 {
		t.Fatalf("generation = %d, want %d", second.Generation, first.Generation+1)
	}
	if !second.StoredAt.Equal(later) || !second.ExpiresAt.Equal(later.Add(7200*time.Second)) {
		t.Fatalf("extended lifetime = %v/%v, want %v/%v", second.StoredAt, second.ExpiresAt, later, later.Add(7200*time.Second))
	}
}

func TestClearRemovesEntryAndFreesBudget(t *testing.T) {
	s := newHstsStore(1, false)
	mustHstsApply(t, s, "a.example", 3600, false)
	if err := s.Clear("a.example"); err != nil {
		t.Fatalf("Clear failed: %v", err)
	}
	if _, ok := s.Lookup("a.example"); ok {
		t.Fatal("cleared host is still visible")
	}
	stats := s.Stats()
	if stats.Hosts != 0 || stats.Cleared != 1 {
		t.Fatalf("stats after clear = %+v, want no hosts and one clear", stats)
	}
	if err := s.Clear("a.example"); !errors.Is(err, impl.ErrHostNotFound) {
		t.Fatalf("second clear error = %v, want ErrHostNotFound", err)
	}
	if _, err := s.Apply("b.example", 3600, false); err != nil {
		t.Fatalf("apply after clear failed: %v", err)
	}
}

func TestPreloadRequiresAuthority(t *testing.T) {
	s := newHstsStore(4, false)
	mustHstsApply(t, s, "example.com", 3600, false)
	if err := s.MarkPreload("example.com"); !errors.Is(err, impl.ErrPreloadForbidden) {
		t.Fatalf("preload without authority error = %v, want ErrPreloadForbidden", err)
	}
	if policy, ok := s.Lookup("example.com"); !ok || policy.Preload {
		t.Fatalf("policy after forbidden preload = %+v/%v, want plain policy", policy, ok)
	}
	if err := s.MarkPreload("missing.example"); !errors.Is(err, impl.ErrPreloadForbidden) {
		t.Fatalf("preload of missing host error = %v, want ErrPreloadForbidden", err)
	}
}

func TestPreloadedPolicyIsProtected(t *testing.T) {
	s := newHstsStore(4, true)
	mustHstsApply(t, s, "example.com", 10, false)
	if err := s.MarkPreload("example.com"); err != nil {
		t.Fatalf("MarkPreload failed: %v", err)
	}
	policy, ok := s.Lookup("example.com")
	if !ok || !policy.Preload {
		t.Fatalf("preloaded policy = %+v/%v, want preload marker", policy, ok)
	}
	s.SetNow(hstsNow.Add(20 * time.Second))
	if _, ok := s.Lookup("example.com"); !ok {
		t.Fatal("preloaded policy expired")
	}
	if err := s.Clear("example.com"); !errors.Is(err, impl.ErrPreloadProtected) {
		t.Fatalf("clear preloaded host error = %v, want ErrPreloadProtected", err)
	}
	if _, ok := s.Lookup("example.com"); !ok {
		t.Fatal("preloaded policy disappeared after rejected clear")
	}
	if stats := s.Stats(); stats.Preloaded != 1 || stats.Cleared != 0 {
		t.Fatalf("stats = %+v, want one preloaded host and no clear", stats)
	}
}

func TestLookupHidesExpiredAndSweepFreesBudget(t *testing.T) {
	s := newHstsStore(1, false)
	mustHstsApply(t, s, "old.example", 10, false)
	s.SetNow(hstsNow.Add(11 * time.Second))
	if _, ok := s.Lookup("old.example"); ok {
		t.Fatal("expired policy is still visible")
	}
	if _, err := s.Apply("new.example", 10, false); !errors.Is(err, impl.ErrHostBudget) {
		t.Fatalf("apply while expired entry is stored error = %v, want ErrHostBudget", err)
	}
	if removed := s.Sweep(); removed != 1 {
		t.Fatalf("Sweep = %d, want 1", removed)
	}
	stats := s.Stats()
	if stats.Hosts != 0 || stats.Expired != 1 {
		t.Fatalf("stats after sweep = %+v, want no hosts and one expiry", stats)
	}
	if _, err := s.Apply("new.example", 10, false); err != nil {
		t.Fatalf("apply after sweep failed: %v", err)
	}
}

func TestEffectiveFallsBackToIncludingParent(t *testing.T) {
	s := newHstsStore(4, false)
	mustHstsApply(t, s, "example.com", 3600, true)
	effective, ok := s.Effective("www.example.com")
	if !ok || effective.Host != "example.com" || effective.MaxAge != 3600 {
		t.Fatalf("Effective = %+v/%v, want parent example.com", effective, ok)
	}
	mustHstsApply(t, s, "other.com", 3600, false)
	if _, ok := s.Effective("www.other.com"); ok {
		t.Fatal("parent without subdomain inclusion governed the child")
	}
	exact, ok := s.Effective("example.com")
	if !ok || exact.Host != "example.com" {
		t.Fatalf("Effective exact host = %+v/%v, want example.com", exact, ok)
	}
}

func TestHostBudgetCapsNewEntries(t *testing.T) {
	s := newHstsStore(2, false)
	mustHstsApply(t, s, "b.example", 3600, false)
	mustHstsApply(t, s, "a.example", 3600, false)
	if _, err := s.Apply("c.example", 3600, false); !errors.Is(err, impl.ErrHostBudget) {
		t.Fatalf("third host error = %v, want ErrHostBudget", err)
	}
	if _, ok := s.Lookup("c.example"); ok {
		t.Fatal("budget rejection still stored the host")
	}
	list := s.List()
	if len(list) != 2 || list[0].Host != "a.example" || list[1].Host != "b.example" {
		t.Fatalf("List = %+v, want two policies ordered by host", list)
	}
	if stats := s.Stats(); stats.Hosts != 2 {
		t.Fatalf("stats = %+v, want two hosts", stats)
	}
}

func TestConcurrentApplyKeepsHighestMaxAge(t *testing.T) {
	s := newHstsStore(4, false)
	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, err := s.Apply("example.com", int64(n+1)*100, false)
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil && !errors.Is(err, impl.ErrNarrowing) {
			t.Fatalf("concurrent apply error = %v, want nil or ErrNarrowing", err)
		}
	}
	policy, ok := s.Lookup("example.com")
	if !ok || policy.MaxAge != 3200 {
		t.Fatalf("final policy = %+v/%v, want max-age 3200", policy, ok)
	}
	if stats := s.Stats(); stats.Hosts != 1 {
		t.Fatalf("stats = %+v, want one host", stats)
	}
}

func TestSnapshotRestorePreservesPolicies(t *testing.T) {
	s := newHstsStore(4, true)
	mustHstsApply(t, s, "a.example", 100, false)
	mustHstsApply(t, s, "b.example", 100, false)
	if err := s.MarkPreload("a.example"); err != nil {
		t.Fatalf("MarkPreload failed: %v", err)
	}
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newHstsStore(4, true)
	restored.SetNow(hstsNow.Add(50 * time.Second))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != s.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), s.Config())
	}
	if restored.Stats() != s.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), s.Stats())
	}
	policy, ok := restored.Lookup("a.example")
	if !ok || !policy.Preload || policy.MaxAge != 100 {
		t.Fatalf("restored preloaded policy = %+v/%v, want 100 second preload", policy, ok)
	}
	if list := restored.List(); len(list) != 2 || list[0].Host != "a.example" {
		t.Fatalf("restored List = %+v, want two ordered policies", list)
	}
	restored.SetNow(hstsNow.Add(200 * time.Second))
	if _, ok := restored.Lookup("a.example"); !ok {
		t.Fatal("preloaded policy expired after restore")
	}
	if _, ok := restored.Lookup("b.example"); ok {
		t.Fatal("ordinary policy lost its expiry after restore")
	}
	if err := restored.Clear("a.example"); !errors.Is(err, impl.ErrPreloadProtected) {
		t.Fatalf("restored preload clear error = %v, want ErrPreloadProtected", err)
	}
}

func TestRestoreRejectsMalformed(t *testing.T) {
	s := newHstsStore(4, false)
	mustHstsApply(t, s, "example.com", 3600, true)
	before := s.Stats()
	if err := s.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := s.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	policy, ok := s.Lookup("example.com")
	if !ok || policy.MaxAge != 3600 || !policy.IncludeSubDomains {
		t.Fatalf("policy after bad restore = %+v/%v, want unchanged", policy, ok)
	}
	if after := s.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
}
