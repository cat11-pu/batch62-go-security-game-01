package task

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-other-01"
)

func digestOf(password string) string {
	sum := sha256.Sum256([]byte(password))
	return hex.EncodeToString(sum[:])
}

func baseScreenerConfig() impl.ScreenerConfig {
	return impl.ScreenerConfig{
		PrefixBytes:      2,
		DailyQueryBudget: 10,
		MaxResults:       3,
		Fallback:         impl.FallbackDeny,
	}
}

func newScreener() *impl.BreachPasswordScreener {
	return impl.NewBreachPasswordScreener(baseScreenerConfig())
}

func mustLoadCorpus(t *testing.T, s *impl.BreachPasswordScreener, version int, entries ...string) {
	t.Helper()
	if err := s.Load(impl.CorpusChunk{Version: version, Entries: entries}); err != nil {
		t.Fatalf("Load(version %d) failed: %v", version, err)
	}
}

func TestLoadValidatesChunk(t *testing.T) {
	s := newScreener()
	if err := s.Load(impl.CorpusChunk{Version: 0, Entries: []string{digestOf("x")}}); !errors.Is(err, impl.ErrInvalidChunk) {
		t.Fatalf("zero version error = %v, want ErrInvalidChunk", err)
	}
	if err := s.Load(impl.CorpusChunk{Version: 1, Entries: []string{"not-a-digest"}}); !errors.Is(err, impl.ErrInvalidEntry) {
		t.Fatalf("bad entry error = %v, want ErrInvalidEntry", err)
	}
	if err := s.Load(impl.CorpusChunk{Version: 1}); !errors.Is(err, impl.ErrInvalidChunk) {
		t.Fatalf("empty chunk error = %v, want ErrInvalidChunk", err)
	}
}

func TestLoadAdvancesWatermarkOnly(t *testing.T) {
	s := newScreener()
	mustLoadCorpus(t, s, 2, digestOf("alpha"))
	if err := s.Load(impl.CorpusChunk{Version: 1, Entries: []string{digestOf("beta")}}); !errors.Is(err, impl.ErrStaleVersion) {
		t.Fatalf("rollback load error = %v, want ErrStaleVersion", err)
	}
	if got := s.Watermark(); got != 2 {
		t.Fatalf("watermark = %d, want 2", got)
	}
	if stats := s.Stats(); stats.Entries != 1 {
		t.Fatalf("stats = %+v, want one entry", stats)
	}
}

func TestLoadIsAtomic(t *testing.T) {
	s := newScreener()
	mustLoadCorpus(t, s, 1, digestOf("alpha"))
	bad := impl.CorpusChunk{Version: 2, Entries: []string{digestOf("beta"), "zz-not-hex"}}
	if err := s.Load(bad); !errors.Is(err, impl.ErrInvalidEntry) {
		t.Fatalf("bad chunk error = %v, want ErrInvalidEntry", err)
	}
	if got := s.Watermark(); got != 1 {
		t.Fatalf("watermark after bad chunk = %d, want 1", got)
	}
	alpha, err := s.Screen("alpha", 1)
	if err != nil || !alpha.Hit {
		t.Fatalf("original entry screening = %+v/%v, want a hit", alpha, err)
	}
	beta, err := s.Screen("beta", 1)
	if err != nil {
		t.Fatalf("beta screening error = %v, want nil", err)
	}
	if beta.Hit {
		t.Fatal("bad chunk loaded its first entry despite the invalid second entry")
	}
}

func TestScreenRequiresCorpus(t *testing.T) {
	s := newScreener()
	if _, err := s.Screen("anything", 1); !errors.Is(err, impl.ErrNotReady) {
		t.Fatalf("screening before load error = %v, want ErrNotReady", err)
	}
	if _, err := s.Probe("abcd", 1); !errors.Is(err, impl.ErrNotReady) {
		t.Fatalf("probe before load error = %v, want ErrNotReady", err)
	}
}

func TestScreenHitAndMiss(t *testing.T) {
	s := newScreener()
	mustLoadCorpus(t, s, 1, digestOf("correct horse"))
	hit, err := s.Screen("correct horse", 1)
	if err != nil {
		t.Fatalf("hit screening error = %v, want nil", err)
	}
	if !hit.Hit || hit.Status != impl.StatusHit {
		t.Fatalf("hit result = %+v, want a hit", hit)
	}
	miss, err := s.Screen("wrong candidate", 1)
	if err != nil {
		t.Fatalf("miss screening error = %v, want nil", err)
	}
	if miss.Hit || miss.Status != impl.StatusMiss {
		t.Fatalf("miss result = %+v, want a miss", miss)
	}
}

