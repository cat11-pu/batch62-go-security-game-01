package task

import (
	"errors"
	"testing"

	impl "gsb/batch62-go-safety-other-03"
)

func baseReleaseConfig() impl.ReleaseConfig {
	return impl.ReleaseConfig{
		QuasiColumns:         []string{"region", "age"},
		SensitiveColumn:      "verdict",
		MinClassSize:         2,
		MinSensitiveDistinct: 2,
		SuppressionBudget:    10,
		MinRemainingRows:     0,
		MaxLevels:            2,
		MaxRows:              16,
		MaxGenerations:       3,
	}
}

func releaseRow(id, region, age, sensitive string) impl.ReleaseRow {
	return impl.ReleaseRow{ID: id, Quasi: []string{region, age}, Sensitive: sensitive}
}

func healthyRows() []impl.ReleaseRow {
	return []impl.ReleaseRow{
		releaseRow("r1", "north", "20", "a"),
		releaseRow("r2", "north", "20", "b"),
		releaseRow("r3", "south", "30", "c"),
		releaseRow("r4", "south", "30", "d"),
	}
}

func mustLoadReleaseRows(t *testing.T, g *impl.AnonymityReleaseGuard, rows []impl.ReleaseRow) {
	t.Helper()
	if err := g.LoadRows(rows); err != nil {
		t.Fatalf("LoadRows failed: %v", err)
	}
}

func TestConfigValidation(t *testing.T) {
	cfg := baseReleaseConfig()
	cfg.QuasiColumns = nil
	g := impl.NewAnonymityReleaseGuard(cfg)
	if err := g.LoadRows([]impl.ReleaseRow{releaseRow("r1", "x", "1", "a")}); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("empty quasi columns error = %v, want ErrInvalidConfig", err)
	}
	overlap := baseReleaseConfig()
	overlap.SensitiveColumn = "region"
	if err := impl.NewAnonymityReleaseGuard(overlap).LoadRows(healthyRows()); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("sensitive overlap error = %v, want ErrInvalidConfig", err)
	}
}

func TestHierarchyValidation(t *testing.T) {
	g := impl.NewAnonymityReleaseGuard(baseReleaseConfig())
	if err := g.AddHierarchy(impl.HierarchyEdge{Column: "missing", Child: "a", Parent: "b"}); !errors.Is(err, impl.ErrUnknownColumn) {
		t.Fatalf("unknown column error = %v, want ErrUnknownColumn", err)
	}
	if err := g.AddHierarchy(impl.HierarchyEdge{Column: "region", Child: "a", Parent: "b"}); err != nil {
		t.Fatalf("first edge error = %v, want nil", err)
	}
	if err := g.AddHierarchy(impl.HierarchyEdge{Column: "region", Child: "a", Parent: "c"}); !errors.Is(err, impl.ErrHierarchyConflict) {
		t.Fatalf("duplicate child error = %v, want ErrHierarchyConflict", err)
	}
	if err := g.AddHierarchy(impl.HierarchyEdge{Column: "region", Child: "b", Parent: "a"}); !errors.Is(err, impl.ErrHierarchyConflict) {
		t.Fatalf("cycle error = %v, want ErrHierarchyConflict", err)
	}
}

func TestLoadRowsValidation(t *testing.T) {
	g := impl.NewAnonymityReleaseGuard(baseReleaseConfig())
	if err := g.LoadRows(nil); !errors.Is(err, impl.ErrNoRows) {
		t.Fatalf("empty rows error = %v, want ErrNoRows", err)
	}
	short := []impl.ReleaseRow{{ID: "r1", Quasi: []string{"north"}, Sensitive: "a"}}
	if err := g.LoadRows(short); !errors.Is(err, impl.ErrInvalidRow) {
		t.Fatalf("wrong arity error = %v, want ErrInvalidRow", err)
	}
	duplicate := []impl.ReleaseRow{
		releaseRow("r1", "north", "20", "a"),
		releaseRow("r1", "south", "30", "b"),
	}
	if err := g.LoadRows(duplicate); !errors.Is(err, impl.ErrInvalidRow) {
		t.Fatalf("duplicate row id error = %v, want ErrInvalidRow", err)
	}
	cfg := baseReleaseConfig()
	cfg.MaxRows = 1
	small := impl.NewAnonymityReleaseGuard(cfg)
	if err := small.LoadRows(healthyRows()); !errors.Is(err, impl.ErrTooManyRows) {
		t.Fatalf("row budget error = %v, want ErrTooManyRows", err)
	}
}

