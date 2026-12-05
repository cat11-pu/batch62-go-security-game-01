package specverify

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch62-go-game-av-04"
)

func specConfig() impl.WeaveConfig {
	return impl.WeaveConfig{
		Order:              impl.OrderTopFirst,
		MotionThreshold:    50,
		CutDelta:           40,
		WindowFrames:       10,
		MaxWeavesPerWindow: 0,
	}
}

func mustNew(t *testing.T, cfg impl.WeaveConfig) *impl.FieldWeavePlanner {
	t.Helper()
	p, err := impl.NewFieldWeavePlanner(cfg)
	if err != nil {
		t.Fatalf("NewFieldWeavePlanner: %v", err)
	}
	return p
}

func submitPair(t *testing.T, p *impl.FieldWeavePlanner, frame, top, bottom int) {
	t.Helper()
	if err := p.SubmitField(impl.Field{Frame: frame, Parity: impl.ParityTop, Motion: top, Valid: true}); err != nil {
		t.Fatalf("submit top f%d: %v", frame, err)
	}
	if err := p.SubmitField(impl.Field{Frame: frame, Parity: impl.ParityBottom, Motion: bottom, Valid: true}); err != nil {
		t.Fatalf("submit bottom f%d: %v", frame, err)
	}
}

func TestSpecBottomFirstKeepsConfiguredLeadingParity(t *testing.T) {
	cfg := specConfig()
	cfg.Order = impl.OrderBottomFirst
	p := mustNew(t, cfg)

	if err := p.SubmitField(impl.Field{Frame: 0, Parity: impl.ParityTop, Motion: 10, Valid: true}); !errors.Is(err, impl.ErrFieldOrder) {
		t.Fatalf("top-first under BottomFirst error = %v, want ErrFieldOrder", err)
	}
	if err := p.SubmitField(impl.Field{Frame: 0, Parity: impl.ParityBottom, Motion: 10, Valid: true}); err != nil {
		t.Fatalf("leading bottom submit: %v", err)
	}
	if err := p.SubmitField(impl.Field{Frame: 0, Parity: impl.ParityTop, Motion: 12, Valid: true}); err != nil {
		t.Fatalf("trailing top submit: %v", err)
	}
	plan, err := p.PlanFrame(0)
	if err != nil {
		t.Fatalf("PlanFrame(0): %v", err)
	}
	if plan.Mode != impl.ModeWeave || !reflect.DeepEqual(plan.Fields, []impl.FieldParity{impl.ParityBottom, impl.ParityTop}) {
		t.Fatalf("weave plan = %+v, want [Bottom Top]", plan)
	}
	if plan.Motion != 12 || plan.Reason != impl.ReasonWeave {
		t.Fatalf("weave plan motion/reason = %d/%q", plan.Motion, plan.Reason)
	}

	if err := p.SubmitField(impl.Field{Frame: 1, Parity: impl.ParityBottom, Motion: 90, Valid: true}); err != nil {
		t.Fatalf("f1 bottom: %v", err)
	}
	if err := p.SubmitField(impl.Field{Frame: 1, Parity: impl.ParityTop, Motion: 80, Valid: true}); err != nil {
		t.Fatalf("f1 top: %v", err)
	}
	single, err := p.PlanFrame(1)
	if err != nil {
		t.Fatalf("PlanFrame(1): %v", err)
	}
	if single.Mode != impl.ModeSingle || !reflect.DeepEqual(single.Fields, []impl.FieldParity{impl.ParityBottom}) {
		t.Fatalf("single plan = %+v, want only leading Bottom", single)
	}
	if single.Motion != 90 || single.Reason != impl.ReasonMotionExceeded {
		t.Fatalf("single = %+v, want motion_exceeded motion 90", single)
	}
}

func TestSpecThresholdAndCutAreStrictBoundaries(t *testing.T) {
	p := mustNew(t, specConfig())
	submitPair(t, p, 0, 50, 10) // max == threshold and gap == CutDelta -> weave
	submitPair(t, p, 1, 5, 45)  // max below threshold, gap == CutDelta -> weave
	submitPair(t, p, 2, 5, 46)  // gap 41 > 40 -> cut

	want := []struct {
		mode   impl.PlanMode
		reason string
		motion int
	}{
		{impl.ModeWeave, impl.ReasonWeave, 50},
		{impl.ModeWeave, impl.ReasonWeave, 45},
		{impl.ModeSingle, impl.ReasonMotionCut, 46},
	}
	for frame, w := range want {
		plan, err := p.PlanFrame(frame)
		if err != nil {
			t.Fatalf("PlanFrame(%d): %v", frame, err)
		}
		if plan.Mode != w.mode || plan.Reason != w.reason || plan.Motion != w.motion {
			t.Fatalf("frame %d plan = %+v, want mode=%d reason=%q motion=%d", frame, plan, w.mode, w.reason, w.motion)
		}
	}
}

