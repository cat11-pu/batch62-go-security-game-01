package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch62-go-game-av-05"
)

func hdrConfig() impl.HdrConfig {
	return impl.HdrConfig{TargetPeakNits: 1000, MinGainPermille: 200}
}

func newHdrMapper(t *testing.T, cfg impl.HdrConfig) *impl.HdrMetadataMapper {
	t.Helper()
	mapper, err := impl.NewHdrMetadataMapper(cfg)
	if err != nil {
		t.Fatalf("NewHdrMetadataMapper() failed: %v", err)
	}
	return mapper
}

func hdrSegment(index, startFrame, frameCount, contentMax int) impl.HdrSegment {
	return impl.HdrSegment{
		Index:            index,
		StartFrame:       startFrame,
		FrameCount:       frameCount,
		HasMetadata:      true,
		MasteringMinNits: 1,
		MasteringMaxNits: contentMax + 400,
		ContentMaxNits:   contentMax,
	}
}

func mustHdrSegment(t *testing.T, mapper *impl.HdrMetadataMapper, segment impl.HdrSegment) {
	t.Helper()
	if err := mapper.RegisterSegment(segment); err != nil {
		t.Fatalf("RegisterSegment(%+v) failed: %v", segment, err)
	}
}

func TestHdrMapperValidatesConfig(t *testing.T) {
	bad := []impl.HdrConfig{
		{TargetPeakNits: 0, MinGainPermille: 200},
		{TargetPeakNits: -1, MinGainPermille: 200},
		{TargetPeakNits: 1000, MinGainPermille: 0},
		{TargetPeakNits: 1000, MinGainPermille: 1001},
	}
	for _, cfg := range bad {
		if _, err := impl.NewHdrMetadataMapper(cfg); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("config %+v error = %v, want ErrInvalidRequest", cfg, err)
		}
	}
	mapper := newHdrMapper(t, hdrConfig())
	if got := mapper.Config(); got != hdrConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, hdrConfig())
	}
}

func TestRegisterSegmentEnforcesContiguousOrder(t *testing.T) {
	mapper := newHdrMapper(t, hdrConfig())
	if err := mapper.RegisterSegment(hdrSegment(2, 0, 10, 800)); !errors.Is(err, impl.ErrSegmentOrder) {
		t.Fatalf("first segment index 2 error = %v, want ErrSegmentOrder", err)
	}
	mustHdrSegment(t, mapper, hdrSegment(0, 0, 10, 800))
	if err := mapper.RegisterSegment(hdrSegment(2, 10, 10, 800)); !errors.Is(err, impl.ErrSegmentOrder) {
		t.Fatalf("skipped index error = %v, want ErrSegmentOrder", err)
	}
	mustHdrSegment(t, mapper, hdrSegment(1, 10, 10, 800))
	if err := mapper.RegisterSegment(hdrSegment(2, 25, 10, 800)); !errors.Is(err, impl.ErrSegmentOrder) {
		t.Fatalf("frame gap error = %v, want ErrSegmentOrder", err)
	}
	mustHdrSegment(t, mapper, hdrSegment(2, 20, 10, 800))
	if got := mapper.Stats().Segments; got != 0 {
		t.Fatalf("Stats().Segments = %d, want 0 before planning", got)
	}
}

func TestRegisterSegmentValidatesMetadata(t *testing.T) {
	mapper := newHdrMapper(t, hdrConfig())
	bad := []impl.HdrSegment{
		{Index: 0, StartFrame: 0, FrameCount: 10, HasMetadata: true, MasteringMinNits: 0, MasteringMaxNits: 1000, ContentMaxNits: 800},
		{Index: 0, StartFrame: 0, FrameCount: 10, HasMetadata: true, MasteringMinNits: 100, MasteringMaxNits: 50, ContentMaxNits: 40},
		{Index: 0, StartFrame: 0, FrameCount: -1, HasMetadata: true, MasteringMinNits: 1, MasteringMaxNits: 1000, ContentMaxNits: 800},
		{Index: 0, StartFrame: 0, FrameCount: 10, HasMetadata: true, MasteringMinNits: 1, MasteringMaxNits: 1000, ContentMaxNits: 0},
		{Index: 0, StartFrame: 0, FrameCount: 10, HasMetadata: true, MasteringMinNits: 1, MasteringMaxNits: 1000, ContentMaxNits: 1200},
	}
	for _, segment := range bad {
		if err := mapper.RegisterSegment(segment); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("segment %+v error = %v, want ErrInvalidRequest", segment, err)
		}
	}
	if _, ok := mapper.Segment(0); ok {
		t.Fatal("rejected segment was stored")
	}
}

