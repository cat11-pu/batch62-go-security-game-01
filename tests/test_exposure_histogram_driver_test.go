package task

import (
	"errors"
	"math"
	"sync"
	"testing"

	impl "gsb/batch62-go-game-render-04"
)

func baseExposureConfig() impl.ExposureConfig {
	return impl.ExposureConfig{
		Bins:            4,
		TargetLuminance: 0.5,
		TargetQuantile:  0.5,
		AdaptRate:       1,
		MaxStep:         10,
		MinExposure:     0.25,
		MaxExposure:     8,
		InitialExposure: 1,
	}
}

func newExposureDriver(cfg impl.ExposureConfig) *impl.ExposureHistogramDriver {
	return impl.NewExposureHistogramDriver(cfg)
}

func mustAddSamples(t *testing.T, d *impl.ExposureHistogramDriver, values ...float64) {
	t.Helper()
	if err := d.AddSamples(values); err != nil {
		t.Fatalf("AddSamples failed: %v", err)
	}
}

func mustMeasure(t *testing.T, d *impl.ExposureHistogramDriver, frame int) impl.ExposureState {
	t.Helper()
	state, err := d.Measure(frame)
	if err != nil {
		t.Fatalf("Measure(%d) failed: %v", frame, err)
	}
	return state
}

func nearExposure(t *testing.T, label string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-9 {
		t.Fatalf("%s = %v, want %v", label, got, want)
	}
}

func TestConfigAndInitialState(t *testing.T) {
	cfg := baseExposureConfig()
	d := newExposureDriver(cfg)
	if got := d.Config(); got != cfg {
		t.Fatalf("Config = %+v, want %+v", got, cfg)
	}
	nearExposure(t, "initial exposure", d.Exposure(), cfg.InitialExposure)
	if got := d.SampleCount(); got != 0 {
		t.Fatalf("initial sample count = %d, want 0", got)
	}
	histogram := d.Histogram()
	if len(histogram) != cfg.Bins {
		t.Fatalf("initial histogram has %d bins, want %d", len(histogram), cfg.Bins)
	}
	if got := d.State(); got != (impl.ExposureState{}) {
		t.Fatalf("initial State = %+v, want zero", got)
	}
}

func TestInvalidConfigIsRejected(t *testing.T) {
	bad := baseExposureConfig()
	bad.Bins = 0
	d := newExposureDriver(bad)
	if err := d.AddSample(0.5); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("AddSample with zero bins error = %v, want ErrInvalidConfig", err)
	}
	if _, err := d.Measure(1); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("Measure with zero bins error = %v, want ErrInvalidConfig", err)
	}
	bad = baseExposureConfig()
	bad.MaxStep = 0
	d = newExposureDriver(bad)
	if err := d.AddSample(0.5); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("AddSample with zero step error = %v, want ErrInvalidConfig", err)
	}
	bad = baseExposureConfig()
	bad.MinExposure = 4
	bad.MaxExposure = 2
	d = newExposureDriver(bad)
	if _, err := d.Measure(1); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("Measure with crossed limits error = %v, want ErrInvalidConfig", err)
	}
}

func TestAddSampleValidatesLuminance(t *testing.T) {
	d := newExposureDriver(baseExposureConfig())
	if err := d.AddSample(-0.1); !errors.Is(err, impl.ErrInvalidSample) {
		t.Fatalf("negative sample error = %v, want ErrInvalidSample", err)
	}
	if err := d.AddSample(1.1); !errors.Is(err, impl.ErrInvalidSample) {
		t.Fatalf("sample above one error = %v, want ErrInvalidSample", err)
	}
	if err := d.AddSample(math.NaN()); !errors.Is(err, impl.ErrInvalidSample) {
		t.Fatalf("NaN sample error = %v, want ErrInvalidSample", err)
	}
	if err := d.AddSample(math.Inf(1)); !errors.Is(err, impl.ErrInvalidSample) {
		t.Fatalf("infinite sample error = %v, want ErrInvalidSample", err)
	}
	if got := d.SampleCount(); got != 0 {
		t.Fatalf("sample count after rejected samples = %d, want 0", got)
	}
	if err := d.AddSample(0); err != nil {
		t.Fatalf("zero luminance error = %v, want nil", err)
	}
	if err := d.AddSample(1); err != nil {
		t.Fatalf("full luminance error = %v, want nil", err)
	}
	if got := d.SampleCount(); got != 2 {
		t.Fatalf("sample count = %d, want 2", got)
	}
	histogram := d.Histogram()
	if len(histogram) != 4 || histogram[0] != 1 || histogram[3] != 1 {
		t.Fatalf("histogram = %v, want one sample in the first and last bins", histogram)
	}
}