func TestSpecCutDecisionIsFrameLocal(t *testing.T) {
	p := mustNew(t, specConfig())
	submitPair(t, p, 0, 5, 46)  // cut inside frame 0 (gap 41 > 40, max 46 <= 50)
	submitPair(t, p, 1, 90, 90) // high motion frame 1
	submitPair(t, p, 2, 10, 10) // calm frame 2 recovers

	plans := make([]impl.FramePlan, 0, 3)
	for frame := 0; frame < 3; frame++ {
		plan, err := p.PlanFrame(frame)
		if err != nil {
			t.Fatalf("PlanFrame(%d): %v", frame, err)
		}
		plans = append(plans, plan)
	}
	if plans[0].Reason != impl.ReasonMotionCut || plans[0].Motion != 46 {
		t.Fatalf("f0 = %+v, want local cut motion 46", plans[0])
	}
	if !reflect.DeepEqual(plans[0].Fields, []impl.FieldParity{impl.ParityTop}) {
		t.Fatalf("f0 fields = %v, want [Top]", plans[0].Fields)
	}
	if plans[1].Reason != impl.ReasonMotionExceeded || plans[1].Motion != 90 {
		t.Fatalf("f1 = %+v, want motion_exceeded 90", plans[1])
	}
	if plans[2].Mode != impl.ModeWeave || plans[2].Reason != impl.ReasonWeave {
		t.Fatalf("f2 = %+v, want weave recovery", plans[2])
	}
}

func TestSpecInvalidFieldDegradesWithMissingReason(t *testing.T) {
	p := mustNew(t, specConfig())
	if err := p.SubmitField(impl.Field{Frame: 0, Parity: impl.ParityTop, Motion: 10, Valid: true}); err != nil {
		t.Fatal(err)
	}
	if err := p.SubmitField(impl.Field{Frame: 0, Parity: impl.ParityBottom, Motion: 10, Valid: false}); err != nil {
		t.Fatal(err)
	}
	plan, err := p.PlanFrame(0)
	if err != nil {
		t.Fatalf("PlanFrame(0): %v", err)
	}
	if plan.Mode != impl.ModeSingle || plan.Reason != impl.ReasonMissingField ||
		!reflect.DeepEqual(plan.Fields, []impl.FieldParity{impl.ParityTop}) {
		t.Fatalf("invalid trailing field plan = %+v, want missing-field single on Top", plan)
	}
	stats := p.Stats()
	if stats.Frames != 1 || stats.Single != 1 || stats.Weaved != 0 || stats.BudgetDrops != 0 {
		t.Fatalf("stats = %+v", stats)
	}

	if err := p.SubmitField(impl.Field{Frame: 1, Parity: impl.ParityTop, Motion: 10, Valid: false}); err != nil {
		t.Fatal(err)
	}
	if err := p.SubmitField(impl.Field{Frame: 1, Parity: impl.ParityBottom, Motion: 20, Valid: true}); err != nil {
		t.Fatal(err)
	}
	plan1, err := p.PlanFrame(1)
	if err != nil {
		t.Fatalf("PlanFrame(1): %v", err)
	}
	if plan1.Reason != impl.ReasonMissingField || plan1.Motion != 20 ||
		!reflect.DeepEqual(plan1.Fields, []impl.FieldParity{impl.ParityTop}) {
		t.Fatalf("invalid leading field plan = %+v, want missing-field single motion 20 Top", plan1)
	}
}