func TestPlanMeetsThresholdWithoutGeneralization(t *testing.T) {
	g := impl.NewAnonymityReleaseGuard(baseReleaseConfig())
	mustLoadReleaseRows(t, g, healthyRows())
	plan, err := g.Plan()
	if err != nil {
		t.Fatalf("Plan error = %v, want nil", err)
	}
	if plan.Suppressed != 0 || plan.SuppressedClasses != 0 || len(plan.Rows) != 4 {
		t.Fatalf("plan = %+v, want four published rows and no suppression", plan)
	}
	if plan.Classes != 2 || plan.Levels[0] != 0 || plan.Levels[1] != 0 {
		t.Fatalf("plan = %+v, want two classes at level zero", plan)
	}
}

func TestPlanRaisesFirstColumn(t *testing.T) {
	cfg := baseReleaseConfig()
	cfg.MinClassSize = 3
	cfg.MinSensitiveDistinct = 1
	cfg.MaxLevels = 1
	g := impl.NewAnonymityReleaseGuard(cfg)
	for _, child := range []string{"a", "b", "c"} {
		if err := g.AddHierarchy(impl.HierarchyEdge{Column: "region", Child: child, Parent: "n"}); err != nil {
			t.Fatalf("AddHierarchy(%q) failed: %v", child, err)
		}
	}
	rows := []impl.ReleaseRow{
		releaseRow("r1", "a", "20", "s1"),
		releaseRow("r2", "b", "20", "s2"),
		releaseRow("r3", "c", "20", "s3"),
	}
	mustLoadReleaseRows(t, g, rows)
	plan, err := g.Plan()
	if err != nil {
		t.Fatalf("Plan error = %v, want nil", err)
	}
	if plan.Levels[0] != 1 || plan.Levels[1] != 0 {
		t.Fatalf("levels = %v, want the first column raised to one", plan.Levels)
	}
	if plan.Classes != 1 || len(plan.Rows) != 3 {
		t.Fatalf("plan = %+v, want one class with three rows", plan)
	}
}

func TestPlanSuppressesLowDiversityClass(t *testing.T) {
	g := impl.NewAnonymityReleaseGuard(baseReleaseConfig())
	rows := []impl.ReleaseRow{
		releaseRow("r1", "north", "20", "same"),
		releaseRow("r2", "north", "20", "same"),
		releaseRow("r3", "north", "20", "same"),
	}
	mustLoadReleaseRows(t, g, rows)
	plan, err := g.Plan()
	if err != nil {
		t.Fatalf("Plan error = %v, want nil", err)
	}
	if plan.Suppressed != 3 || plan.SuppressedClasses != 1 || len(plan.Rows) != 0 {
		t.Fatalf("plan = %+v, want the whole class suppressed", plan)
	}
}

func TestPlanRejectsUnresolvableClass(t *testing.T) {
	cfg := baseReleaseConfig()
	cfg.MinSensitiveDistinct = 1
	cfg.MaxLevels = 1
	g := impl.NewAnonymityReleaseGuard(cfg)
	mustLoadReleaseRows(t, g, []impl.ReleaseRow{releaseRow("r1", "north", "20", "a")})
	if _, err := g.Plan(); !errors.Is(err, impl.ErrCannotGeneralize) {
		t.Fatalf("unresolvable plan error = %v, want ErrCannotGeneralize", err)
	}
}

