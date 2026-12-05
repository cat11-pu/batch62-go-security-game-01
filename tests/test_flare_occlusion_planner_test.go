package task

import (
	"errors"
	"math"
	"sync"
	"testing"

	impl "gsb/batch62-go-game-render-06"
)

var flareCamera = impl.Camera{
	Pos:    impl.Vec3{},
	Target: impl.Vec3{Z: -1},
	Up:     impl.Vec3{Y: 1},
	FOVDeg: 90,
	Aspect: 1,
}

func newFlarePlanner(cap int) *impl.FlareOcclusionPlanner {
	return impl.NewFlareOcclusionPlanner(impl.FlareConfig{
		OcclusionOffsets:    []impl.ScreenPoint{{X: -0.1}, {X: 0.1}, {Y: -0.1}, {Y: 0.1}},
		ElementFactors:      []float64{1, 0.75, 0.5, 0.25, 0, -0.5},
		ElementWeights:      []float64{1, 0.8, 0.6, 0.5, 0.4, 0.3},
		MaxElementsPerFrame: cap,
	})
}

func mustFlareCamera(t *testing.T, p *impl.FlareOcclusionPlanner) {
	t.Helper()
	if err := p.SetCamera(flareCamera); err != nil {
		t.Fatalf("SetCamera failed: %v", err)
	}
}

func mustFlareLight(t *testing.T, p *impl.FlareOcclusionPlanner, id string, pos impl.Vec3, base float64) {
	t.Helper()
	if err := p.RegisterLight(impl.LightSpec{ID: id, Pos: pos, BaseIntensity: base}); err != nil {
		t.Fatalf("RegisterLight(%q) failed: %v", id, err)
	}
}

func mustFlareFrame(t *testing.T, p *impl.FlareOcclusionPlanner, frame uint32) {
	t.Helper()
	if err := p.BeginFrame(frame); err != nil {
		t.Fatalf("BeginFrame(%d) failed: %v", frame, err)
	}
}

func TestRegisterLightValidatesAndRemoves(t *testing.T) {
	p := newFlarePlanner(4)
	mustFlareCamera(t, p)
	if err := p.RegisterLight(impl.LightSpec{ID: " "}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank light error = %v, want ErrInvalidRequest", err)
	}
	if err := p.RegisterLight(impl.LightSpec{ID: "l1", Pos: impl.Vec3{X: 1, Z: -2}, BaseIntensity: -1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative intensity error = %v, want ErrInvalidRequest", err)
	}
	mustFlareLight(t, p, "l1", impl.Vec3{X: 1, Z: -2}, 2)
	if err := p.RegisterLight(impl.LightSpec{ID: "l1", Pos: impl.Vec3{X: 1, Z: -2}, BaseIntensity: 2}); !errors.Is(err, impl.ErrLightExists) {
		t.Fatalf("duplicate light error = %v, want ErrLightExists", err)
	}
	if err := p.RemoveLight("ghost"); !errors.Is(err, impl.ErrLightNotFound) {
		t.Fatalf("unknown light remove error = %v, want ErrLightNotFound", err)
	}
	if err := p.RemoveLight("l1"); err != nil {
		t.Fatalf("RemoveLight failed: %v", err)
	}
	if _, err := p.Project("l1"); !errors.Is(err, impl.ErrLightNotFound) {
		t.Fatalf("project removed light error = %v, want ErrLightNotFound", err)
	}
}

func TestSetCameraValidatesGeometry(t *testing.T) {
	p := newFlarePlanner(4)
	bad := []impl.Camera{
		{Pos: impl.Vec3{}, Target: impl.Vec3{Z: -1}, Up: impl.Vec3{Y: 1}, FOVDeg: 0, Aspect: 1},
		{Pos: impl.Vec3{}, Target: impl.Vec3{Z: -1}, Up: impl.Vec3{Y: 1}, FOVDeg: 90, Aspect: 0},
		{Pos: impl.Vec3{}, Target: impl.Vec3{}, Up: impl.Vec3{Y: 1}, FOVDeg: 90, Aspect: 1},
		{Pos: impl.Vec3{}, Target: impl.Vec3{Z: -1}, Up: impl.Vec3{Z: -1}, FOVDeg: 90, Aspect: 1},
	}
	for i, cam := range bad {
		if err := p.SetCamera(cam); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("camera %d error = %v, want ErrInvalidRequest", i, err)
		}
	}
	if err := p.SetCamera(flareCamera); err != nil {
		t.Fatalf("valid camera error = %v, want nil", err)
	}
}

