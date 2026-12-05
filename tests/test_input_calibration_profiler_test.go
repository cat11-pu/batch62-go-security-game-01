package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch62-go-game-other-01"
)

func newProfiler(sampleFrames, maxDeadZone, maxAmplitude int) *impl.InputCalibrationProfiler {
	return impl.NewInputCalibrationProfiler(impl.CalibrationConfig{
		SampleFrames: sampleFrames,
		MaxDeadZone:  maxDeadZone,
		MaxAmplitude: maxAmplitude,
	})
}

func mustBegin(t *testing.T, p *impl.InputCalibrationProfiler, deviceID string) {
	t.Helper()
	if err := p.BeginCalibration(deviceID); err != nil {
		t.Fatalf("BeginCalibration(%q) failed: %v", deviceID, err)
	}
}

func mustSample(t *testing.T, p *impl.InputCalibrationProfiler, deviceID string, x, y int) {
	t.Helper()
	if err := p.AddSample(deviceID, x, y); err != nil {
		t.Fatalf("AddSample(%q, %d, %d) failed: %v", deviceID, x, y, err)
	}
}

func mustFinish(t *testing.T, p *impl.InputCalibrationProfiler, deviceID string) impl.Profile {
	t.Helper()
	profile, err := p.FinishCalibration(deviceID)
	if err != nil {
		t.Fatalf("FinishCalibration(%q) failed: %v", deviceID, err)
	}
	return profile
}

func mustApply(t *testing.T, p *impl.InputCalibrationProfiler, deviceID string, x, y int) (int, int) {
	t.Helper()
	ox, oy, err := p.Apply(deviceID, x, y)
	if err != nil {
		t.Fatalf("Apply(%q, %d, %d) failed: %v", deviceID, x, y, err)
	}
	return ox, oy
}

func TestConfigAndBeginValidation(t *testing.T) {
	p := newProfiler(3, 900, 1000)
	if err := p.BeginCalibration(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank device error = %v, want ErrInvalidRequest", err)
	}
	for name, broken := range map[string]*impl.InputCalibrationProfiler{
		"zero frames":    newProfiler(0, 900, 1000),
		"zero dead zone": newProfiler(3, 0, 1000),
		"zero amplitude": newProfiler(3, 900, 0),
	} {
		if err := broken.BeginCalibration("dev"); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("%s config error = %v, want ErrInvalidRequest", name, err)
		}
	}
	mustBegin(t, p, "dev")
	if err := p.BeginCalibration("dev"); !errors.Is(err, impl.ErrAlreadyCollecting) {
		t.Fatalf("duplicate begin error = %v, want ErrAlreadyCollecting", err)
	}
}

func TestAddSampleAndAbortState(t *testing.T) {
	p := newProfiler(3, 900, 1000)
	if err := p.AddSample("dev", 1, 1); !errors.Is(err, impl.ErrNotCollecting) {
		t.Fatalf("sample before begin error = %v, want ErrNotCollecting", err)
	}
	mustBegin(t, p, "dev")
	mustSample(t, p, "dev", 5, 5)
	if err := p.AbortCalibration("dev"); err != nil {
		t.Fatalf("AbortCalibration failed: %v", err)
	}
	if err := p.AbortCalibration("dev"); !errors.Is(err, impl.ErrNotCollecting) {
		t.Fatalf("second abort error = %v, want ErrNotCollecting", err)
	}
	if _, err := p.FinishCalibration("dev"); !errors.Is(err, impl.ErrNotCollecting) {
		t.Fatalf("finish after abort error = %v, want ErrNotCollecting", err)
	}
	mustBegin(t, p, "dev2")
	mustSample(t, p, "dev2", 5, 5)
	mustSample(t, p, "dev2", 10, 10)
	mustSample(t, p, "dev2", 15, 15)
	if err := p.AddSample("dev2", 20, 20); !errors.Is(err, impl.ErrSampleWindowFull) {
		t.Fatalf("overflow sample error = %v, want ErrSampleWindowFull", err)
	}
	profile := mustFinish(t, p, "dev2")
	if profile.CenterX != 10 || profile.CenterY != 10 || profile.Generation != 1 {
		t.Fatalf("profile = %+v, want center 10,10 generation 1", profile)
	}
}

