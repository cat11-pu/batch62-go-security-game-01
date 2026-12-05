package task

import (
	"errors"
	"math"
	"sync"
	"testing"

	impl "gsb/batch62-go-game-render-07"
)

func newIkSolver() *impl.TwoBoneIkSolver {
	return impl.NewTwoBoneIkSolver(impl.IkConfig{
		UpperLen:       1,
		LowerLen:       1,
		IterationLimit: 7,
		Tolerance:      1e-9,
	})
}

func mustIkPole(t *testing.T, s *impl.TwoBoneIkSolver, pole impl.Vec3) {
	t.Helper()
	if err := s.SetPole(pole); err != nil {
		t.Fatalf("SetPole(%+v) failed: %v", pole, err)
	}
}

func mustIkSolve(t *testing.T, s *impl.TwoBoneIkSolver, root, target impl.Vec3) impl.IkPose {
	t.Helper()
	pose, err := s.Solve(root, target)
	if err != nil {
		t.Fatalf("Solve(%+v, %+v) failed: %v", root, target, err)
	}
	return pose
}

func near(a, b, tol float64) bool {
	return math.Abs(a-b) <= tol
}

func nearVec(a, b impl.Vec3, tol float64) bool {
	return near(a.X, b.X, tol) && near(a.Y, b.Y, tol) && near(a.Z, b.Z, tol)
}

