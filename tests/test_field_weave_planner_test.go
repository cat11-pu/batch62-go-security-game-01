package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch62-go-game-av-04"
)

func weaveConfig() impl.WeaveConfig {
	return impl.WeaveConfig{
		Order:              impl.OrderTopFirst,
		MotionThreshold:    50,
		CutDelta:           40,
		WindowFrames:       10,
		MaxWeavesPerWindow: 0,
	}
}

func newFieldPlanner(t *testing.T, cfg impl.WeaveConfig) *impl.FieldWeavePlanner {
	t.Helper()
	planner, err := impl.NewFieldWeavePlanner(cfg)
	if err != nil {
		t.Fatalf("NewFieldWeavePlanner() failed: %v", err)
	}
	return planner
}

func submitWeaveFrame(t *testing.T, planner *impl.FieldWeavePlanner, frame, topMotion, bottomMotion int) {
	t.Helper()
	if err := planner.SubmitField(impl.Field{Frame: frame, Parity: impl.ParityTop, Motion: topMotion, Valid: true}); err != nil {
		t.Fatalf("SubmitField(top, frame %d) failed: %v", frame, err)
	}
	if err := planner.SubmitField(impl.Field{Frame: frame, Parity: impl.ParityBottom, Motion: bottomMotion, Valid: true}); err != nil {
		t.Fatalf("SubmitField(bottom, frame %d) failed: %v", frame, err)
	}
}

func TestFieldWeavePlannerValidatesConfig(t *testing.T) {
	bad := []impl.WeaveConfig{
		{Order: impl.FieldOrder(9), MotionThreshold: 50, CutDelta: 40, WindowFrames: 10},
		{Order: impl.OrderTopFirst, MotionThreshold: -1, CutDelta: 40, WindowFrames: 10},
		{Order: impl.OrderTopFirst, MotionThreshold: 50, CutDelta: -1, WindowFrames: 10},
		{Order: impl.OrderTopFirst, MotionThreshold: 50, CutDelta: 40, WindowFrames: 0},
	}
	for _, cfg := range bad {
		if _, err := impl.NewFieldWeavePlanner(cfg); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("config %+v error = %v, want ErrInvalidRequest", cfg, err)
		}
	}
	planner := newFieldPlanner(t, weaveConfig())
	if got := planner.Config(); got != weaveConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, weaveConfig())
	}
}

func TestSubmitFieldRejectsBadMetadata(t *testing.T) {
	planner := newFieldPlanner(t, weaveConfig())
	if err := planner.SubmitField(impl.Field{Frame: -1, Parity: impl.ParityTop, Motion: 10, Valid: true}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative frame error = %v, want ErrInvalidRequest", err)
	}
	if err := planner.SubmitField(impl.Field{Frame: 0, Parity: impl.FieldParity(9), Motion: 10, Valid: true}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("bad parity error = %v, want ErrInvalidRequest", err)
	}
	if err := planner.SubmitField(impl.Field{Frame: 0, Parity: impl.ParityTop, Motion: 101, Valid: true}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("high motion error = %v, want ErrInvalidRequest", err)
	}
	if err := planner.SubmitField(impl.Field{Frame: 0, Parity: impl.ParityTop, Motion: -1, Valid: true}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative motion error = %v, want ErrInvalidRequest", err)
	}
	if err := planner.SubmitField(impl.Field{Frame: 0, Parity: impl.ParityTop, Motion: 10, Valid: true}); err != nil {
		t.Fatalf("valid field failed: %v", err)
	}
}

