package task

import (
	"errors"
	"math"
	"testing"

	impl "gsb/batch62-go-game-dev-01"
)

func newInterpolationArbiter(delay, extrapolation, buffer int, step float64) *impl.SnapshotInterpolationArbiter {
	return impl.NewSnapshotInterpolationArbiter(impl.InterpolationConfig{
		RenderDelayTicks:      delay,
		MaxExtrapolationTicks: extrapolation,
		MaxSnapshots:          buffer,
		MaxStepPerTick:        step,
	})
}

func mustSubmitSnapshot(t *testing.T, a *impl.SnapshotInterpolationArbiter, tick int, x, y float64) {
	t.Helper()
	if err := a.SubmitSnapshot(tick, x, y); err != nil {
		t.Fatalf("SubmitSnapshot(%d, %v, %v) failed: %v", tick, x, y, err)
	}
}

func TestSubmitSnapshotValidatesInput(t *testing.T) {
	a := newInterpolationArbiter(0, 3, 8, 100)
	for _, tick := range []int{0, -3} {
		if err := a.SubmitSnapshot(tick, 1, 1); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("tick %d error = %v, want ErrInvalidSnapshot", tick, err)
		}
	}
	if err := a.SubmitSnapshot(1, math.NaN(), 1); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("NaN error = %v, want ErrInvalidSnapshot", err)
	}
	if err := a.SubmitSnapshot(1, 1, math.Inf(1)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Inf error = %v, want ErrInvalidSnapshot", err)
	}
	if err := a.SubmitSnapshot(1, 1, 1); err != nil {
		t.Fatalf("valid snapshot failed: %v", err)
	}
	if got := a.Buffered(); got != 1 {
		t.Fatalf("buffered = %d, want 1", got)
	}
}

func TestSubmitSnapshotStoresMonotonicTicks(t *testing.T) {
	a := newInterpolationArbiter(0, 3, 8, 100)
	mustSubmitSnapshot(t, a, 10, 1, 2)
	latest, ok := a.Latest()
	if !ok || latest.Tick != 10 || latest.X != 1 || latest.Y != 2 {
		t.Fatalf("Latest = %+v/%v, want tick 10 at (1,2)", latest, ok)
	}
	mustSubmitSnapshot(t, a, 14, 3, 4)
	latest, ok = a.Latest()
	if !ok || latest.Tick != 14 || latest.X != 3 || latest.Y != 4 {
		t.Fatalf("Latest = %+v/%v, want tick 14 at (3,4)", latest, ok)
	}
	if got := a.Buffered(); got != 2 {
		t.Fatalf("buffered = %d, want 2", got)
	}
	if stats := a.Stats(); stats.Accepted != 2 || stats.Submitted != 2 {
		t.Fatalf("stats = %+v, want two accepted submissions", stats)
	}
}

func TestSubmitSnapshotKeepsFirstForDuplicateTick(t *testing.T) {
	a := newInterpolationArbiter(0, 3, 8, 100)
	mustSubmitSnapshot(t, a, 10, 1, 2)
	if err := a.SubmitSnapshot(10, 9, 9); !errors.Is(err, impl.ErrTickExists) {
		t.Fatalf("duplicate tick error = %v, want ErrTickExists", err)
	}
	latest, ok := a.Latest()
	if !ok || latest.X != 1 || latest.Y != 2 {
		t.Fatalf("Latest = %+v/%v, want the first position (1,2)", latest, ok)
	}
	if got := a.Buffered(); got != 1 {
		t.Fatalf("buffered = %d, want 1", got)
	}
	if stats := a.Stats(); stats.Dropped != 1 {
		t.Fatalf("dropped = %d, want 1", stats.Dropped)
	}
}

func TestSubmitSnapshotRejectsRegression(t *testing.T) {
	a := newInterpolationArbiter(0, 3, 8, 100)
	mustSubmitSnapshot(t, a, 10, 1, 1)
	mustSubmitSnapshot(t, a, 14, 2, 2)
	if err := a.SubmitSnapshot(12, 5, 5); !errors.Is(err, impl.ErrTickRegression) {
		t.Fatalf("regressed tick error = %v, want ErrTickRegression", err)
	}
	if got := a.Buffered(); got != 2 {
		t.Fatalf("buffered = %d, want 2", got)
	}
	latest, ok := a.Latest()
	if !ok || latest.Tick != 14 {
		t.Fatalf("Latest = %+v/%v, want tick 14", latest, ok)
	}
}