func TestInvalidConfigAndMissingPoleRejected(t *testing.T) {
	bad := impl.NewTwoBoneIkSolver(impl.IkConfig{UpperLen: 0, LowerLen: 1, IterationLimit: 4, Tolerance: 1e-9})
	if err := bad.SetPole(impl.Vec3{Z: 1}); err != nil {
		t.Fatalf("SetPole on invalid config failed: %v", err)
	}
	if _, err := bad.Solve(impl.Vec3{}, impl.Vec3{X: 1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("invalid bone length error = %v, want ErrInvalidRequest", err)
	}
	noPole := newIkSolver()
	if _, err := noPole.Solve(impl.Vec3{}, impl.Vec3{X: 1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("missing pole error = %v, want ErrInvalidRequest", err)
	}
}

func TestSetBonesAndIterationLimitValidate(t *testing.T) {
	s := newIkSolver()
	mustIkPole(t, s, impl.Vec3{Z: 1})
	if err := s.SetBones(-1, 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative bone error = %v, want ErrInvalidRequest", err)
	}
	if err := s.SetBones(2, 1); err != nil {
		t.Fatalf("SetBones failed: %v", err)
	}
	if err := s.SetIterationLimit(0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero iteration limit error = %v, want ErrInvalidRequest", err)
	}
	if err := s.SetIterationLimit(3); err != nil {
		t.Fatalf("SetIterationLimit failed: %v", err)
	}
	pose := mustIkSolve(t, s, impl.Vec3{}, impl.Vec3{X: 3})
	if !nearVec(pose.Joint, impl.Vec3{X: 2}, 1e-9) || !nearVec(pose.End, impl.Vec3{X: 3}, 1e-9) {
		t.Fatalf("pose after SetBones = %+v, want joint 2 and end 3 on x", pose)
	}
	if !near(pose.UpperAngle, 0, 1e-9) || !near(pose.LowerAngle, 0, 1e-9) {
		t.Fatalf("straight angles = %v/%v, want zero", pose.UpperAngle, pose.LowerAngle)
	}
}

func TestSetPoleAndFallbackValidate(t *testing.T) {
	s := newIkSolver()
	if err := s.SetPole(impl.Vec3{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero pole error = %v, want ErrInvalidRequest", err)
	}
	if err := s.SetPole(impl.Vec3{Z: 1}); err != nil {
		t.Fatalf("valid pole error = %v, want nil", err)
	}
	if err := s.SetFallbackBend(impl.Vec3{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero fallback error = %v, want ErrInvalidRequest", err)
	}
	if err := s.SetFallbackBend(impl.Vec3{X: 1}); err != nil {
		t.Fatalf("valid fallback error = %v, want nil", err)
	}
}

func TestSolveStraightAtFullReach(t *testing.T) {
	s := newIkSolver()
	mustIkPole(t, s, impl.Vec3{Z: 1})
	pose := mustIkSolve(t, s, impl.Vec3{}, impl.Vec3{X: 2})
	if !nearVec(pose.Joint, impl.Vec3{X: 1}, 1e-9) {
		t.Fatalf("joint = %+v, want (1,0,0)", pose.Joint)
	}
	if !nearVec(pose.End, impl.Vec3{X: 2}, 1e-9) {
		t.Fatalf("end = %+v, want (2,0,0)", pose.End)
	}
	if !near(pose.UpperAngle, 0, 1e-9) || !near(pose.LowerAngle, 0, 1e-9) {
		t.Fatalf("angles = %v/%v, want zero at full reach", pose.UpperAngle, pose.LowerAngle)
	}
	if pose.Clamped {
		t.Fatal("full reach pose reported as clamped")
	}
	if pose.Iterations < 0 || pose.Iterations > 7 {
		t.Fatalf("iterations = %d, want within the configured bound", pose.Iterations)
	}
}

func TestSolveReachableTarget(t *testing.T) {
	s := newIkSolver()
	mustIkPole(t, s, impl.Vec3{Z: 1})
	pose := mustIkSolve(t, s, impl.Vec3{}, impl.Vec3{X: 1})
	if !nearVec(pose.End, impl.Vec3{X: 1}, 1e-6) {
		t.Fatalf("end = %+v, want (1,0,0)", pose.End)
	}
	wantJoint := impl.Vec3{X: 0.5, Z: math.Sqrt(3) / 2}
	if !nearVec(pose.Joint, wantJoint, 1e-6) {
		t.Fatalf("joint = %+v, want %+v", pose.Joint, wantJoint)
	}
	if !near(pose.UpperAngle, math.Pi/3, 1e-6) {
		t.Fatalf("upper angle = %v, want pi/3", pose.UpperAngle)
	}
	if pose.Clamped {
		t.Fatal("reachable pose reported as clamped")
	}
}

func TestBoneLengthsPreserved(t *testing.T) {
	s := newIkSolver()
	mustIkPole(t, s, impl.Vec3{Z: 1})
	target := impl.Vec3{X: 1.2, Y: 0.3}
	pose := mustIkSolve(t, s, impl.Vec3{}, target)
	if !nearVec(pose.End, target, 1e-6) {
		t.Fatalf("end = %+v, want %+v", pose.End, target)
	}
	upper := math.Sqrt(math.Pow(pose.Joint.X-pose.Root.X, 2) + math.Pow(pose.Joint.Y-pose.Root.Y, 2) + math.Pow(pose.Joint.Z-pose.Root.Z, 2))
	lower := math.Sqrt(math.Pow(pose.End.X-pose.Joint.X, 2) + math.Pow(pose.End.Y-pose.Joint.Y, 2) + math.Pow(pose.End.Z-pose.Joint.Z, 2))
	if !near(upper, 1, 1e-6) || !near(lower, 1, 1e-6) {
		t.Fatalf("bone lengths = %v/%v, want 1/1", upper, lower)
	}
}

func TestPoleFlipsBendSide(t *testing.T) {
	s := newIkSolver()
	mustIkPole(t, s, impl.Vec3{Z: 1})
	up := mustIkSolve(t, s, impl.Vec3{}, impl.Vec3{X: 1})
	mustIkPole(t, s, impl.Vec3{Z: -1})
	down := mustIkSolve(t, s, impl.Vec3{}, impl.Vec3{X: 1})
	if !near(up.Joint.Z, math.Sqrt(3)/2, 1e-6) || !near(down.Joint.Z, -math.Sqrt(3)/2, 1e-6) {
		t.Fatalf("joint z = %v/%v, want mirrored bend sides", up.Joint.Z, down.Joint.Z)
	}
	if !near(up.Joint.X, down.Joint.X, 1e-6) {
		t.Fatalf("joint x = %v/%v, want the same axial component", up.Joint.X, down.Joint.X)
	}
	if !nearVec(up.End, down.End, 1e-6) {
		t.Fatalf("end = %+v/%+v, want the same target", up.End, down.End)
	}
}

func TestLowerAngleMatchesBoneDirections(t *testing.T) {
	s := newIkSolver()
	mustIkPole(t, s, impl.Vec3{Z: 1})
	pose := mustIkSolve(t, s, impl.Vec3{}, impl.Vec3{X: 1})
	upper := impl.Vec3{X: pose.Joint.X - pose.Root.X, Y: pose.Joint.Y - pose.Root.Y, Z: pose.Joint.Z - pose.Root.Z}
	lower := impl.Vec3{X: pose.End.X - pose.Joint.X, Y: pose.End.Y - pose.Joint.Y, Z: pose.End.Z - pose.Joint.Z}
	dot := upper.X*lower.X + upper.Y*lower.Y + upper.Z*lower.Z
	den := math.Sqrt(upper.X*upper.X+upper.Y*upper.Y+upper.Z*upper.Z) * math.Sqrt(lower.X*lower.X+lower.Y*lower.Y+lower.Z*lower.Z)
	want := math.Acos(dot / den)
	if !near(pose.LowerAngle, want, 1e-9) {
		t.Fatalf("lower angle = %v, want %v", pose.LowerAngle, want)
	}
	if !near(pose.LowerAngle, 2*math.Pi/3, 1e-6) {
		t.Fatalf("lower angle = %v, want 2pi/3", pose.LowerAngle)
	}
}

func TestIterationLimitRespected(t *testing.T) {
	s := newIkSolver()
	mustIkPole(t, s, impl.Vec3{Z: 1})
	first := mustIkSolve(t, s, impl.Vec3{}, impl.Vec3{X: 1})
	if err := s.SetIterationLimit(1); err != nil {
		t.Fatalf("SetIterationLimit(1) failed: %v", err)
	}
	limited := mustIkSolve(t, s, impl.Vec3{}, impl.Vec3{X: 1})
	if limited.Iterations < 0 || limited.Iterations > 1 {
		t.Fatalf("limited iterations = %d, want at most 1", limited.Iterations)
	}
	if !nearVec(limited.Joint, first.Joint, 1e-9) || !nearVec(limited.End, first.End, 1e-9) {
		t.Fatalf("limited pose = %+v, want %+v", limited, first)
	}
	if !near(limited.UpperAngle, first.UpperAngle, 1e-9) || !near(limited.LowerAngle, first.LowerAngle, 1e-9) {
		t.Fatalf("limited angles = %v/%v, want %v/%v", limited.UpperAngle, limited.LowerAngle, first.UpperAngle, first.LowerAngle)
	}
}

func TestSolveIsDeterministic(t *testing.T) {
	s := newIkSolver()
	mustIkPole(t, s, impl.Vec3{X: 0.2, Z: 1})
	first := mustIkSolve(t, s, impl.Vec3{X: 0.1}, impl.Vec3{X: 1.1, Y: 0.2})
	for i := 0; i < 4; i++ {
		next := mustIkSolve(t, s, impl.Vec3{X: 0.1}, impl.Vec3{X: 1.1, Y: 0.2})
		if !nearVec(next.Joint, first.Joint, 1e-12) || !nearVec(next.End, first.End, 1e-12) {
			t.Fatalf("solve %d pose = %+v, want %+v", i, next, first)
		}
		if next.Iterations != first.Iterations || next.Clamped != first.Clamped {
			t.Fatalf("solve %d flags = %d/%v, want %d/%v", i, next.Iterations, next.Clamped, first.Iterations, first.Clamped)
		}
	}
}

func TestClearTargetResetsPose(t *testing.T) {
	s := newIkSolver()
	mustIkPole(t, s, impl.Vec3{Z: 1})
	mustIkSolve(t, s, impl.Vec3{}, impl.Vec3{X: 1})
	s.ClearTarget()
	if pose := s.Pose(); pose != (impl.IkPose{}) {
		t.Fatalf("pose after clear = %+v, want zero", pose)
	}
}

func TestStatsCountsSolves(t *testing.T) {
	s := newIkSolver()
	mustIkPole(t, s, impl.Vec3{Z: 1})
	for i := 0; i < 3; i++ {
		mustIkSolve(t, s, impl.Vec3{}, impl.Vec3{X: 1})
	}
	stats := s.Stats()
	if stats.Solves != 3 || stats.LastIterations < 0 || stats.Clamped != 0 {
		t.Fatalf("stats = %+v, want three solves and no clamps", stats)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	s := newIkSolver()
	mustIkPole(t, s, impl.Vec3{Z: 1})
	if err := s.SetFallbackBend(impl.Vec3{Y: 1}); err != nil {
		t.Fatalf("SetFallbackBend failed: %v", err)
	}
	first := mustIkSolve(t, s, impl.Vec3{}, impl.Vec3{X: 1})
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newIkSolver()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	pose := restored.Pose()
	if !nearVec(pose.Joint, first.Joint, 1e-9) || !nearVec(pose.End, first.End, 1e-9) {
		t.Fatalf("restored pose = %+v, want %+v", pose, first)
	}
	again := mustIkSolve(t, restored, impl.Vec3{}, impl.Vec3{X: 1})
	if !nearVec(again.Joint, first.Joint, 1e-9) || !nearVec(again.End, first.End, 1e-9) {
		t.Fatalf("solve after restore = %+v, want %+v", again, first)
	}
	if restored.Stats() != s.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), s.Stats())
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	s := newIkSolver()
	mustIkPole(t, s, impl.Vec3{Z: 1})
	first := mustIkSolve(t, s, impl.Vec3{}, impl.Vec3{X: 1})
	if err := s.Restore([]byte("not-an-ik-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if pose := s.Pose(); !nearVec(pose.Joint, first.Joint, 1e-12) || !nearVec(pose.End, first.End, 1e-12) {
		t.Fatalf("pose after bad restore = %+v, want %+v", pose, first)
	}
}

func TestConcurrentSolveIsConsistent(t *testing.T) {
	s := newIkSolver()
	mustIkPole(t, s, impl.Vec3{Z: 1})
	want := mustIkSolve(t, s, impl.Vec3{}, impl.Vec3{X: 1})
	const workers = 32
	var wg sync.WaitGroup
	poses := make(chan impl.IkPose, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			pose, err := s.Solve(impl.Vec3{}, impl.Vec3{X: 1})
			poses <- pose
			errs <- err
		}()
	}
	wg.Wait()
	close(poses)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent solve error = %v, want nil", err)
		}
	}
	for pose := range poses {
		if !nearVec(pose.Joint, want.Joint, 1e-12) || !nearVec(pose.End, want.End, 1e-12) {
			t.Fatalf("concurrent pose = %+v, want %+v", pose, want)
		}
	}
}