func TestCheckDigestMisses(t *testing.T) {
	s := newScreener()
	digest := digestOf("alpha")
	mustLoadCorpus(t, s, 1, digest)
	unknownPrefix := "0000" + strings.Repeat("0", 60)
	if digest == unknownPrefix {
		t.Fatal("test digest unexpectedly uses the unknown prefix")
	}
	unknown, err := s.CheckDigest(unknownPrefix, 1)
	if err != nil {
		t.Fatalf("unknown prefix error = %v, want nil", err)
	}
	if unknown.Hit || unknown.Status != impl.StatusMiss {
		t.Fatalf("unknown prefix result = %+v, want a miss", unknown)
	}
	wrongSuffix := digest[:4] + strings.Repeat("f", 60)
	if wrongSuffix == digest {
		t.Fatal("test digest unexpectedly has the wrong suffix")
	}
	mismatch, err := s.CheckDigest(wrongSuffix, 1)
	if err != nil {
		t.Fatalf("suffix mismatch error = %v, want nil", err)
	}
	if mismatch.Hit || mismatch.Status != impl.StatusMiss {
		t.Fatalf("suffix mismatch result = %+v, want a miss", mismatch)
	}
}

func TestScreenUnavailableDeny(t *testing.T) {
	s := newScreener()
	mustLoadCorpus(t, s, 1, digestOf("correct horse"))
	before := s.BudgetRemaining(1)
	if err := s.SetUnavailable("corpus offline"); err != nil {
		t.Fatalf("SetUnavailable error = %v, want nil", err)
	}
	if s.Available() {
		t.Fatal("screener still reports available after SetUnavailable")
	}
	if _, err := s.Screen("correct horse", 1); !errors.Is(err, impl.ErrScreenerUnavailable) {
		t.Fatalf("screening while unavailable error = %v, want ErrScreenerUnavailable", err)
	}
	if got := s.BudgetRemaining(1); got != before {
		t.Fatalf("budget after unavailable screening = %d, want %d", got, before)
	}
	s.ClearUnavailable()
	if !s.Available() {
		t.Fatal("screener still reports unavailable after ClearUnavailable")
	}
	hit, err := s.Screen("correct horse", 1)
	if err != nil || !hit.Hit {
		t.Fatalf("screening after recovery = %+v/%v, want a hit", hit, err)
	}
}

func TestBudgetExhaustionFailsClosed(t *testing.T) {
	cfg := baseScreenerConfig()
	cfg.DailyQueryBudget = 2
	s := impl.NewBreachPasswordScreener(cfg)
	mustLoadCorpus(t, s, 1, digestOf("correct horse"))
	for i := 0; i < 2; i++ {
		if _, err := s.Screen("correct horse", 1); err != nil {
			t.Fatalf("screening %d error = %v, want nil", i, err)
		}
	}
	blocked, err := s.Screen("correct horse", 1)
	if !errors.Is(err, impl.ErrQueryBudget) {
		t.Fatalf("exhausted screening error = %v, want ErrQueryBudget", err)
	}
	if blocked.Hit || blocked.Status != impl.StatusResourceExhausted {
		t.Fatalf("exhausted result = %+v, want a resource-exhausted decision", blocked)
	}
	if stats := s.Stats(); stats.BudgetRejections != 1 || stats.Hits != 2 {
		t.Fatalf("stats = %+v, want two hits and one budget rejection", stats)
	}
}

func TestBudgetResetsPerDay(t *testing.T) {
	cfg := baseScreenerConfig()
	cfg.DailyQueryBudget = 1
	s := impl.NewBreachPasswordScreener(cfg)
	mustLoadCorpus(t, s, 1, digestOf("alpha"))
	if _, err := s.Screen("alpha", 1); err != nil {
		t.Fatalf("day one screening error = %v, want nil", err)
	}
	if _, err := s.Screen("alpha", 2); err != nil {
		t.Fatalf("day two screening error = %v, want nil", err)
	}
	if got := s.BudgetRemaining(1); got != 0 {
		t.Fatalf("day one remaining = %d, want 0", got)
	}
	if got := s.BudgetRemaining(2); got != 0 {
		t.Fatalf("day two remaining = %d, want 0", got)
	}
}

func TestProbeCapsResults(t *testing.T) {
	cfg := baseScreenerConfig()
	cfg.MaxResults = 2
	s := impl.NewBreachPasswordScreener(cfg)
	entries := make([]string, 5)
	for i := range entries {
		entries[i] = "abcd" + fmt.Sprintf("%060x", i+1)
	}
	mustLoadCorpus(t, s, 1, entries...)
	result, err := s.Probe("abcd", 1)
	if err != nil {
		t.Fatalf("Probe error = %v, want nil", err)
	}
	if len(result.Suffixes) != 2 || !result.Truncated {
		t.Fatalf("probe result = %+v, want two suffixes and a truncation marker", result)
	}
	if result.Suffixes[0] >= result.Suffixes[1] {
		t.Fatalf("suffixes = %v, want ascending order", result.Suffixes)
	}
}