func TestPlanSegmentRequiresExistingAndOrder(t *testing.T) {
	mapper := newHdrMapper(t, hdrConfig())
	if _, err := mapper.PlanSegment(0); !errors.Is(err, impl.ErrSegmentMissing) {
		t.Fatalf("planning without segments error = %v, want ErrSegmentMissing", err)
	}
	mustHdrSegment(t, mapper, hdrSegment(0, 0, 10, 800))
	mustHdrSegment(t, mapper, hdrSegment(1, 10, 10, 800))
	if _, err := mapper.PlanSegment(1); !errors.Is(err, impl.ErrSegmentOrder) {
		t.Fatalf("planning segment 1 first error = %v, want ErrSegmentOrder", err)
	}
	if _, err := mapper.PlanSegment(0); err != nil {
		t.Fatalf("PlanSegment(0) failed: %v", err)
	}
	if _, err := mapper.PlanSegment(1); err != nil {
		t.Fatalf("PlanSegment(1) failed: %v", err)
	}
}

func TestTargetAboveContentUsesPassthrough(t *testing.T) {
	mapper := newHdrMapper(t, hdrConfig())
	mustHdrSegment(t, mapper, hdrSegment(0, 0, 10, 800))
	plan, err := mapper.PlanSegment(0)
	if err != nil {
		t.Fatalf("PlanSegment(0) failed: %v", err)
	}
	if plan.Mode != impl.ModePassthrough || plan.GainPermille != 1000 {
		t.Fatalf("plan = %+v, want passthrough at unity gain", plan)
	}
	if plan.TargetPeakNits != 1000 {
		t.Fatalf("plan target peak = %d, want 1000", plan.TargetPeakNits)
	}
	if plan.Reason == "" {
		t.Fatal("passthrough plan has no reason")
	}
}

func TestTargetBelowContentUsesToneMapping(t *testing.T) {
	cfg := hdrConfig()
	cfg.TargetPeakNits = 600
	mapper := newHdrMapper(t, cfg)
	mustHdrSegment(t, mapper, hdrSegment(0, 0, 10, 1200))
	plan, err := mapper.PlanSegment(0)
	if err != nil {
		t.Fatalf("PlanSegment(0) failed: %v", err)
	}
	if plan.Mode != impl.ModeToneMap || plan.GainPermille != 500 {
		t.Fatalf("plan = %+v, want tone mapping with gain 500", plan)
	}
	if plan.TargetPeakNits != 600 {
		t.Fatalf("plan target peak = %d, want 600", plan.TargetPeakNits)
	}
}

func TestGainBelowBudgetFallsBackToSdr(t *testing.T) {
	cfg := hdrConfig()
	cfg.TargetPeakNits = 200
	cfg.MinGainPermille = 250
	mapper := newHdrMapper(t, cfg)
	mustHdrSegment(t, mapper, hdrSegment(0, 0, 10, 2000))
	plan, err := mapper.PlanSegment(0)
	if err != nil {
		t.Fatalf("PlanSegment(0) failed: %v", err)
	}
	if plan.Mode != impl.ModeSdrFallback {
		t.Fatalf("plan = %+v, want the standard dynamic range fallback", plan)
	}
	if plan.Reason == "" {
		t.Fatal("fallback plan has no reason")
	}
}