func TestSpecPlanRangeMatchesSequentialAndBudgetsWithinBatch(t *testing.T) {
	cfg := specConfig()
	cfg.MaxWeavesPerWindow = 1

	batch := mustNew(t, cfg)
	seq := mustNew(t, cfg)
	for frame := 0; frame < 4; frame++ {
		submitPair(t, batch, frame, 10, 10)
		submitPair(t, seq, frame, 10, 10)
	}
	rangePlans, err := batch.PlanRange(0, 3)
	if err != nil {
		t.Fatalf("PlanRange: %v", err)
	}
	seqPlans := make([]impl.FramePlan, 0, 4)
	for frame := 0; frame < 4; frame++ {
		plan, err := seq.PlanFrame(frame)
		if err != nil {
			t.Fatalf("seq PlanFrame(%d): %v", frame, err)
		}
		seqPlans = append(seqPlans, plan)
	}
	if !reflect.DeepEqual(rangePlans, seqPlans) {
		t.Fatalf("range plans %+v != sequential %+v", rangePlans, seqPlans)
	}
	wantReasons := []string{impl.ReasonWeave, impl.ReasonBudgetExhausted, impl.ReasonBudgetExhausted, impl.ReasonBudgetExhausted}
	wantModes := []impl.PlanMode{impl.ModeWeave, impl.ModeSingle, impl.ModeSingle, impl.ModeSingle}
	for i, plan := range rangePlans {
		if plan.Reason != wantReasons[i] || plan.Mode != wantModes[i] {
			t.Fatalf("range plan %d = %+v, want mode=%d reason %q", i, plan, wantModes[i], wantReasons[i])
		}
	}
	stats := batch.Stats()
	if stats.Frames != 4 || stats.Weaved != 1 || stats.Single != 3 || stats.BudgetDrops != 3 {
		t.Fatalf("batch stats = %+v", stats)
	}
	if batch.Pending() != 0 {
		t.Fatalf("Pending = %d, want 0", batch.Pending())
	}
	replay, err := batch.PlanFrame(0)
	if err != nil {
		t.Fatalf("replay after range: %v", err)
	}
	if !reflect.DeepEqual(replay, rangePlans[0]) {
		t.Fatalf("replay = %+v, want %+v", replay, rangePlans[0])
	}
	if got := batch.Stats(); got != stats {
		t.Fatalf("stats changed after replay: %+v != %+v", got, stats)
	}
	if _, err := batch.PlanFrame(4); !errors.Is(err, impl.ErrFrameMissing) {
		t.Fatalf("PlanFrame(4) after range error = %v, want ErrFrameMissing", err)
	}
}

