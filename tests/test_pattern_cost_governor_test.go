package task

import (
	"errors"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-vuln-09"
)

func basePatternConfig() impl.PatternConfig {
	return impl.PatternConfig{
		WindowTicks:         10,
		AbsoluteMaxBytes:    64,
		ShortInputBytes:     4,
		LevelInputLimits:    [4]int{8, 16, 24, 32},
		ExecutionsPerWindow: 2,
		BytesPerWindow:      100,
		MaxPatterns:         8,
		RestrictAfter:       2,
		RestrictTicks:       5,
	}
}

func newGovernor(t *testing.T) *impl.PatternCostGovernor {
	t.Helper()
	g := impl.NewPatternCostGovernor(basePatternConfig())
	if got := g.Config(); got != basePatternConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, basePatternConfig())
	}
	return g
}

func mustRegisterPattern(t *testing.T, g *impl.PatternCostGovernor, id, expression string, flags int) impl.PatternRecord {
	t.Helper()
	record, err := g.Register(impl.PatternSpec{PatternID: id, Expression: expression, Flags: flags})
	if err != nil {
		t.Fatalf("Register(%q, %q) failed: %v", id, expression, err)
	}
	return record
}

func TestClassifyByStructure(t *testing.T) {
	g := newGovernor(t)
	literal, err := g.Classify("^hello$", impl.FlagNone)
	if err != nil {
		t.Fatalf("Classify literal error = %v, want nil", err)
	}
	if literal != impl.ComplexityLiteral {
		t.Fatalf("literal complexity = %d, want %d", literal, impl.ComplexityLiteral)
	}
	quantified, err := g.Classify("^ab+c$", impl.FlagNone)
	if err != nil {
		t.Fatalf("Classify quantified error = %v, want nil", err)
	}
	if quantified != impl.ComplexityQuantified {
		t.Fatalf("quantified complexity = %d, want %d", quantified, impl.ComplexityQuantified)
	}
	nested, err := g.Classify("^(a+)+$", impl.FlagNone)
	if err != nil {
		t.Fatalf("Classify nested error = %v, want nil", err)
	}
	if nested != impl.ComplexityNested {
		t.Fatalf("nested complexity = %d, want %d", nested, impl.ComplexityNested)
	}
}