func TestToneMapOutputStaysUnderTargetPeak(t *testing.T) {
	cfg := hdrConfig()
	cfg.TargetPeakNits = 600
	mapper := newHdrMapper(t, cfg)
	segment := hdrSegment(0, 0, 10, 1200)
	mustHdrSegment(t, mapper, segment)
	plan, err := mapper.PlanSegment(0)
	if err != nil {
		t.Fatalf("PlanSegment(0) failed: %v", err)
	}
	mappedPeak := segment.ContentMaxNits * plan.GainPermille / 1000
	if mappedPeak > plan.TargetPeakNits {
		t.Fatalf("mapped peak = %d, want at most target %d", mappedPeak, plan.TargetPeakNits)
	}
	if mappedPeak != 600 {
		t.Fatalf("mapped peak = %d, want 600 at gain %d", mappedPeak, plan.GainPermille)
	}
}

func TestPlanSegmentIsIdempotent(t *testing.T) {
	mapper := newHdrMapper(t, hdrConfig())
	mustHdrSegment(t, mapper, hdrSegment(0, 0, 10, 800))
	first, err := mapper.PlanSegment(0)
	if err != nil {
		t.Fatalf("first PlanSegment(0) failed: %v", err)
	}
	second, err := mapper.PlanSegment(0)
	if err != nil {
		t.Fatalf("second PlanSegment(0) failed: %v", err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("second plan = %+v, want %+v", second, first)
	}
	stats := mapper.Stats()
	if stats.Segments != 1 || stats.Switches != 0 {
		t.Fatalf("stats after repeated plan = %+v, want one segment and no switch", stats)
	}
}

func TestPlanRangePlansSegmentsInOrder(t *testing.T) {
	mapper := newHdrMapper(t, hdrConfig())
	mustHdrSegment(t, mapper, hdrSegment(0, 0, 10, 800))
	mustHdrSegment(t, mapper, hdrSegment(1, 10, 10, 1200))
	mustHdrSegment(t, mapper, hdrSegment(2, 20, 10, 800))
	plans, err := mapper.PlanRange(0, 2)
	if err != nil {
		t.Fatalf("PlanRange(0, 2) failed: %v", err)
	}
	if len(plans) != 3 {
		t.Fatalf("Plans = %d, want 3", len(plans))
	}
	for i, plan := range plans {
		if plan.Segment != i {
			t.Fatalf("plan %d segment = %d, want %d", i, plan.Segment, i)
		}
	}
	if plans[0].Mode != impl.ModePassthrough || plans[1].Mode != impl.ModeToneMap || plans[2].Mode != impl.ModePassthrough {
		t.Fatalf("modes = %v/%v/%v, want pass/tone/pass", plans[0].Mode, plans[1].Mode, plans[2].Mode)
	}
	if got := mapper.Stats().Segments; got != 3 {
		t.Fatalf("Stats().Segments = %d, want 3", got)
	}
}

func TestPlanRangeFailsAtomicallyWhenSegmentMissing(t *testing.T) {
	mapper := newHdrMapper(t, hdrConfig())
	mustHdrSegment(t, mapper, hdrSegment(0, 0, 10, 800))
	mustHdrSegment(t, mapper, hdrSegment(1, 10, 10, 800))
	if _, err := mapper.PlanRange(0, 2); !errors.Is(err, impl.ErrSegmentMissing) {
		t.Fatalf("PlanRange with missing segment error = %v, want ErrSegmentMissing", err)
	}
	stats := mapper.Stats()
	if stats.Segments != 0 || stats.Passthrough != 0 {
		t.Fatalf("stats after failed range = %+v, want no plans", stats)
	}
	if _, err := mapper.PlanSegment(0); err != nil {
		t.Fatalf("PlanSegment(0) after failed range failed: %v", err)
	}
}

func TestCurrentModeAndSwitchStats(t *testing.T) {
	mapper := newHdrMapper(t, hdrConfig())
	mustHdrSegment(t, mapper, hdrSegment(0, 0, 10, 800))
	mustHdrSegment(t, mapper, hdrSegment(1, 10, 10, 1200))
	mustHdrSegment(t, mapper, hdrSegment(2, 20, 10, 800))
	for index := 0; index < 3; index++ {
		if _, err := mapper.PlanSegment(index); err != nil {
			t.Fatalf("PlanSegment(%d) failed: %v", index, err)
		}
	}
	stats := mapper.Stats()
	if stats.Segments != 3 || stats.Passthrough != 2 || stats.ToneMapped != 1 || stats.Fallback != 0 {
		t.Fatalf("stats = %+v, want pass 2, tone 1, fallback 0", stats)
	}
	if stats.Switches != 2 {
		t.Fatalf("Switches = %d, want 2", stats.Switches)
	}
	if got := mapper.CurrentMode(); got != impl.ModePassthrough {
		t.Fatalf("CurrentMode() = %v, want passthrough", got)
	}
}

func TestSetTargetPeakValidatesAndAppliesBeforePlanning(t *testing.T) {
	mapper := newHdrMapper(t, hdrConfig())
	if err := mapper.SetTargetPeak(0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero target peak error = %v, want ErrInvalidRequest", err)
	}
	if err := mapper.SetTargetPeak(-5); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative target peak error = %v, want ErrInvalidRequest", err)
	}
	if err := mapper.SetTargetPeak(900); err != nil {
		t.Fatalf("SetTargetPeak(900) failed: %v", err)
	}
	if got := mapper.Config().TargetPeakNits; got != 900 {
		t.Fatalf("target peak = %d, want 900", got)
	}
	mustHdrSegment(t, mapper, hdrSegment(0, 0, 10, 800))
	plan, err := mapper.PlanSegment(0)
	if err != nil {
		t.Fatalf("PlanSegment(0) failed: %v", err)
	}
	if plan.Mode != impl.ModePassthrough || plan.TargetPeakNits != 900 {
		t.Fatalf("plan = %+v, want passthrough at target 900", plan)
	}
}