func TestProbeUnknownPrefix(t *testing.T) {
	s := newScreener()
	mustLoadCorpus(t, s, 1, "abcd"+fmt.Sprintf("%060x", 7))
	result, err := s.Probe("ffff", 1)
	if err != nil {
		t.Fatalf("Probe error = %v, want nil", err)
	}
	if len(result.Suffixes) != 0 || result.Truncated {
		t.Fatalf("probe result = %+v, want an empty untruncated listing", result)
	}
}

func TestStatsAndReset(t *testing.T) {
	s := newScreener()
	mustLoadCorpus(t, s, 1, digestOf("alpha"))
	if _, err := s.Screen("alpha", 1); err != nil {
		t.Fatalf("hit screening error = %v, want nil", err)
	}
	if _, err := s.Screen("beta", 1); err != nil {
		t.Fatalf("miss screening error = %v, want nil", err)
	}
	stats := s.Stats()
	if stats.Watermark != 1 || stats.Queries != 2 || stats.Hits != 1 || stats.Misses != 1 {
		t.Fatalf("stats = %+v, want one watermark, two queries, one hit and one miss", stats)
	}
	s.Reset()
	if stats := s.Stats(); stats != (impl.ScreenerStats{}) {
		t.Fatalf("stats after Reset = %+v, want zero", stats)
	}
	if s.Ready() || s.Watermark() != 0 {
		t.Fatalf("screener after Reset = ready %v, watermark %d, want empty", s.Ready(), s.Watermark())
	}
	if s.Config() != baseScreenerConfig() {
		t.Fatalf("Config after Reset = %+v, want the original policy", s.Config())
	}
}

func TestSnapshotRestorePreservesState(t *testing.T) {
	s := newScreener()
	mustLoadCorpus(t, s, 1, digestOf("correct horse"))
	if _, err := s.Screen("correct horse", 1); err != nil {
		t.Fatalf("screening error = %v, want nil", err)
	}
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot error = %v, want nil", err)
	}
	restored := impl.NewBreachPasswordScreener(baseScreenerConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore error = %v, want nil", err)
	}
	if got := restored.Watermark(); got != 1 {
		t.Fatalf("restored watermark = %d, want 1", got)
	}
	hit, err := restored.Screen("correct horse", 1)
	if err != nil || !hit.Hit {
		t.Fatalf("screening after restore = %+v/%v, want a hit", hit, err)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if restored.Watermark() != 1 {
		t.Fatalf("watermark after malformed restore = %d, want 1", restored.Watermark())
	}
}

func TestRestoreRejectsStaleVersion(t *testing.T) {
	s := newScreener()
	mustLoadCorpus(t, s, 1, digestOf("alpha"))
	oldSnapshot, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot error = %v, want nil", err)
	}
	mustLoadCorpus(t, s, 3, digestOf("beta"))
	if err := s.Restore(oldSnapshot); !errors.Is(err, impl.ErrStaleVersion) {
		t.Fatalf("stale restore error = %v, want ErrStaleVersion", err)
	}
	if got := s.Watermark(); got != 3 {
		t.Fatalf("watermark after stale restore = %d, want 3", got)
	}
}

func TestConcurrentScreeningRespectsBudget(t *testing.T) {
	cfg := baseScreenerConfig()
	cfg.DailyQueryBudget = 5
	s := impl.NewBreachPasswordScreener(cfg)
	mustLoadCorpus(t, s, 1, digestOf("correct horse"))

	const workers = 32
	var wg sync.WaitGroup
	results := make(chan impl.ScreenResult, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := s.Screen("correct horse", 1)
			results <- result
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	successes := 0
	budgetRejections := 0
	for err := range errs {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, impl.ErrQueryBudget):
			budgetRejections++
		default:
			t.Fatalf("concurrent screening error = %v, want nil or ErrQueryBudget", err)
		}
	}
	for result := range results {
		if result.Status == impl.StatusHit && !result.Hit {
			t.Fatalf("result = %+v, want a hit next to the hit status", result)
		}
	}
	if successes != 5 || budgetRejections != workers-5 {
		t.Fatalf("successes = %d, budget rejections = %d, want 5 and %d", successes, budgetRejections, workers-5)
	}
	stats := s.Stats()
	if stats.Queries != 5 || stats.Hits != 5 {
		t.Fatalf("stats = %+v, want five queries and five hits", stats)
	}
}