func TestPlanSuppressionBudgetExceeded(t *testing.T) {
	cfg := baseReleaseConfig()
	cfg.SuppressionBudget = 1
	g := impl.NewAnonymityReleaseGuard(cfg)
	rows := []impl.ReleaseRow{
		releaseRow("r1", "north", "20", "same"),
		releaseRow("r2", "north", "20", "same"),
		releaseRow("r3", "south", "30", "same"),
		releaseRow("r4", "south", "30", "same"),
	}
	mustLoadReleaseRows(t, g, rows)
	if _, err := g.Plan(); !errors.Is(err, impl.ErrSuppressionBudget) {
		t.Fatalf("suppression budget error = %v, want ErrSuppressionBudget", err)
	}
}

func TestSetLevelsRejectsRegressionAndDepth(t *testing.T) {
	g := impl.NewAnonymityReleaseGuard(baseReleaseConfig())
	if err := g.AddHierarchy(impl.HierarchyEdge{Column: "region", Child: "a", Parent: "b"}); err != nil {
		t.Fatalf("first edge error = %v, want nil", err)
	}
	if err := g.AddHierarchy(impl.HierarchyEdge{Column: "region", Child: "b", Parent: "c"}); err != nil {
		t.Fatalf("second edge error = %v, want nil", err)
	}
	if err := g.SetLevels([]int{1, 0}); err != nil {
		t.Fatalf("first SetLevels error = %v, want nil", err)
	}
	if err := g.SetLevels([]int{0, 0}); !errors.Is(err, impl.ErrLevelRegression) {
		t.Fatalf("regression error = %v, want ErrLevelRegression", err)
	}
	if err := g.SetLevels([]int{3, 0}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("out of depth error = %v, want ErrInvalidRequest", err)
	}
	levels := g.CurrentLevels()
	if len(levels) != 2 || levels[0] != 1 || levels[1] != 0 {
		t.Fatalf("levels = %v, want [1 0]", levels)
	}
}

func TestPublishFreezesView(t *testing.T) {
	g := impl.NewAnonymityReleaseGuard(baseReleaseConfig())
	mustLoadReleaseRows(t, g, healthyRows())
	first, err := g.Publish()
	if err != nil {
		t.Fatalf("first Publish error = %v, want nil", err)
	}
	if first.Generation != 1 || len(first.Rows) != 4 {
		t.Fatalf("first view = %+v, want generation one with four rows", first)
	}
	more := append(healthyRows(),
		releaseRow("r5", "east", "40", "e"),
		releaseRow("r6", "east", "40", "f"),
	)
	mustLoadReleaseRows(t, g, more)
	second, err := g.Publish()
	if err != nil {
		t.Fatalf("second Publish error = %v, want nil", err)
	}
	if second.Generation != 2 || len(second.Rows) != 6 {
		t.Fatalf("second view = %+v, want generation two with six rows", second)
	}
	frozen, ok := g.View(1)
	if !ok || frozen.Generation != 1 || len(frozen.Rows) != 4 {
		t.Fatalf("view one = %+v/%v, want the original four rows", frozen, ok)
	}
	latest, ok := g.Latest()
	if !ok || latest.Generation != 2 {
		t.Fatalf("latest = %+v/%v, want generation two", latest, ok)
	}
}

func TestGenerationBudget(t *testing.T) {
	cfg := baseReleaseConfig()
	cfg.MaxGenerations = 1
	g := impl.NewAnonymityReleaseGuard(cfg)
	mustLoadReleaseRows(t, g, healthyRows())
	if _, err := g.Publish(); err != nil {
		t.Fatalf("first Publish error = %v, want nil", err)
	}
	if _, err := g.Publish(); !errors.Is(err, impl.ErrGenerationBudget) {
		t.Fatalf("second Publish error = %v, want ErrGenerationBudget", err)
	}
}