func TestFinishIncompleteKeepsCollecting(t *testing.T) {
	p := newProfiler(3, 900, 1000)
	mustBegin(t, p, "dev")
	mustSample(t, p, "dev", 10, 10)
	mustSample(t, p, "dev", 20, 30)
	if _, err := p.FinishCalibration("dev"); !errors.Is(err, impl.ErrSampleIncomplete) {
		t.Fatalf("incomplete finish error = %v, want ErrSampleIncomplete", err)
	}
	mustSample(t, p, "dev", 30, 50)
	profile := mustFinish(t, p, "dev")
	if profile.CenterX != 20 || profile.CenterY != 30 {
		t.Fatalf("center = %d,%d, want 20,30", profile.CenterX, profile.CenterY)
	}
	if got := p.Generations("dev"); got != 1 {
		t.Fatalf("generations = %d, want 1", got)
	}
}

func TestCenterRounding(t *testing.T) {
	p := newProfiler(2, 900, 1000)
	mustBegin(t, p, "positive")
	mustSample(t, p, "positive", 1, 1)
	mustSample(t, p, "positive", 2, 2)
	positive := mustFinish(t, p, "positive")
	if positive.CenterX != 2 || positive.CenterY != 2 {
		t.Fatalf("positive center = %d,%d, want 2,2", positive.CenterX, positive.CenterY)
	}
	mustBegin(t, p, "negative")
	mustSample(t, p, "negative", -1, -1)
	mustSample(t, p, "negative", -2, -2)
	negative := mustFinish(t, p, "negative")
	if negative.CenterX != -2 || negative.CenterY != -2 {
		t.Fatalf("negative center = %d,%d, want -2,-2", negative.CenterX, negative.CenterY)
	}
}

func TestFinishInstallsActiveProfile(t *testing.T) {
	p := newProfiler(3, 900, 1000)
	mustBegin(t, p, "dev")
	mustSample(t, p, "dev", 10, 10)
	mustSample(t, p, "dev", 20, 30)
	mustSample(t, p, "dev", 30, 50)
	if _, ok := p.Profile("dev"); ok {
		t.Fatal("profile became visible before the window was committed")
	}
	profile := mustFinish(t, p, "dev")
	active, ok := p.Profile("dev")
	if !ok || active != profile {
		t.Fatalf("active profile = %+v/%v, want %+v", active, ok, profile)
	}
	stats := p.Stats()
	if stats.Devices != 1 || stats.ActiveProfiles != 1 || stats.Samples != 3 || stats.Generations != 1 {
		t.Fatalf("stats = %+v, want one device, three samples and one generation", stats)
	}
}

func TestApplyDeadZoneCurve(t *testing.T) {
	p := newProfiler(3, 900, 1000)
	mustBegin(t, p, "dev")
	mustSample(t, p, "dev", 10, 10)
	mustSample(t, p, "dev", 20, 30)
	mustSample(t, p, "dev", 30, 50)
	mustFinish(t, p, "dev")
	if x, y := mustApply(t, p, "dev", 20, 30); x != 0 || y != 0 {
		t.Fatalf("center output = %d,%d, want 0,0", x, y)
	}
	if x, y := mustApply(t, p, "dev", 70, 30); x != 50 || y != 0 {
		t.Fatalf("positive offset output = %d,%d, want 50,0", x, y)
	}
	if x, y := mustApply(t, p, "dev", -30, 20); x != -50 || y != -10 {
		t.Fatalf("negative offset output = %d,%d, want -50,-10", x, y)
	}
	if _, err := p.SetDeadZone("dev", 100); err != nil {
		t.Fatalf("SetDeadZone failed: %v", err)
	}
	if x, y := mustApply(t, p, "dev", 120, 30); x != 0 || y != 0 {
		t.Fatalf("dead zone edge output = %d,%d, want 0,0", x, y)
	}
	if x, y := mustApply(t, p, "dev", 121, 30); x != 1 || y != 0 {
		t.Fatalf("just outside dead zone output = %d,%d, want 1,0", x, y)
	}
	if x, y := mustApply(t, p, "dev", -81, 30); x != -1 || y != 0 {
		t.Fatalf("negative just outside dead zone output = %d,%d, want -1,0", x, y)
	}
	if x, y := mustApply(t, p, "dev", 20, 180); x != 0 || y != 50 {
		t.Fatalf("vertical output = %d,%d, want 0,50", x, y)
	}
}

func TestApplyClampsToMaxAmplitude(t *testing.T) {
	p := newProfiler(2, 900, 1000)
	mustBegin(t, p, "dev")
	mustSample(t, p, "dev", 0, 0)
	mustSample(t, p, "dev", 0, 0)
	mustFinish(t, p, "dev")
	if x, y := mustApply(t, p, "dev", 1500, 0); x != 1000 || y != 0 {
		t.Fatalf("positive clamp output = %d,%d, want 1000,0", x, y)
	}
	if x, y := mustApply(t, p, "dev", -1500, 0); x != -1000 || y != 0 {
		t.Fatalf("negative clamp output = %d,%d, want -1000,0", x, y)
	}
	if x, y := mustApply(t, p, "dev", 1000, 0); x != 1000 || y != 0 {
		t.Fatalf("boundary output = %d,%d, want 1000,0", x, y)
	}
}