func TestRegisterValidatesAndDetectsConflicts(t *testing.T) {
	g := newGovernor(t)
	if _, err := g.Register(impl.PatternSpec{PatternID: " ", Expression: "^a$"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank pattern id error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Register(impl.PatternSpec{PatternID: "p1", Expression: "("}); !errors.Is(err, impl.ErrInvalidPattern) {
		t.Fatalf("bad expression error = %v, want ErrInvalidPattern", err)
	}
	mustRegisterPattern(t, g, "p1", "^a$", impl.FlagNone)
	if _, err := g.Register(impl.PatternSpec{PatternID: "p1", Expression: "^b$"}); !errors.Is(err, impl.ErrPatternExists) {
		t.Fatalf("conflicting registration error = %v, want ErrPatternExists", err)
	}
	if _, ok := g.Lookup("p-missing"); ok {
		t.Fatal("Lookup found an unregistered pattern")
	}
}

func TestRegisterPatternBudget(t *testing.T) {
	cfg := basePatternConfig()
	cfg.MaxPatterns = 1
	g := impl.NewPatternCostGovernor(cfg)
	mustRegisterPattern(t, g, "p1", "^a$", impl.FlagNone)
	if _, err := g.Register(impl.PatternSpec{PatternID: "p2", Expression: "^b$"}); !errors.Is(err, impl.ErrPatternBudget) {
		t.Fatalf("second registration error = %v, want ErrPatternBudget", err)
	}
}

func TestMatchLiteralAllowsAndMatches(t *testing.T) {
	g := newGovernor(t)
	mustRegisterPattern(t, g, "p1", "^hello$", impl.FlagNone)
	decision, err := g.Match(impl.MatchRequest{PatternID: "p1", Input: "hello", Tick: 0})
	if err != nil {
		t.Fatalf("Match error = %v, want nil", err)
	}
	if !decision.Allowed || !decision.Matched {
		t.Fatalf("decision = %+v, want allowed and matched", decision)
	}
	if decision.Complexity != impl.ComplexityLiteral || decision.InputBytes != 5 {
		t.Fatalf("decision = %+v, want complexity %d and five input bytes", decision, impl.ComplexityLiteral)
	}
}

func TestMatchRejectsAbsoluteLength(t *testing.T) {
	g := newGovernor(t)
	mustRegisterPattern(t, g, "p1", "^a+$", impl.FlagNone)
	input := strings.Repeat("a", 65)
	decision, err := g.Match(impl.MatchRequest{PatternID: "p1", Input: input, Tick: 0})
	if err != nil {
		t.Fatalf("Match error = %v, want nil", err)
	}
	if decision.Allowed || decision.Matched || decision.Reason != impl.ReasonLength {
		t.Fatalf("decision = %+v, want a length rejection", decision)
	}
	if decision.InputBytes != len(input) {
		t.Fatalf("input bytes = %d, want the untruncated length %d", decision.InputBytes, len(input))
	}
}

func TestMatchRejectsLevelLimit(t *testing.T) {
	g := newGovernor(t)
	mustRegisterPattern(t, g, "p1", "^(a+)+$", impl.FlagNone)
	input := strings.Repeat("a", 30)
	decision, err := g.Match(impl.MatchRequest{PatternID: "p1", Input: input, Tick: 0})
	if err != nil {
		t.Fatalf("Match error = %v, want nil", err)
	}
	if decision.Allowed || decision.Reason != impl.ReasonLevelLimit {
		t.Fatalf("decision = %+v, want a level-limit rejection", decision)
	}
	if stats := g.Stats(); stats.Allowed != 0 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want zero allowed and one rejected", stats)
	}
}

func TestMatchExecutionBudget(t *testing.T) {
	cfg := basePatternConfig()
	cfg.ExecutionsPerWindow = 1
	g := impl.NewPatternCostGovernor(cfg)
	mustRegisterPattern(t, g, "p1", "^a$", impl.FlagNone)
	first, err := g.Match(impl.MatchRequest{PatternID: "p1", Input: "a", Tick: 0})
	if err != nil || !first.Allowed {
		t.Fatalf("first match = %+v/%v, want allowed", first, err)
	}
	second, err := g.Match(impl.MatchRequest{PatternID: "p1", Input: "a", Tick: 0})
	if err != nil {
		t.Fatalf("second match error = %v, want nil", err)
	}
	if second.Allowed || second.Reason != impl.ReasonExecutionBudget {
		t.Fatalf("second decision = %+v, want an execution-budget rejection", second)
	}
}

func TestMatchByteBudget(t *testing.T) {
	cfg := basePatternConfig()
	cfg.BytesPerWindow = 5
	g := impl.NewPatternCostGovernor(cfg)
	mustRegisterPattern(t, g, "p1", "^abc$", impl.FlagNone)
	first, err := g.Match(impl.MatchRequest{PatternID: "p1", Input: "abc", Tick: 0})
	if err != nil || !first.Allowed {
		t.Fatalf("first match = %+v/%v, want allowed", first, err)
	}
	second, err := g.Match(impl.MatchRequest{PatternID: "p1", Input: "def", Tick: 0})
	if err != nil {
		t.Fatalf("second match error = %v, want nil", err)
	}
	if second.Allowed || second.Reason != impl.ReasonByteBudget {
		t.Fatalf("second decision = %+v, want a byte-budget rejection", second)
	}
}

func TestRestrictionAfterConsecutiveOverruns(t *testing.T) {
	g := newGovernor(t)
	mustRegisterPattern(t, g, "p1", "^a+$", impl.FlagNone)
	long := strings.Repeat("a", 20)
	for i := 0; i < 2; i++ {
		decision, err := g.Match(impl.MatchRequest{PatternID: "p1", Input: long, Tick: 0})
		if err != nil {
			t.Fatalf("overrun %d error = %v, want nil", i, err)
		}
		if decision.Allowed || decision.Reason != impl.ReasonLevelLimit {
			t.Fatalf("overrun %d decision = %+v, want a level-limit rejection", i, decision)
		}
	}
	blocked, err := g.Match(impl.MatchRequest{PatternID: "p1", Input: strings.Repeat("a", 6), Tick: 0})
	if err != nil {
		t.Fatalf("restricted match error = %v, want nil", err)
	}
	if blocked.Allowed || blocked.Reason != impl.ReasonRestricted || !blocked.Restricted {
		t.Fatalf("restricted decision = %+v, want a restricted rejection", blocked)
	}
}

func TestRestrictionCooldownRestoresPattern(t *testing.T) {
	g := newGovernor(t)
	mustRegisterPattern(t, g, "p1", "^a+$", impl.FlagNone)
	long := strings.Repeat("a", 20)
	for i := 0; i < 2; i++ {
		if _, err := g.Match(impl.MatchRequest{PatternID: "p1", Input: long, Tick: 0}); err != nil {
			t.Fatalf("overrun %d error = %v, want nil", i, err)
		}
	}
	decision, err := g.Match(impl.MatchRequest{PatternID: "p1", Input: strings.Repeat("a", 6), Tick: 5})
	if err != nil {
		t.Fatalf("post-cooldown match error = %v, want nil", err)
	}
	if !decision.Allowed || !decision.Matched || decision.Restricted {
		t.Fatalf("post-cooldown decision = %+v, want an allowed match", decision)
	}
}

func TestWindowRolloverResetsBudgets(t *testing.T) {
	cfg := basePatternConfig()
	cfg.ExecutionsPerWindow = 1
	g := impl.NewPatternCostGovernor(cfg)
	mustRegisterPattern(t, g, "p1", "^a$", impl.FlagNone)
	first, err := g.Match(impl.MatchRequest{PatternID: "p1", Input: "a", Tick: 0})
	if err != nil || !first.Allowed {
		t.Fatalf("first match = %+v/%v, want allowed", first, err)
	}
	second, err := g.Match(impl.MatchRequest{PatternID: "p1", Input: "a", Tick: 0})
	if err != nil {
		t.Fatalf("second match error = %v, want nil", err)
	}
	if second.Allowed {
		t.Fatalf("second decision = %+v, want rejection inside the same window", second)
	}
	third, err := g.Match(impl.MatchRequest{PatternID: "p1", Input: "a", Tick: 10})
	if err != nil {
		t.Fatalf("third match error = %v, want nil", err)
	}
	if !third.Allowed {
		t.Fatalf("third decision = %+v, want allowance in the next window", third)
	}
}

func TestStaleTickRejected(t *testing.T) {
	g := newGovernor(t)
	mustRegisterPattern(t, g, "p1", "^a$", impl.FlagNone)
	if _, err := g.Match(impl.MatchRequest{PatternID: "p1", Input: "a", Tick: 10}); err != nil {
		t.Fatalf("first match error = %v, want nil", err)
	}
	if _, err := g.Match(impl.MatchRequest{PatternID: "p1", Input: "a", Tick: 9}); !errors.Is(err, impl.ErrStaleTick) {
		t.Fatalf("stale match error = %v, want ErrStaleTick", err)
	}
}

func TestStatsAndReset(t *testing.T) {
	g := newGovernor(t)
	mustRegisterPattern(t, g, "p1", "^hello$", impl.FlagNone)
	for i := 0; i < 2; i++ {
		if _, err := g.Match(impl.MatchRequest{PatternID: "p1", Input: "hello", Tick: 0}); err != nil {
			t.Fatalf("match %d error = %v, want nil", i, err)
		}
	}
	stats := g.Stats()
	if stats.Patterns != 1 || stats.Allowed != 2 || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want one pattern and two allowances", stats)
	}
	g.Reset()
	if stats := g.Stats(); stats != (impl.PatternStats{}) {
		t.Fatalf("stats after Reset = %+v, want zero", stats)
	}
	if g.Config() != basePatternConfig() {
		t.Fatalf("Config after Reset = %+v, want the original budgets", g.Config())
	}
	if _, ok := g.Lookup("p1"); ok {
		t.Fatal("Reset kept a registered pattern")
	}
}