func TestBeginFrameRequiresIncreasingNumbers(t *testing.T) {
	p := newFlarePlanner(4)
	if err := p.BeginFrame(0); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("frame zero error = %v, want ErrFrameOrder", err)
	}
	if err := p.BeginFrame(1); err != nil {
		t.Fatalf("first frame error = %v, want nil", err)
	}
	if err := p.BeginFrame(1); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("repeated frame error = %v, want ErrFrameOrder", err)
	}
	if err := p.BeginFrame(2); err != nil {
		t.Fatalf("second frame error = %v, want nil", err)
	}
	if stats := p.Stats(); stats.LastFrame != 0 {
		t.Fatalf("last committed frame = %d, want zero before a build", stats.LastFrame)
	}
}

func TestProjectComputesScreenAndDepth(t *testing.T) {
	p := newFlarePlanner(4)
	mustFlareCamera(t, p)
	mustFlareLight(t, p, "l1", impl.Vec3{X: 1, Z: -2}, 2)
	proj, err := p.Project("l1")
	if err != nil {
		t.Fatalf("Project failed: %v", err)
	}
	if proj.Kind != impl.FlareOnScreen {
		t.Fatalf("kind = %q, want %q", proj.Kind, impl.FlareOnScreen)
	}
	if math.Abs(proj.Screen.X-0.5) > 1e-9 || math.Abs(proj.Screen.Y) > 1e-9 {
		t.Fatalf("screen = %+v, want (0.5, 0)", proj.Screen)
	}
	if math.Abs(proj.Depth-2) > 1e-9 {
		t.Fatalf("depth = %v, want 2", proj.Depth)
	}
}

func TestProjectRequiresCamera(t *testing.T) {
	p := newFlarePlanner(4)
	mustFlareLight(t, p, "l1", impl.Vec3{X: 1, Z: -2}, 2)
	if _, err := p.Project("l1"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("project without camera error = %v, want ErrInvalidRequest", err)
	}
}

func TestSubmitOcclusionValidatesSamples(t *testing.T) {
	p := newFlarePlanner(4)
	mustFlareCamera(t, p)
	mustFlareLight(t, p, "l1", impl.Vec3{X: 1, Z: -2}, 2)
	mustFlareFrame(t, p, 1)
	if err := p.SubmitOcclusion("l1", []float64{3, 3, 3}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("short sample error = %v, want ErrInvalidRequest", err)
	}
	if err := p.SubmitOcclusion("ghost", []float64{3, 3, 3, 3}); !errors.Is(err, impl.ErrLightNotFound) {
		t.Fatalf("unknown light sample error = %v, want ErrLightNotFound", err)
	}
	if err := p.SubmitOcclusion("l1", []float64{3, 3, 3, 3}); err != nil {
		t.Fatalf("valid sample error = %v, want nil", err)
	}
}

func TestPartialOcclusionScalesIntensity(t *testing.T) {
	p := newFlarePlanner(4)
	mustFlareCamera(t, p)
	mustFlareLight(t, p, "l1", impl.Vec3{X: 1, Z: -2}, 2)
	mustFlareFrame(t, p, 1)
	if err := p.SubmitOcclusion("l1", []float64{1, 1, 3, 3}); err != nil {
		t.Fatalf("SubmitOcclusion failed: %v", err)
	}
	frame, err := p.BuildFrame()
	if err != nil {
		t.Fatalf("BuildFrame failed: %v", err)
	}
	chain := frame.Chains["l1"]
	if len(chain) != 4 {
		t.Fatalf("chain length = %d, want 4", len(chain))
	}
	if math.Abs(chain[0].Intensity-1) > 1e-9 {
		t.Fatalf("head intensity = %v, want 1", chain[0].Intensity)
	}
	if math.Abs(chain[1].Intensity-0.8) > 1e-9 {
		t.Fatalf("second intensity = %v, want 0.8", chain[1].Intensity)
	}
	if math.Abs(chain[0].Screen.X-0.5) > 1e-9 {
		t.Fatalf("head screen x = %v, want 0.5", chain[0].Screen.X)
	}
	if frame.Frame != 1 || frame.TotalElements != 4 {
		t.Fatalf("frame = %+v, want frame 1 with four elements", frame)
	}
}