func TestApplyUnknownDevice(t *testing.T) {
	p := newProfiler(2, 900, 1000)
	if _, _, err := p.Apply("ghost", 10, 10); !errors.Is(err, impl.ErrNoProfile) {
		t.Fatalf("unknown apply error = %v, want ErrNoProfile", err)
	}
	mustBegin(t, p, "dev")
	mustSample(t, p, "dev", 0, 0)
	mustSample(t, p, "dev", 0, 0)
	mustFinish(t, p, "dev")
	if x, y := mustApply(t, p, "dev", 10, 10); x != 10 || y != 10 {
		t.Fatalf("known apply output = %d,%d, want 10,10", x, y)
	}
}

func TestBeginKeepsActiveUntilCommit(t *testing.T) {
	p := newProfiler(3, 900, 1000)
	mustBegin(t, p, "dev")
	mustSample(t, p, "dev", 10, 10)
	mustSample(t, p, "dev", 20, 30)
	mustSample(t, p, "dev", 30, 50)
	first := mustFinish(t, p, "dev")
	mustBegin(t, p, "dev")
	mustSample(t, p, "dev", 0, 0)
	mustSample(t, p, "dev", 0, 0)
	mustSample(t, p, "dev", 0, 0)
	active, ok := p.Profile("dev")
	if !ok || active.Generation != first.Generation || active.CenterX != 20 {
		t.Fatalf("active during new window = %+v/%v, want generation %d", active, ok, first.Generation)
	}
	second := mustFinish(t, p, "dev")
	if second.Generation != 2 || second.CenterX != 0 || second.CenterY != 0 {
		t.Fatalf("second profile = %+v, want generation 2 at 0,0", second)
	}
	rolled, err := p.Rollback("dev")
	if err != nil {
		t.Fatalf("Rollback failed: %v", err)
	}
	if rolled.Generation != 1 || rolled.CenterX != 20 || rolled.CenterY != 30 {
		t.Fatalf("rolled profile = %+v, want generation 1 at 20,30", rolled)
	}
}

func TestSetDeadZoneValidation(t *testing.T) {
	p := newProfiler(2, 900, 1000)
	if _, err := p.SetDeadZone("ghost", 100); !errors.Is(err, impl.ErrNoProfile) {
		t.Fatalf("unknown dead zone error = %v, want ErrNoProfile", err)
	}
	mustBegin(t, p, "dev")
	mustSample(t, p, "dev", 10, 10)
	mustSample(t, p, "dev", 20, 30)
	mustFinish(t, p, "dev")
	if _, err := p.SetDeadZone("dev", -1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative dead zone error = %v, want ErrInvalidRequest", err)
	}
	if _, err := p.SetDeadZone("dev", 901); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("dead zone above ceiling error = %v, want ErrInvalidRequest", err)
	}
	profile, err := p.SetDeadZone("dev", 500)
	if err != nil {
		t.Fatalf("SetDeadZone failed: %v", err)
	}
	if profile.Generation != 2 || profile.DeadZone != 500 || profile.CenterX != 15 || profile.CenterY != 20 {
		t.Fatalf("profile after dead zone = %+v, want generation 2 with center 15,20", profile)
	}
	active, ok := p.Profile("dev")
	if !ok || active.DeadZone != 500 {
		t.Fatalf("active profile = %+v/%v, want dead zone 500", active, ok)
	}
}

func TestRollbackOneGeneration(t *testing.T) {
	p := newProfiler(2, 900, 1000)
	mustBegin(t, p, "dev")
	mustSample(t, p, "dev", 10, 10)
	mustSample(t, p, "dev", 20, 30)
	mustFinish(t, p, "dev")
	if _, err := p.SetDeadZone("dev", 300); err != nil {
		t.Fatalf("SetDeadZone failed: %v", err)
	}
	rolled, err := p.Rollback("dev")
	if err != nil {
		t.Fatalf("Rollback failed: %v", err)
	}
	if rolled.Generation != 1 || rolled.DeadZone != 0 {
		t.Fatalf("rolled profile = %+v, want generation 1 without dead zone", rolled)
	}
	if _, err := p.Rollback("dev"); !errors.Is(err, impl.ErrNoPreviousGeneration) {
		t.Fatalf("second rollback error = %v, want ErrNoPreviousGeneration", err)
	}
	active, ok := p.Profile("dev")
	if !ok || active.Generation != 1 {
		t.Fatalf("active after failed rollback = %+v/%v, want generation 1", active, ok)
	}
	if got := p.Generations("dev"); got != 2 {
		t.Fatalf("generations = %d, want 2", got)
	}
}