func TestSnapshotRestorePreservesState(t *testing.T) {
	g := newGovernor(t)
	mustRegisterPattern(t, g, "p1", "^hello$", impl.FlagNone)
	if _, err := g.Match(impl.MatchRequest{PatternID: "p1", Input: "hello", Tick: 0}); err != nil {
		t.Fatalf("match error = %v, want nil", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot error = %v, want nil", err)
	}
	restored := impl.NewPatternCostGovernor(basePatternConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore error = %v, want nil", err)
	}
	if got := restored.Config(); got != basePatternConfig() {
		t.Fatalf("restored config = %+v, want %+v", got, basePatternConfig())
	}
	decision, err := restored.Match(impl.MatchRequest{PatternID: "p1", Input: "hello", Tick: 0})
	if err != nil || !decision.Allowed || !decision.Matched {
		t.Fatalf("match after restore = %+v/%v, want allowed and matched", decision, err)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.Lookup("p1"); !ok {
		t.Fatal("malformed restore discarded the existing pattern")
	}
}

func TestConcurrentMatchesRespectExecutionBudget(t *testing.T) {
	cfg := basePatternConfig()
	cfg.ExecutionsPerWindow = 3
	g := impl.NewPatternCostGovernor(cfg)
	mustRegisterPattern(t, g, "p1", "^abc$", impl.FlagNone)

	const workers = 24
	var wg sync.WaitGroup
	decisions := make(chan impl.MatchDecision, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			decision, err := g.Match(impl.MatchRequest{PatternID: "p1", Input: "abc", Tick: 0})
			decisions <- decision
			errs <- err
		}()
	}
	wg.Wait()
	close(decisions)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent match error = %v, want nil", err)
		}
	}
	allowed := 0
	for decision := range decisions {
		if decision.Allowed {
			allowed++
		}
	}
	if allowed != 3 {
		t.Fatalf("allowed = %d, want exactly the three budget slots", allowed)
	}
	if stats := g.Stats(); stats.Allowed != 3 || stats.Rejected != workers-3 {
		t.Fatalf("stats = %+v, want three allowed and %d rejected", stats, workers-3)
	}
}