func TestSubmitFieldEnforcesParityOrder(t *testing.T) {
	planner := newFieldPlanner(t, weaveConfig())
	if err := planner.SubmitField(impl.Field{Frame: 0, Parity: impl.ParityBottom, Motion: 10, Valid: true}); !errors.Is(err, impl.ErrFieldOrder) {
		t.Fatalf("bottom-first error = %v, want ErrFieldOrder", err)
	}
	if err := planner.SubmitField(impl.Field{Frame: 0, Parity: impl.ParityTop, Motion: 10, Valid: true}); err != nil {
		t.Fatalf("top field after rejected bottom failed: %v", err)
	}
	if err := planner.SubmitField(impl.Field{Frame: 0, Parity: impl.ParityBottom, Motion: 10, Valid: true}); err != nil {
		t.Fatalf("bottom field failed: %v", err)
	}
	if got := planner.Pending(); got != 1 {
		t.Fatalf("Pending() = %d, want 1", got)
	}
}

func TestSubmitFieldEnforcesFrameOrder(t *testing.T) {
	planner := newFieldPlanner(t, weaveConfig())
	if err := planner.SubmitField(impl.Field{Frame: 0, Parity: impl.ParityTop, Motion: 10, Valid: true}); err != nil {
		t.Fatalf("frame 0 top failed: %v", err)
	}
	if err := planner.SubmitField(impl.Field{Frame: 1, Parity: impl.ParityTop, Motion: 10, Valid: true}); !errors.Is(err, impl.ErrFrameOutOfOrder) {
		t.Fatalf("skipping frame 0 bottom error = %v, want ErrFrameOutOfOrder", err)
	}
	if err := planner.SubmitField(impl.Field{Frame: 0, Parity: impl.ParityBottom, Motion: 10, Valid: true}); err != nil {
		t.Fatalf("frame 0 bottom failed: %v", err)
	}
	submitWeaveFrame(t, planner, 1, 10, 10)
	if got := planner.Pending(); got != 2 {
		t.Fatalf("Pending() = %d, want 2", got)
	}
}

func TestDuplicateFieldIsRejected(t *testing.T) {
	planner := newFieldPlanner(t, weaveConfig())
	if err := planner.SubmitField(impl.Field{Frame: 0, Parity: impl.ParityTop, Motion: 10, Valid: true}); err != nil {
		t.Fatalf("first top field failed: %v", err)
	}
	if err := planner.SubmitField(impl.Field{Frame: 0, Parity: impl.ParityTop, Motion: 90, Valid: true}); !errors.Is(err, impl.ErrFieldExists) {
		t.Fatalf("duplicate field error = %v, want ErrFieldExists", err)
	}
	if err := planner.SubmitField(impl.Field{Frame: 0, Parity: impl.ParityBottom, Motion: 10, Valid: true}); err != nil {
		t.Fatalf("bottom field failed: %v", err)
	}
	plan, err := planner.PlanFrame(0)
	if err != nil {
		t.Fatalf("PlanFrame(0) failed: %v", err)
	}
	if plan.Motion != 10 {
		t.Fatalf("plan motion = %d, want the first submitted top motion 10", plan.Motion)
	}
}

func TestPlanFrameRequiresBothFields(t *testing.T) {
	planner := newFieldPlanner(t, weaveConfig())
	if _, err := planner.PlanFrame(0); !errors.Is(err, impl.ErrFrameMissing) {
		t.Fatalf("empty frame plan error = %v, want ErrFrameMissing", err)
	}
	if err := planner.SubmitField(impl.Field{Frame: 0, Parity: impl.ParityTop, Motion: 10, Valid: true}); err != nil {
		t.Fatalf("top field failed: %v", err)
	}
	if _, err := planner.PlanFrame(0); !errors.Is(err, impl.ErrFrameMissing) {
		t.Fatalf("half frame plan error = %v, want ErrFrameMissing", err)
	}
}

func TestLowMotionFrameIsWeaved(t *testing.T) {
	planner := newFieldPlanner(t, weaveConfig())
	submitWeaveFrame(t, planner, 0, 10, 12)
	plan, err := planner.PlanFrame(0)
	if err != nil {
		t.Fatalf("PlanFrame(0) failed: %v", err)
	}
	if plan.Mode != impl.ModeWeave || len(plan.Fields) != 2 || plan.Motion != 12 {
		t.Fatalf("plan = %+v, want a two-field weave with motion 12", plan)
	}
	if plan.Reason == "" {
		t.Fatal("weave plan has no reason")
	}
}