func TestAddSamplesIsAtomicOnInvalid(t *testing.T) {
	d := newExposureDriver(baseExposureConfig())
	if err := d.AddSamples([]float64{0.1, 2}); !errors.Is(err, impl.ErrInvalidSample) {
		t.Fatalf("batch with invalid sample error = %v, want ErrInvalidSample", err)
	}
	if got := d.SampleCount(); got != 0 {
		t.Fatalf("sample count after rejected batch = %d, want 0", got)
	}
	mustAddSamples(t, d, 0.1, 0.9)
	if got := d.SampleCount(); got != 2 {
		t.Fatalf("sample count after valid batch = %d, want 2", got)
	}
}

func TestClearHistogramResetsSamples(t *testing.T) {
	d := newExposureDriver(baseExposureConfig())
	mustAddSamples(t, d, 0.1, 0.2, 0.3)
	if got := d.SampleCount(); got != 3 {
		t.Fatalf("sample count = %d, want 3", got)
	}
	d.ClearHistogram()
	if got := d.SampleCount(); got != 0 {
		t.Fatalf("sample count after clear = %d, want 0", got)
	}
	for i, count := range d.Histogram() {
		if count != 0 {
			t.Fatalf("bin %d after clear = %d, want 0", i, count)
		}
	}
	nearExposure(t, "exposure after clear", d.Exposure(), 1)
}

func TestMeasureRequiresIncreasingFrames(t *testing.T) {
	d := newExposureDriver(baseExposureConfig())
	mustAddSamples(t, d, 0.1)
	if _, err := d.Measure(0); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("zero frame error = %v, want ErrFrameOrder", err)
	}
	if got := d.SampleCount(); got != 1 {
		t.Fatalf("rejected measure consumed samples, count = %d", got)
	}
	mustMeasure(t, d, 3)
	before := d.Exposure()
	if _, err := d.Measure(2); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("regressed frame error = %v, want ErrFrameOrder", err)
	}
	nearExposure(t, "exposure after rejected frame", d.Exposure(), before)
}

func TestMeasureComputesQuantileMetering(t *testing.T) {
	d := newExposureDriver(baseExposureConfig())
	values := make([]float64, 0, 21)
	for i := 0; i < 10; i++ {
		values = append(values, 0.1)
	}
	for i := 0; i < 11; i++ {
		values = append(values, 0.3)
	}
	mustAddSamples(t, d, values...)
	state := mustMeasure(t, d, 1)
	nearExposure(t, "metered luminance", state.Metered, 0.375)
	nearExposure(t, "target exposure", state.Target, 4.0/3.0)
	nearExposure(t, "exposure", state.Exposure, 4.0/3.0)
	nearExposure(t, "step", state.Step, 1.0/3.0)
	if state.Frame != 1 {
		t.Fatalf("state frame = %d, want 1", state.Frame)
	}
}

func TestAdaptationScalesWithFrameDelta(t *testing.T) {
	cfg := baseExposureConfig()
	cfg.TargetLuminance = 0.25
	cfg.AdaptRate = 0.25
	d := newExposureDriver(cfg)
	mustAddSamples(t, d, 0.1, 0.1, 0.1)
	state := mustMeasure(t, d, 2)
	nearExposure(t, "metered luminance", state.Metered, 0.125)
	nearExposure(t, "target exposure", state.Target, 2)
	nearExposure(t, "step", state.Step, 0.5)
	nearExposure(t, "exposure", state.Exposure, 1.5)
}

func TestStepClampedByMaxStep(t *testing.T) {
	cfg := baseExposureConfig()
	cfg.TargetLuminance = 1
	cfg.MaxStep = 0.5
	d := newExposureDriver(cfg)
	mustAddSamples(t, d, 0.1)
	state := mustMeasure(t, d, 1)
	nearExposure(t, "step", state.Step, 0.5)
	nearExposure(t, "exposure", state.Exposure, 1.5)
	if got := d.Stats().StepClamps; got != 1 {
		t.Fatalf("step clamps = %d, want 1", got)
	}
}