func TestStatsAndReset(t *testing.T) {
	g := impl.NewAnonymityReleaseGuard(baseReleaseConfig())
	mustLoadReleaseRows(t, g, healthyRows())
	if _, err := g.Publish(); err != nil {
		t.Fatalf("Publish error = %v, want nil", err)
	}
	stats := g.Stats()
	if stats.Rows != 4 || stats.Generations != 1 || stats.Suppressed != 0 {
		t.Fatalf("stats = %+v, want four rows and one generation", stats)
	}
	g.Reset()
	if stats := g.Stats(); stats != (impl.ReleaseStats{}) {
		t.Fatalf("stats after Reset = %+v, want zero", stats)
	}
	if _, ok := g.Latest(); ok {
		t.Fatal("Reset kept a published view")
	}
	for _, level := range g.CurrentLevels() {
		if level != 0 {
			t.Fatalf("levels after Reset = %v, want zero", g.CurrentLevels())
		}
	}
	if g.Config().MinClassSize != baseReleaseConfig().MinClassSize {
		t.Fatalf("Config after Reset = %+v, want the original policy", g.Config())
	}
}

func TestSnapshotRestorePreservesState(t *testing.T) {
	g := impl.NewAnonymityReleaseGuard(baseReleaseConfig())
	mustLoadReleaseRows(t, g, healthyRows())
	if _, err := g.Publish(); err != nil {
		t.Fatalf("Publish error = %v, want nil", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot error = %v, want nil", err)
	}
	restored := impl.NewAnonymityReleaseGuard(baseReleaseConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore error = %v, want nil", err)
	}
	view, ok := restored.View(1)
	if !ok || len(view.Rows) != 4 {
		t.Fatalf("restored view = %+v/%v, want the four published rows", view, ok)
	}
	next, err := restored.Publish()
	if err != nil {
		t.Fatalf("Publish after restore error = %v, want nil", err)
	}
	if next.Generation != 2 {
		t.Fatalf("generation after restore = %d, want 2", next.Generation)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.View(1); !ok {
		t.Fatal("malformed restore discarded the existing views")
	}
}

func TestRestoreRejectsStaleGeneration(t *testing.T) {
	g := impl.NewAnonymityReleaseGuard(baseReleaseConfig())
	mustLoadReleaseRows(t, g, healthyRows())
	oldSnapshot, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot error = %v, want nil", err)
	}
	if _, err := g.Publish(); err != nil {
		t.Fatalf("Publish error = %v, want nil", err)
	}
	if err := g.Restore(oldSnapshot); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("stale restore error = %v, want ErrStaleGeneration", err)
	}
	latest, ok := g.Latest()
	if !ok || latest.Generation != 1 {
		t.Fatalf("latest after stale restore = %+v/%v, want generation one", latest, ok)
	}
}

func TestPlanIsDeterministic(t *testing.T) {
	cfg := baseReleaseConfig()
	cfg.MinClassSize = 3
	cfg.MinSensitiveDistinct = 1
	cfg.MaxLevels = 1
	g := impl.NewAnonymityReleaseGuard(cfg)
	for _, child := range []string{"a", "b", "c"} {
		if err := g.AddHierarchy(impl.HierarchyEdge{Column: "region", Child: child, Parent: "n"}); err != nil {
			t.Fatalf("AddHierarchy(%q) failed: %v", child, err)
		}
	}
	mustLoadReleaseRows(t, g, []impl.ReleaseRow{
		releaseRow("r1", "a", "20", "s1"),
		releaseRow("r2", "b", "20", "s2"),
		releaseRow("r3", "c", "20", "s3"),
	})
	first, err := g.Plan()
	if err != nil {
		t.Fatalf("first Plan error = %v, want nil", err)
	}
	second, err := g.Plan()
	if err != nil {
		t.Fatalf("second Plan error = %v, want nil", err)
	}
	if len(first.Levels) != len(second.Levels) {
		t.Fatalf("level widths differ: %v vs %v", first.Levels, second.Levels)
	}
	for i := range first.Levels {
		if first.Levels[i] != second.Levels[i] {
			t.Fatalf("levels differ: %v vs %v", first.Levels, second.Levels)
		}
	}
	if first.Suppressed != second.Suppressed || first.Classes != second.Classes || len(first.Rows) != len(second.Rows) {
		t.Fatalf("plans differ: %+v vs %+v", first, second)
	}
}