func TestHighMotionFrameUsesSingleField(t *testing.T) {
	planner := newFieldPlanner(t, weaveConfig())
	submitWeaveFrame(t, planner, 0, 90, 80)
	plan, err := planner.PlanFrame(0)
	if err != nil {
		t.Fatalf("PlanFrame(0) failed: %v", err)
	}
	if plan.Mode != impl.ModeSingle || len(plan.Fields) != 1 || plan.Motion != 90 {
		t.Fatalf("plan = %+v, want a single-field plan with motion 90", plan)
	}
	if plan.Reason == "" {
		t.Fatal("single plan has no reason")
	}
}

func TestPlanFrameIsIdempotent(t *testing.T) {
	planner := newFieldPlanner(t, weaveConfig())
	submitWeaveFrame(t, planner, 0, 10, 10)
	first, err := planner.PlanFrame(0)
	if err != nil {
		t.Fatalf("first PlanFrame(0) failed: %v", err)
	}
	second, err := planner.PlanFrame(0)
	if err != nil {
		t.Fatalf("second PlanFrame(0) failed: %v", err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("second plan = %+v, want %+v", second, first)
	}
	stats := planner.Stats()
	if stats.Frames != 1 || stats.Weaved != 1 {
		t.Fatalf("stats after repeated plan = %+v, want one planned weave", stats)
	}
}

func TestPlanFrameRequiresIncreasingFrameOrder(t *testing.T) {
	planner := newFieldPlanner(t, weaveConfig())
	submitWeaveFrame(t, planner, 0, 10, 10)
	submitWeaveFrame(t, planner, 1, 10, 10)
	if _, err := planner.PlanFrame(1); !errors.Is(err, impl.ErrFrameOutOfOrder) {
		t.Fatalf("planning frame 1 first error = %v, want ErrFrameOutOfOrder", err)
	}
	if _, err := planner.PlanFrame(0); err != nil {
		t.Fatalf("PlanFrame(0) failed: %v", err)
	}
	if _, err := planner.PlanFrame(1); err != nil {
		t.Fatalf("PlanFrame(1) failed: %v", err)
	}
}

func TestRollingWeaveBudgetFallsBackToSingleField(t *testing.T) {
	cfg := weaveConfig()
	cfg.MaxWeavesPerWindow = 1
	cfg.WindowFrames = 10
	planner := newFieldPlanner(t, cfg)
	for frame := 0; frame < 3; frame++ {
		submitWeaveFrame(t, planner, frame, 10, 10)
	}
	plans := make([]impl.FramePlan, 0, 3)
	for frame := 0; frame < 3; frame++ {
		plan, err := planner.PlanFrame(frame)
		if err != nil {
			t.Fatalf("PlanFrame(%d) failed: %v", frame, err)
		}
		plans = append(plans, plan)
	}
	if plans[0].Mode != impl.ModeWeave {
		t.Fatalf("first plan = %+v, want weave", plans[0])
	}
	if plans[1].Mode != impl.ModeSingle || plans[2].Mode != impl.ModeSingle {
		t.Fatalf("budget plans = %+v, want single-field fallbacks", plans[1:])
	}
	stats := planner.Stats()
	if stats.Weaved != 1 || stats.Single != 2 || stats.BudgetDrops != 2 {
		t.Fatalf("stats = %+v, want one weave, two single and two budget drops", stats)
	}
}

func TestHighMotionDoesNotConsumeWeaveBudget(t *testing.T) {
	cfg := weaveConfig()
	cfg.MaxWeavesPerWindow = 1
	planner := newFieldPlanner(t, cfg)
	submitWeaveFrame(t, planner, 0, 90, 90)
	submitWeaveFrame(t, planner, 1, 10, 10)
	first, err := planner.PlanFrame(0)
	if err != nil {
		t.Fatalf("PlanFrame(0) failed: %v", err)
	}
	second, err := planner.PlanFrame(1)
	if err != nil {
		t.Fatalf("PlanFrame(1) failed: %v", err)
	}
	if first.Mode != impl.ModeSingle || second.Mode != impl.ModeWeave {
		t.Fatalf("plans = %v/%v, want single then weave", first.Mode, second.Mode)
	}
	if got := planner.Stats().BudgetDrops; got != 0 {
		t.Fatalf("BudgetDrops = %d, want 0", got)
	}
}

func TestPlanRangeFailsAtomicallyWhenFrameMissing(t *testing.T) {
	planner := newFieldPlanner(t, weaveConfig())
	submitWeaveFrame(t, planner, 0, 10, 10)
	submitWeaveFrame(t, planner, 1, 10, 10)
	if _, err := planner.PlanRange(0, 2); !errors.Is(err, impl.ErrFrameMissing) {
		t.Fatalf("PlanRange with missing frame error = %v, want ErrFrameMissing", err)
	}
	if got := planner.Stats().Frames; got != 0 {
		t.Fatalf("planned frames after failed range = %d, want 0", got)
	}
	if got := planner.Pending(); got != 2 {
		t.Fatalf("Pending() after failed range = %d, want 2", got)
	}
	if _, err := planner.PlanFrame(0); err != nil {
		t.Fatalf("PlanFrame(0) after failed range failed: %v", err)
	}
}

func TestSnapshotRestorePreservesPlansAndBudgetWindow(t *testing.T) {
	cfg := weaveConfig()
	cfg.MaxWeavesPerWindow = 2
	planner := newFieldPlanner(t, cfg)
	submitWeaveFrame(t, planner, 0, 10, 10)
	submitWeaveFrame(t, planner, 1, 10, 10)
	if _, err := planner.PlanFrame(0); err != nil {
		t.Fatalf("PlanFrame(0) failed: %v", err)
	}
	data, err := planner.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	restored := newFieldPlanner(t, cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() failed: %v", err)
	}
	if restored.Stats() != planner.Stats() || restored.Pending() != planner.Pending() {
		t.Fatalf("restored stats = %+v pending %d, want %+v and %d", restored.Stats(), restored.Pending(), planner.Stats(), planner.Pending())
	}
	originalPlan, err := planner.PlanFrame(1)
	if err != nil {
		t.Fatalf("original PlanFrame(1) failed: %v", err)
	}
	restoredPlan, err := restored.PlanFrame(1)
	if err != nil {
		t.Fatalf("restored PlanFrame(1) failed: %v", err)
	}
	if !reflect.DeepEqual(originalPlan, restoredPlan) {
		t.Fatalf("restored plan = %+v, want %+v", restoredPlan, originalPlan)
	}
	if restoredPlan.Mode != impl.ModeWeave {
		t.Fatalf("restored plan = %+v, want the budget to allow weave", restoredPlan)
	}
}

func TestRestoreRejectsMalformedSnapshotAndKeepsState(t *testing.T) {
	planner := newFieldPlanner(t, weaveConfig())
	submitWeaveFrame(t, planner, 0, 10, 10)
	if _, err := planner.PlanFrame(0); err != nil {
		t.Fatalf("PlanFrame(0) failed: %v", err)
	}
	submitWeaveFrame(t, planner, 1, 10, 10)
	before := planner.Stats()
	if err := planner.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := planner.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if planner.Stats() != before || planner.Pending() != 1 {
		t.Fatalf("state after bad restore = %+v pending %d, want %+v and 1", planner.Stats(), planner.Pending(), before)
	}
	if _, err := planner.PlanFrame(1); err != nil {
		t.Fatalf("PlanFrame(1) after bad restore failed: %v", err)
	}
}