func TestExposureClampedToLimits(t *testing.T) {
	cfg := baseExposureConfig()
	cfg.TargetLuminance = 1
	cfg.MaxExposure = 3
	cfg.InitialExposure = 2.9
	d := newExposureDriver(cfg)
	mustAddSamples(t, d, 0.1)
	state := mustMeasure(t, d, 1)
	nearExposure(t, "exposure", state.Exposure, 3)
	if got := d.Stats().LimitHits; got != 1 {
		t.Fatalf("limit hits = %d, want 1", got)
	}
}

func TestMeasureClearsHistogram(t *testing.T) {
	d := newExposureDriver(baseExposureConfig())
	mustAddSamples(t, d, 0.1, 0.2, 0.3)
	mustMeasure(t, d, 1)
	if got := d.SampleCount(); got != 0 {
		t.Fatalf("sample count after measure = %d, want 0", got)
	}
	for i, count := range d.Histogram() {
		if count != 0 {
			t.Fatalf("bin %d after measure = %d, want 0", i, count)
		}
	}
	if got := d.Stats().Samples; got != 3 {
		t.Fatalf("cumulative samples = %d, want 3", got)
	}
}

func TestStatsCountMeasurements(t *testing.T) {
	d := newExposureDriver(baseExposureConfig())
	mustAddSamples(t, d, 0.1, 0.2)
	mustMeasure(t, d, 1)
	mustAddSamples(t, d, 0.3, 0.4, 0.5)
	mustMeasure(t, d, 2)
	got := d.Stats()
	if got.Frames != 2 || got.Samples != 5 {
		t.Fatalf("stats = %+v, want two frames and five samples", got)
	}
}

func TestSnapshotRestoreResumesFrames(t *testing.T) {
	cfg := baseExposureConfig()
	cfg.TargetLuminance = 0.25
	cfg.AdaptRate = 0.25
	d := newExposureDriver(cfg)
	mustAddSamples(t, d, 0.1, 0.1, 0.1)
	mustMeasure(t, d, 2)
	data, err := d.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newExposureDriver(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	nearExposure(t, "restored exposure", restored.Exposure(), 1.5)
	if got := restored.State(); got.Frame != 2 {
		t.Fatalf("restored frame = %d, want 2", got.Frame)
	}
	mustAddSamples(t, restored, 0.1, 0.1, 0.1)
	state := mustMeasure(t, restored, 5)
	nearExposure(t, "continued step", state.Step, 0.375)
	nearExposure(t, "continued exposure", state.Exposure, 1.875)
	if got := restored.Stats().Frames; got != 2 {
		t.Fatalf("restored frames = %d, want 2", got)
	}
}

func TestRestoreRejectsMalformedAndMismatchedSnapshots(t *testing.T) {
	cfg := baseExposureConfig()
	d := newExposureDriver(cfg)
	mustAddSamples(t, d, 0.1, 0.1, 0.1)
	mustMeasure(t, d, 2)
	data, err := d.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	other := baseExposureConfig()
	other.Bins = 8
	wrong := newExposureDriver(other)
	if err := wrong.Restore(data); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("config mismatch restore error = %v, want ErrBadSnapshot", err)
	}
	if err := d.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := d.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	nearExposure(t, "exposure after bad restore", d.Exposure(), 4)
	if got := d.State().Frame; got != 2 {
		t.Fatalf("frame after bad restore = %d, want 2", got)
	}
}

func TestConcurrentAddSampleCountsAll(t *testing.T) {
	d := newExposureDriver(baseExposureConfig())
	const workers = 50
	const perWorker = 20
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			for j := 0; j < perWorker; j++ {
				if err := d.AddSample(0.1); err != nil {
					errs[slot] = err
					return
				}
			}
		}(i)
	}
	wg.Wait()
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("concurrent AddSample %d failed: %v", i, errs[i])
		}
	}
	if got := d.SampleCount(); got != workers*perWorker {
		t.Fatalf("sample count = %d, want %d", got, workers*perWorker)
	}
	total := 0
	for _, count := range d.Histogram() {
		total += count
	}
	if total != workers*perWorker {
		t.Fatalf("histogram total = %d, want %d", total, workers*perWorker)
	}
}