func TestSnapshotRestorePreservesSegmentsPlansAndMode(t *testing.T) {
	cfg := hdrConfig()
	cfg.TargetPeakNits = 600
	mapper := newHdrMapper(t, cfg)
	mustHdrSegment(t, mapper, hdrSegment(0, 0, 10, 1200))
	mustHdrSegment(t, mapper, hdrSegment(1, 10, 10, 800))
	first, err := mapper.PlanSegment(0)
	if err != nil {
		t.Fatalf("PlanSegment(0) failed: %v", err)
	}
	data, err := mapper.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	restored := newHdrMapper(t, cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() failed: %v", err)
	}
	if restored.Stats() != mapper.Stats() || restored.CurrentMode() != first.Mode {
		t.Fatalf("restored state = %+v mode %v, want %+v mode %v", restored.Stats(), restored.CurrentMode(), mapper.Stats(), first.Mode)
	}
	originalPlan, err := mapper.PlanSegment(1)
	if err != nil {
		t.Fatalf("original PlanSegment(1) failed: %v", err)
	}
	restoredPlan, err := restored.PlanSegment(1)
	if err != nil {
		t.Fatalf("restored PlanSegment(1) failed: %v", err)
	}
	if !reflect.DeepEqual(originalPlan, restoredPlan) {
		t.Fatalf("restored plan = %+v, want %+v", restoredPlan, originalPlan)
	}
	if restoredPlan.Mode != impl.ModePassthrough {
		t.Fatalf("restored plan = %+v, want passthrough", restoredPlan)
	}
}

func TestRestoreRejectsMalformedSnapshotAndKeepsState(t *testing.T) {
	mapper := newHdrMapper(t, hdrConfig())
	mustHdrSegment(t, mapper, hdrSegment(0, 0, 10, 800))
	mustHdrSegment(t, mapper, hdrSegment(1, 10, 10, 800))
	first, err := mapper.PlanSegment(0)
	if err != nil {
		t.Fatalf("PlanSegment(0) failed: %v", err)
	}
	before := mapper.Stats()
	if err := mapper.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := mapper.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if mapper.Stats() != before || mapper.CurrentMode() != first.Mode {
		t.Fatalf("state after bad restore = %+v mode %v, want %+v mode %v", mapper.Stats(), mapper.CurrentMode(), before, first.Mode)
	}
	if _, err := mapper.PlanSegment(1); err != nil {
		t.Fatalf("PlanSegment(1) after bad restore failed: %v", err)
	}
}