func TestSpecPlanRangeFailureIsAtomicAndRecoverable(t *testing.T) {
	p := mustNew(t, specConfig())
	submitPair(t, p, 0, 10, 10)
	submitPair(t, p, 1, 10, 10)
	if err := p.SubmitField(impl.Field{Frame: 2, Parity: impl.ParityTop, Motion: 10, Valid: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.PlanRange(0, 2); !errors.Is(err, impl.ErrFrameMissing) {
		t.Fatalf("range with partial f2 error = %v, want ErrFrameMissing", err)
	}
	if stats := p.Stats(); stats.Frames != 0 {
		t.Fatalf("stats after failed range = %+v, want zero frames", stats)
	}
	if pending := p.Pending(); pending != 2 {
		t.Fatalf("Pending = %d, want 2 complete frames", pending)
	}
	if err := p.SubmitField(impl.Field{Frame: 2, Parity: impl.ParityBottom, Motion: 10, Valid: true}); err != nil {
		t.Fatal(err)
	}
	plans, err := p.PlanRange(0, 2)
	if err != nil {
		t.Fatalf("completed PlanRange: %v", err)
	}
	if len(plans) != 3 || p.Stats().Frames != 3 {
		t.Fatalf("recovered range plans=%d stats=%+v", len(plans), p.Stats())
	}

	q := mustNew(t, specConfig())
	submitPair(t, q, 0, 10, 10)
	submitPair(t, q, 1, 10, 10)
	submitPair(t, q, 2, 10, 10)
	if _, err := q.PlanFrame(0); err != nil {
		t.Fatal(err)
	}
	if _, err := q.PlanRange(0, 2); !errors.Is(err, impl.ErrFrameOutOfOrder) {
		t.Fatalf("range overlapping planned frame error = %v, want ErrFrameOutOfOrder", err)
	}
	if stats := q.Stats(); stats.Frames != 1 || stats.Weaved != 1 {
		t.Fatalf("overlap failure left state %+v", stats)
	}
	if pending := q.Pending(); pending != 2 {
		t.Fatalf("Pending after overlap failure = %d, want 2", pending)
	}
	if _, err := q.PlanRange(1, 2); err != nil {
		t.Fatalf("PlanRange(1,2) after overlap failure: %v", err)
	}
}

func TestSpecSnapshotRoundTripWithPartialFrameAndWindow(t *testing.T) {
	cfg := specConfig()
	cfg.MaxWeavesPerWindow = 2

	original := mustNew(t, cfg)
	submitPair(t, original, 0, 10, 10)
	if _, err := original.PlanFrame(0); err != nil {
		t.Fatal(err)
	}
	submitPair(t, original, 1, 10, 10)
	if err := original.SubmitField(impl.Field{Frame: 2, Parity: impl.ParityTop, Motion: 10, Valid: true}); err != nil {
		t.Fatal(err)
	}

	data, err := original.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	dataAgain, _ := original.Snapshot()
	if string(data) != string(dataAgain) {
		t.Fatal("snapshot bytes are not deterministic for identical state")
	}

	restored := mustNew(t, cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if restored.Stats() != original.Stats() {
		t.Fatalf("restored stats %+v != original %+v", restored.Stats(), original.Stats())
	}
	if restored.Pending() != 1 {
		t.Fatalf("restored Pending = %d, want 1 (only complete f1)", restored.Pending())
	}

	if err := restored.SubmitField(impl.Field{Frame: 2, Parity: impl.ParityBottom, Motion: 10, Valid: true}); err != nil {
		t.Fatalf("completing partial f2 after restore: %v", err)
	}

	origPlan1, err := original.PlanFrame(1)
	if err != nil {
		t.Fatalf("original PlanFrame(1): %v", err)
	}
	restoredPlan1, err := restored.PlanFrame(1)
	if err != nil {
		t.Fatalf("restored PlanFrame(1): %v", err)
	}
	if !reflect.DeepEqual(restoredPlan1, origPlan1) {
		t.Fatalf("restored f1 %+v != original %+v", restoredPlan1, origPlan1)
	}
	if restoredPlan1.Mode != impl.ModeWeave {
		t.Fatalf("f1 after restore = %+v, want weave (window had one slot used)", restoredPlan1)
	}

	plan2, err := restored.PlanFrame(2)
	if err != nil {
		t.Fatalf("restored PlanFrame(2): %v", err)
	}
	if plan2.Reason != impl.ReasonBudgetExhausted || plan2.Mode != impl.ModeSingle {
		t.Fatalf("f2 after restore = %+v, want budget_exhausted single (window [0,1] full at cap 2)", plan2)
	}
}

func TestSpecSnapshotEmptyPlannerRoundTrip(t *testing.T) {
	p := mustNew(t, specConfig())
	data, err := p.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	r := mustNew(t, specConfig())
	if err := r.Restore(data); err != nil {
		t.Fatalf("Restore empty snapshot: %v", err)
	}
	if r.Config() != specConfig() || r.Stats() != (impl.PlannerStats{}) || r.Pending() != 0 {
		t.Fatalf("restored empty state config=%+v stats=%+v pending=%d", r.Config(), r.Stats(), r.Pending())
	}
	if _, err := r.PlanFrame(0); !errors.Is(err, impl.ErrFrameMissing) {
		t.Fatalf("PlanFrame(0) on restored empty = %v, want ErrFrameMissing", err)
	}
}

func TestSpecRestoreRejectsTamperedPayloadWithoutStateChange(t *testing.T) {
	p := mustNew(t, specConfig())
	submitPair(t, p, 0, 10, 10)
	if _, err := p.PlanFrame(0); err != nil {
		t.Fatal(err)
	}
	before := p.Stats()
	data, _ := p.Snapshot()

	tampered := append([]byte(nil), data...)
	tampered[0] = 'X'
	if err := p.Restore(tampered); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("tampered restore error = %v, want ErrBadSnapshot", err)
	}
	if err := p.Restore([]byte(`{"magic":"unknown","version":1}`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("foreign envelope error = %v, want ErrBadSnapshot", err)
	}
	if p.Stats() != before || p.Pending() != 0 {
		t.Fatalf("state changed after bad restore: stats=%+v pending=%d", p.Stats(), p.Pending())
	}
}

func TestSpecResetClearsStateButKeepsConfig(t *testing.T) {
	cfg := impl.WeaveConfig{
		Order:              impl.OrderBottomFirst,
		MotionThreshold:    33,
		CutDelta:           11,
		WindowFrames:       7,
		MaxWeavesPerWindow: 3,
	}
	p := mustNew(t, cfg)
	if err := p.SubmitField(impl.Field{Frame: 0, Parity: impl.ParityBottom, Motion: 10, Valid: true}); err != nil {
		t.Fatalf("submit leading bottom: %v", err)
	}
	if err := p.SubmitField(impl.Field{Frame: 0, Parity: impl.ParityTop, Motion: 10, Valid: true}); err != nil {
		t.Fatalf("submit trailing top: %v", err)
	}
	if _, err := p.PlanFrame(0); err != nil {
		t.Fatal(err)
	}
	p.Reset()
	if p.Config() != cfg {
		t.Fatalf("Config after Reset = %+v, want %+v", p.Config(), cfg)
	}
	if p.Stats() != (impl.PlannerStats{}) || p.Pending() != 0 {
		t.Fatalf("state after Reset stats=%+v pending=%d", p.Stats(), p.Pending())
	}
	if _, err := p.PlanFrame(0); !errors.Is(err, impl.ErrFrameMissing) {
		t.Fatalf("PlanFrame(0) after Reset = %v, want ErrFrameMissing", err)
	}
	if err := p.SubmitField(impl.Field{Frame: 0, Parity: impl.ParityBottom, Motion: 5, Valid: true}); err != nil {
		t.Fatalf("submit leading after reset: %v", err)
	}
}

func TestSpecDeterministicPatternAndReasonSequence(t *testing.T) {
	cfg := impl.WeaveConfig{
		Order:              impl.OrderTopFirst,
		MotionThreshold:    50,
		CutDelta:           40,
		WindowFrames:       5,
		MaxWeavesPerWindow: 2,
	}
	sequence := []struct{ top, bottom int }{
		{10, 10}, {12, 9}, {90, 88}, {8, 47}, {11, 12},
		{10, 10}, {70, 10}, {5, 46}, {10, 10}, {10, 10},
	}

	runSequential := func() []impl.FramePlan {
		p := mustNew(t, cfg)
		plans := make([]impl.FramePlan, 0, len(sequence))
		for frame, input := range sequence {
			submitPair(t, p, frame, input.top, input.bottom)
			plan, err := p.PlanFrame(frame)
			if err != nil {
				t.Fatalf("plan f%d: %v", frame, err)
			}
			plans = append(plans, plan)
		}
		return plans
	}

	first := runSequential()
	second := runSequential()
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("non-deterministic sequences:\n%+v\n%+v", first, second)
	}

	batch := mustNew(t, cfg)
	for frame, input := range sequence {
		submitPair(t, batch, frame, input.top, input.bottom)
	}
	batchPlans, err := batch.PlanRange(0, len(sequence)-1)
	if err != nil {
		t.Fatalf("PlanRange: %v", err)
	}
	if !reflect.DeepEqual(batchPlans, first) {
		t.Fatalf("PlanRange sequence differs from sequential:\n%+v\n%+v", batchPlans, first)
	}

	var modes []impl.PlanMode
	var reasons []string
	for _, plan := range first {
		modes = append(modes, plan.Mode)
		reasons = append(reasons, plan.Reason)
	}
	t.Logf("modes=%v", modes)
	t.Logf("reasons=%v", reasons)
}

func TestSpecRejectedCounterCountsSubmissionRejections(t *testing.T) {
	p := mustNew(t, specConfig())
	bad := []impl.Field{
		{Frame: -1, Parity: impl.ParityTop, Motion: 10, Valid: true},
		{Frame: 0, Parity: impl.FieldParity(9), Motion: 10, Valid: true},
		{Frame: 0, Parity: impl.ParityTop, Motion: 101, Valid: true},
	}
	for _, field := range bad {
		if err := p.SubmitField(field); err == nil {
			t.Fatalf("expected rejection for %+v", field)
		}
	}
	if got := p.Stats().Rejected; got != 3 {
		t.Fatalf("Rejected after bad metadata = %d, want 3", got)
	}
	if err := p.SubmitField(impl.Field{Frame: 0, Parity: impl.ParityTop, Motion: 10, Valid: true}); err != nil {
		t.Fatalf("valid top: %v", err)
	}
	if got := p.Stats().Rejected; got != 3 {
		t.Fatalf("Rejected changed after valid submit: %d", got)
	}
	if err := p.SubmitField(impl.Field{Frame: 0, Parity: impl.ParityTop, Motion: 90, Valid: true}); !errors.Is(err, impl.ErrFieldExists) {
		t.Fatalf("duplicate error = %v, want ErrFieldExists", err)
	}
	if err := p.SubmitField(impl.Field{Frame: 1, Parity: impl.ParityTop, Motion: 10, Valid: true}); !errors.Is(err, impl.ErrFrameOutOfOrder) {
		t.Fatalf("skip error = %v, want ErrFrameOutOfOrder", err)
	}
	if got := p.Stats().Rejected; got != 5 {
		t.Fatalf("Rejected = %d, want 5", got)
	}
	if err := p.SubmitField(impl.Field{Frame: 0, Parity: impl.ParityBottom, Motion: 10, Valid: true}); err != nil {
		t.Fatalf("valid bottom: %v", err)
	}
	if got := p.Stats().Rejected; got != 5 {
		t.Fatalf("Rejected after completing frame = %d, want 5", got)
	}
}