func TestChainOrdersElementsByAxialDistance(t *testing.T) {
	p := newFlarePlanner(4)
	mustFlareCamera(t, p)
	mustFlareLight(t, p, "l1", impl.Vec3{X: 1, Z: -2}, 2)
	mustFlareFrame(t, p, 1)
	if err := p.SubmitOcclusion("l1", []float64{3, 3, 3, 3}); err != nil {
		t.Fatalf("SubmitOcclusion failed: %v", err)
	}
	frame, err := p.BuildFrame()
	if err != nil {
		t.Fatalf("BuildFrame failed: %v", err)
	}
	chain := frame.Chains["l1"]
	wantDistance := []float64{0, 0.125, 0.25, 0.375}
	wantScreenX := []float64{0.5, 0.375, 0.25, 0.125}
	for i, element := range chain {
		if element.Index != i {
			t.Fatalf("element %d index = %d, want %d", i, element.Index, i)
		}
		if math.Abs(element.AxialDistance-wantDistance[i]) > 1e-9 {
			t.Fatalf("element %d distance = %v, want %v", i, element.AxialDistance, wantDistance[i])
		}
		if math.Abs(element.Screen.X-wantScreenX[i]) > 1e-9 {
			t.Fatalf("element %d screen x = %v, want %v", i, element.Screen.X, wantScreenX[i])
		}
	}
}

func TestElementCapTruncatesTail(t *testing.T) {
	p := newFlarePlanner(2)
	mustFlareCamera(t, p)
	mustFlareLight(t, p, "l1", impl.Vec3{X: 1, Z: -2}, 2)
	mustFlareFrame(t, p, 1)
	if err := p.SubmitOcclusion("l1", []float64{3, 3, 3, 3}); err != nil {
		t.Fatalf("SubmitOcclusion failed: %v", err)
	}
	frame, err := p.BuildFrame()
	if err != nil {
		t.Fatalf("BuildFrame failed: %v", err)
	}
	chain := frame.Chains["l1"]
	if len(chain) != 2 {
		t.Fatalf("capped chain length = %d, want 2", len(chain))
	}
	if chain[0].Index != 0 || chain[1].Index != 1 {
		t.Fatalf("capped indices = %d/%d, want 0/1", chain[0].Index, chain[1].Index)
	}
	if frame.TotalElements != 2 {
		t.Fatalf("total elements = %d, want 2", frame.TotalElements)
	}
}

func TestBuildFrameIsDeterministic(t *testing.T) {
	p := newFlarePlanner(4)
	mustFlareCamera(t, p)
	mustFlareLight(t, p, "l1", impl.Vec3{X: 1, Z: -2}, 2)
	mustFlareFrame(t, p, 1)
	if err := p.SubmitOcclusion("l1", []float64{3, 3, 3, 3}); err != nil {
		t.Fatalf("SubmitOcclusion failed: %v", err)
	}
	first, err := p.BuildFrame()
	if err != nil {
		t.Fatalf("first BuildFrame failed: %v", err)
	}
	second, err := p.BuildFrame()
	if err != nil {
		t.Fatalf("second BuildFrame failed: %v", err)
	}
	if first.Frame != second.Frame || first.TotalElements != second.TotalElements {
		t.Fatalf("frames differ: %+v vs %+v", first, second)
	}
	for i := range first.Chains["l1"] {
		a := first.Chains["l1"][i]
		b := second.Chains["l1"][i]
		if a.Index != b.Index || a.Intensity != b.Intensity || a.Screen != b.Screen {
			t.Fatalf("element %d differs: %+v vs %+v", i, a, b)
		}
	}
}