func TestSubmitSnapshotEnforcesBufferBudget(t *testing.T) {
	a := newInterpolationArbiter(0, 3, 2, 100)
	mustSubmitSnapshot(t, a, 1, 1, 1)
	mustSubmitSnapshot(t, a, 2, 2, 2)
	if err := a.SubmitSnapshot(3, 3, 3); !errors.Is(err, impl.ErrBufferBudget) {
		t.Fatalf("over-budget error = %v, want ErrBufferBudget", err)
	}
	if got := a.Buffered(); got != 2 {
		t.Fatalf("buffered = %d, want 2", got)
	}
	if stats := a.Stats(); stats.Rejected != 1 {
		t.Fatalf("rejected = %d, want 1", stats.Rejected)
	}
	if err := a.Reset(); err != nil {
		t.Fatalf("Reset failed: %v", err)
	}
	if got := a.Buffered(); got != 0 {
		t.Fatalf("buffered after reset = %d, want 0", got)
	}
	if _, ok := a.Latest(); ok {
		t.Fatal("Latest reported a snapshot after reset")
	}
}

func TestSampleRequiresBufferedSnapshot(t *testing.T) {
	a := newInterpolationArbiter(0, 3, 8, 100)
	if _, err := a.SampleAt(5); !errors.Is(err, impl.ErrNoSnapshot) {
		t.Fatalf("empty sample error = %v, want ErrNoSnapshot", err)
	}
	if stats := a.Stats(); stats.Samples != 0 {
		t.Fatalf("samples = %d, want 0", stats.Samples)
	}
}

func TestSampleClampsBeforeFirstSnapshot(t *testing.T) {
	a := newInterpolationArbiter(0, 3, 8, 100)
	mustSubmitSnapshot(t, a, 10, 5, 6)
	sample, err := a.SampleAt(3)
	if err != nil {
		t.Fatalf("SampleAt failed: %v", err)
	}
	if sample.X != 5 || sample.Y != 6 || sample.Tick != 3 || sample.Mode != "clamped" {
		t.Fatalf("sample = %+v, want clamped position (5,6) at sample tick 3", sample)
	}
	if sample.SourceTick != 10 {
		t.Fatalf("source tick = %d, want 10", sample.SourceTick)
	}
}

func TestSampleHonoursRenderDelay(t *testing.T) {
	a := newInterpolationArbiter(2, 3, 8, 100)
	mustSubmitSnapshot(t, a, 10, 1, 1)
	mustSubmitSnapshot(t, a, 12, 3, 3)
	sample, err := a.SampleAt(12)
	if err != nil {
		t.Fatalf("SampleAt failed: %v", err)
	}
	if sample.Tick != 10 || sample.X != 1 || sample.Y != 1 || sample.Mode != "exact" {
		t.Fatalf("sample = %+v, want exact position at tick 10", sample)
	}
}

func TestSampleInterpolatesBetweenSnapshots(t *testing.T) {
	a := newInterpolationArbiter(2, 3, 8, 100)
	mustSubmitSnapshot(t, a, 10, 0, 0)
	mustSubmitSnapshot(t, a, 14, 40, 80)
	sample, err := a.SampleAt(14)
	if err != nil {
		t.Fatalf("SampleAt failed: %v", err)
	}
	if sample.Tick != 12 || sample.X != 20 || sample.Y != 40 || sample.Mode != "interpolated" {
		t.Fatalf("sample = %+v, want interpolated midpoint at tick 12", sample)
	}
	if sample.SourceTick != 10 {
		t.Fatalf("source tick = %d, want 10", sample.SourceTick)
	}
}

func TestSampleExtrapolatesWithinBudget(t *testing.T) {
	a := newInterpolationArbiter(0, 3, 8, 100)
	mustSubmitSnapshot(t, a, 10, 0, 0)
	mustSubmitSnapshot(t, a, 12, 10, 0)
	sample, err := a.SampleAt(13)
	if err != nil {
		t.Fatalf("SampleAt failed: %v", err)
	}
	if sample.Mode != "extrapolated" || sample.X != 15 || sample.Y != 0 {
		t.Fatalf("sample = %+v, want extrapolated position (15,0)", sample)
	}
	if stats := a.Stats(); stats.Extrapolated != 1 {
		t.Fatalf("extrapolated = %d, want 1", stats.Extrapolated)
	}
}