func TestStatsAcrossDevices(t *testing.T) {
	p := newProfiler(2, 900, 1000)
	for _, id := range []string{"dev-a", "dev-b"} {
		mustBegin(t, p, id)
		mustSample(t, p, id, 1, 1)
		mustSample(t, p, id, 2, 2)
		mustFinish(t, p, id)
	}
	stats := p.Stats()
	if stats.Devices != 2 || stats.ActiveProfiles != 2 || stats.Samples != 4 || stats.Generations != 2 {
		t.Fatalf("stats = %+v, want 2/2/4/2", stats)
	}
	if got := p.Generations("dev-a"); got != 1 {
		t.Fatalf("device generations = %d, want 1", got)
	}
}

func TestSnapshotRestoreProfiler(t *testing.T) {
	p := newProfiler(3, 900, 1000)
	mustBegin(t, p, "dev")
	mustSample(t, p, "dev", 10, 10)
	mustSample(t, p, "dev", 20, 30)
	mustSample(t, p, "dev", 30, 50)
	mustFinish(t, p, "dev")
	if _, err := p.SetDeadZone("dev", 300); err != nil {
		t.Fatalf("SetDeadZone failed: %v", err)
	}
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newProfiler(3, 900, 1000)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	active, ok := restored.Profile("dev")
	if !ok || active.Generation != 2 || active.DeadZone != 300 {
		t.Fatalf("restored active = %+v/%v, want generation 2 dead zone 300", active, ok)
	}
	if got := restored.Generations("dev"); got != 2 {
		t.Fatalf("restored generations = %d, want 2", got)
	}
	rolled, err := restored.Rollback("dev")
	if err != nil {
		t.Fatalf("Rollback after restore failed: %v", err)
	}
	if rolled.Generation != 1 || rolled.DeadZone != 0 {
		t.Fatalf("rolled after restore = %+v, want generation 1 without dead zone", rolled)
	}
	if x, y := mustApply(t, restored, "dev", 400, 30); x != 380 || y != 0 {
		t.Fatalf("apply after rollback = %d,%d, want 380,0", x, y)
	}
}

func TestRestoreRejectsMalformed(t *testing.T) {
	p := newProfiler(2, 900, 1000)
	mustBegin(t, p, "dev")
	mustSample(t, p, "dev", 10, 10)
	mustSample(t, p, "dev", 20, 30)
	mustFinish(t, p, "dev")
	before := p.Stats()
	if err := p.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := p.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after := p.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	active, ok := p.Profile("dev")
	if !ok || active.Generation != 1 || active.CenterX != 15 || active.CenterY != 20 {
		t.Fatalf("active after bad restore = %+v/%v", active, ok)
	}
}

func TestConcurrentApplyDuringGenerationSwap(t *testing.T) {
	p := newProfiler(2, 900, 1000)
	mustBegin(t, p, "dev")
	mustSample(t, p, "dev", 0, 0)
	mustSample(t, p, "dev", 0, 0)
	mustFinish(t, p, "dev")
	mustBegin(t, p, "dev")
	mustSample(t, p, "dev", 100, 50)
	mustSample(t, p, "dev", 100, 50)

	const readers = 12
	var wg sync.WaitGroup
	results := make(chan [2]int, readers)
	errs := make(chan error, readers+1)
	wg.Add(1)
	go func() {
		defer wg.Done()
		if _, err := p.FinishCalibration("dev"); err != nil {
			errs <- err
		}
	}()
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			x, y, err := p.Apply("dev", 400, 30)
			if err != nil {
				errs <- err
				return
			}
			results <- [2]int{x, y}
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent generation swap error = %v, want nil", err)
	}
	count := 0
	for pair := range results {
		count++
		if pair != [2]int{400, 30} && pair != [2]int{300, -20} {
			t.Fatalf("apply saw a mixed generation output %v", pair)
		}
	}
	if count != readers {
		t.Fatalf("apply results = %d, want %d", count, readers)
	}
	if x, y := mustApply(t, p, "dev", 400, 30); x != 300 || y != -20 {
		t.Fatalf("final apply = %d,%d, want 300,-20", x, y)
	}
}