func TestNewFrameClearsOcclusionSamples(t *testing.T) {
	p := newFlarePlanner(4)
	mustFlareCamera(t, p)
	mustFlareLight(t, p, "l1", impl.Vec3{X: 1, Z: -2}, 2)
	mustFlareFrame(t, p, 1)
	if err := p.SubmitOcclusion("l1", []float64{3, 3, 3, 3}); err != nil {
		t.Fatalf("SubmitOcclusion failed: %v", err)
	}
	if _, err := p.BuildFrame(); err != nil {
		t.Fatalf("BuildFrame failed: %v", err)
	}
	mustFlareFrame(t, p, 2)
	if _, err := p.BuildFrame(); !errors.Is(err, impl.ErrNoOcclusionSamples) {
		t.Fatalf("build without samples error = %v, want ErrNoOcclusionSamples", err)
	}
}

func TestStatsTrackLightsAndFrames(t *testing.T) {
	p := newFlarePlanner(4)
	mustFlareCamera(t, p)
	mustFlareLight(t, p, "l1", impl.Vec3{X: 1, Z: -2}, 2)
	mustFlareLight(t, p, "l2", impl.Vec3{X: -1, Z: -2}, 1)
	mustFlareFrame(t, p, 1)
	if err := p.SubmitOcclusion("l1", []float64{3, 3, 3, 3}); err != nil {
		t.Fatalf("SubmitOcclusion l1 failed: %v", err)
	}
	if err := p.SubmitOcclusion("l2", []float64{3, 3, 3, 3}); err != nil {
		t.Fatalf("SubmitOcclusion l2 failed: %v", err)
	}
	if _, err := p.BuildFrame(); err != nil {
		t.Fatalf("BuildFrame failed: %v", err)
	}
	stats := p.Stats()
	if stats.Lights != 2 || stats.Frames != 1 || stats.LastFrame != 1 || stats.LastElements != 8 {
		t.Fatalf("stats = %+v, want two lights, one frame and eight elements", stats)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	p := newFlarePlanner(4)
	mustFlareCamera(t, p)
	mustFlareLight(t, p, "l1", impl.Vec3{X: 1, Z: -2}, 2)
	mustFlareFrame(t, p, 1)
	if err := p.SubmitOcclusion("l1", []float64{3, 3, 3, 3}); err != nil {
		t.Fatalf("SubmitOcclusion failed: %v", err)
	}
	if _, err := p.BuildFrame(); err != nil {
		t.Fatalf("BuildFrame failed: %v", err)
	}
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newFlarePlanner(4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Stats() != p.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), p.Stats())
	}
	if err := restored.BeginFrame(2); err != nil {
		t.Fatalf("BeginFrame after restore failed: %v", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	p := newFlarePlanner(4)
	mustFlareCamera(t, p)
	mustFlareLight(t, p, "l1", impl.Vec3{X: 1, Z: -2}, 2)
	if err := p.Restore([]byte("not-a-flare-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	proj, err := p.Project("l1")
	if err != nil {
		t.Fatalf("Project after bad restore failed: %v", err)
	}
	if math.Abs(proj.Screen.X-0.5) > 1e-9 {
		t.Fatalf("screen after bad restore = %+v, want x 0.5", proj.Screen)
	}
}

func TestConcurrentProjectionIsConsistent(t *testing.T) {
	p := newFlarePlanner(4)
	mustFlareCamera(t, p)
	mustFlareLight(t, p, "l1", impl.Vec3{X: 1, Z: -2}, 2)
	mustFlareFrame(t, p, 1)
	if err := p.SubmitOcclusion("l1", []float64{3, 3, 3, 3}); err != nil {
		t.Fatalf("SubmitOcclusion failed: %v", err)
	}
	const workers = 16
	var wg sync.WaitGroup
	results := make(chan impl.FlareProjection, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			proj, err := p.Project("l1")
			results <- proj
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent projection error = %v, want nil", err)
		}
	}
	for proj := range results {
		if proj.Kind != impl.FlareOnScreen || math.Abs(proj.Screen.X-0.5) > 1e-9 {
			t.Fatalf("concurrent projection = %+v, want onscreen x 0.5", proj)
		}
	}
}