func TestSampleFreezesAfterExtrapolationBudget(t *testing.T) {
	a := newInterpolationArbiter(0, 3, 8, 100)
	mustSubmitSnapshot(t, a, 10, 0, 0)
	mustSubmitSnapshot(t, a, 12, 10, 0)
	sample, err := a.SampleAt(16)
	if err != nil {
		t.Fatalf("SampleAt failed: %v", err)
	}
	if sample.Mode != "frozen" || sample.X != 25 {
		t.Fatalf("sample = %+v, want frozen position 25", sample)
	}
	later, err := a.SampleAt(20)
	if err != nil {
		t.Fatalf("second SampleAt failed: %v", err)
	}
	if later.Mode != "frozen" || later.X != 25 {
		t.Fatalf("later sample = %+v, want frozen position 25", later)
	}
}

func TestAdvanceRenderMovesOneFramePerCall(t *testing.T) {
	a := newInterpolationArbiter(0, 3, 8, 100)
	mustSubmitSnapshot(t, a, 1, 10, 10)
	mustSubmitSnapshot(t, a, 2, 20, 20)
	first, err := a.AdvanceRender()
	if err != nil {
		t.Fatalf("first AdvanceRender failed: %v", err)
	}
	if first.Tick != 1 || first.X != 10 || first.Mode != "exact" {
		t.Fatalf("first sample = %+v, want exact tick 1", first)
	}
	second, err := a.AdvanceRender()
	if err != nil {
		t.Fatalf("second AdvanceRender failed: %v", err)
	}
	if second.Tick != 2 || second.X != 20 || second.Mode != "exact" {
		t.Fatalf("second sample = %+v, want exact tick 2", second)
	}
}

func TestStatsCountsSubmissionsAndSamples(t *testing.T) {
	a := newInterpolationArbiter(0, 3, 8, 100)
	mustSubmitSnapshot(t, a, 1, 1, 1)
	mustSubmitSnapshot(t, a, 2, 2, 2)
	if err := a.SubmitSnapshot(2, 9, 9); !errors.Is(err, impl.ErrTickExists) {
		t.Fatalf("duplicate error = %v, want ErrTickExists", err)
	}
	if err := a.SubmitSnapshot(0, 0, 0); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("invalid error = %v, want ErrInvalidSnapshot", err)
	}
	if _, err := a.SampleAt(2); err != nil {
		t.Fatalf("SampleAt failed: %v", err)
	}
	stats := a.Stats()
	if stats.Submitted != 4 || stats.Accepted != 2 || stats.Dropped != 1 || stats.Rejected != 1 || stats.Samples != 1 {
		t.Fatalf("stats = %+v, want 4 submitted, 2 accepted, 1 dropped, 1 rejected, 1 sample", stats)
	}
}

func TestExportRestoreRoundTripsFrozenState(t *testing.T) {
	a := newInterpolationArbiter(0, 3, 8, 100)
	mustSubmitSnapshot(t, a, 10, 0, 0)
	mustSubmitSnapshot(t, a, 12, 10, 0)
	before, err := a.SampleAt(18)
	if err != nil {
		t.Fatalf("SampleAt failed: %v", err)
	}
	data, err := a.Export()
	if err != nil {
		t.Fatalf("Export failed: %v", err)
	}
	restored := newInterpolationArbiter(0, 3, 8, 100)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Buffered(); got != a.Buffered() {
		t.Fatalf("restored buffered = %d, want %d", got, a.Buffered())
	}
	if restored.Stats() != a.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), a.Stats())
	}
	after, err := restored.SampleAt(18)
	if err != nil {
		t.Fatalf("restored SampleAt failed: %v", err)
	}
	if after != before {
		t.Fatalf("restored sample = %+v, want %+v", after, before)
	}
}

func TestRestoreRejectsMalformedDataAndKeepsState(t *testing.T) {
	a := newInterpolationArbiter(0, 3, 8, 100)
	mustSubmitSnapshot(t, a, 5, 7, 8)
	if err := a.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if got := a.Buffered(); got != 1 {
		t.Fatalf("buffered after failed restore = %d, want 1", got)
	}
	sample, err := a.SampleAt(5)
	if err != nil || sample.X != 7 || sample.Y != 8 {
		t.Fatalf("sample after failed restore = %+v/%v, want position (7,8)", sample, err)
	}
}
