package task

import (
	"errors"
	"math"
	"testing"

	impl "gsb/batch62-go-game-dev-02"
)

func newProjectileArbiter(speed, turn, radius float64, pierce, lifetime, budget int) *impl.HomingProjectileArbiter {
	return impl.NewHomingProjectileArbiter(impl.ProjectileConfig{
		Speed:            speed,
		MaxTurnPerTick:   turn,
		HitRadius:        radius,
		MaxPierce:        pierce,
		MaxLifetimeTicks: lifetime,
		MaxProjectiles:   budget,
	})
}

func mustTarget(t *testing.T, a *impl.HomingProjectileArbiter, id string, x, y float64) {
	t.Helper()
	if err := a.RegisterTarget(id, x, y); err != nil {
		t.Fatalf("RegisterTarget(%q, %v, %v) failed: %v", id, x, y, err)
	}
}

func mustLaunch(t *testing.T, a *impl.HomingProjectileArbiter, spec impl.ProjectileSpec) impl.HomingProjectile {
	t.Helper()
	p, err := a.Launch(spec)
	if err != nil {
		t.Fatalf("Launch(%+v) failed: %v", spec, err)
	}
	return p
}

func TestRegisterTargetValidatesAndRejectsDuplicates(t *testing.T) {
	a := newProjectileArbiter(10, 0.5, 1, 0, 5, 8)
	if err := a.RegisterTarget("", 0, 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank target error = %v, want ErrInvalidRequest", err)
	}
	if err := a.RegisterTarget("t1", math.NaN(), 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("NaN target error = %v, want ErrInvalidRequest", err)
	}
	mustTarget(t, a, "t1", 1, 2)
	if err := a.RegisterTarget("t1", 9, 9); !errors.Is(err, impl.ErrTargetExists) {
		t.Fatalf("duplicate target error = %v, want ErrTargetExists", err)
	}
	target, ok := a.Target("t1")
	if !ok || target.X != 1 || target.Y != 2 || !target.Alive {
		t.Fatalf("Target = %+v/%v, want alive target at (1,2)", target, ok)
	}
	if err := a.SetTargetPosition("ghost", 0, 0); !errors.Is(err, impl.ErrTargetUnknown) {
		t.Fatalf("unknown target move error = %v, want ErrTargetUnknown", err)
	}
	if err := a.RemoveTarget("ghost"); !errors.Is(err, impl.ErrTargetUnknown) {
		t.Fatalf("unknown target remove error = %v, want ErrTargetUnknown", err)
	}
}

func TestTargetPositionAndAliveUpdates(t *testing.T) {
	a := newProjectileArbiter(10, 0.5, 1, 0, 5, 8)
	mustTarget(t, a, "t1", 0, 0)
	if err := a.SetTargetPosition("t1", 5, 6); err != nil {
		t.Fatalf("SetTargetPosition failed: %v", err)
	}
	if err := a.SetTargetAlive("t1", false); err != nil {
		t.Fatalf("SetTargetAlive failed: %v", err)
	}
	target, ok := a.Target("t1")
	if !ok || target.X != 5 || target.Y != 6 || target.Alive {
		t.Fatalf("Target = %+v/%v, want dead target at (5,6)", target, ok)
	}
	mustTarget(t, a, "t2", 7, 8)
	if err := a.RemoveTarget("t2"); err != nil {
		t.Fatalf("RemoveTarget failed: %v", err)
	}
	if _, ok := a.Target("t2"); ok {
		t.Fatal("removed target is still registered")
	}
}

func TestLaunchValidatesSpec(t *testing.T) {
	a := newProjectileArbiter(10, 0.5, 1, 0, 5, 8)
	mustTarget(t, a, "t1", 10, 0)
	if _, err := a.Launch(impl.ProjectileSpec{ID: "", TargetID: "t1"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank projectile error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.Launch(impl.ProjectileSpec{ID: "p1", TargetID: "ghost"}); !errors.Is(err, impl.ErrTargetUnknown) {
		t.Fatalf("unknown target launch error = %v, want ErrTargetUnknown", err)
	}
	if _, err := a.Launch(impl.ProjectileSpec{ID: "p1", TargetID: "t1", Angle: math.NaN()}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("NaN angle error = %v, want ErrInvalidRequest", err)
	}
	mustLaunch(t, a, impl.ProjectileSpec{ID: "p1", TargetID: "t1", Angle: 0})
	if _, err := a.Launch(impl.ProjectileSpec{ID: "p1", TargetID: "t1", Angle: 1}); !errors.Is(err, impl.ErrProjectileExists) {
		t.Fatalf("duplicate projectile error = %v, want ErrProjectileExists", err)
	}
	if p, ok := a.Projectile("p1"); !ok || p.State != "homing" {
		t.Fatalf("Projectile = %+v/%v, want a homing projectile", p, ok)
	}
}

func TestLaunchEnforcesProjectileBudget(t *testing.T) {
	a := newProjectileArbiter(10, 0.5, 1, 0, 5, 1)
	mustTarget(t, a, "t1", 100, 0)
	mustLaunch(t, a, impl.ProjectileSpec{ID: "p1", TargetID: "t1"})
	if _, err := a.Launch(impl.ProjectileSpec{ID: "p2", TargetID: "t1"}); !errors.Is(err, impl.ErrProjectileBudget) {
		t.Fatalf("over-budget launch error = %v, want ErrProjectileBudget", err)
	}
	if _, ok := a.Projectile("p2"); ok {
		t.Fatal("over-budget projectile was stored")
	}
}

func TestStepTurnsWithinMaxTurnBudget(t *testing.T) {
	a := newProjectileArbiter(10, 0.5, 1, 0, 5, 8)
	mustTarget(t, a, "t1", 0, 100)
	mustLaunch(t, a, impl.ProjectileSpec{ID: "p1", TargetID: "t1", Angle: 0})
	if _, err := a.Step(); err != nil {
		t.Fatalf("Step failed: %v", err)
	}
	p, ok := a.Projectile("p1")
	if !ok {
		t.Fatal("projectile disappeared after one step")
	}
	if math.Abs(p.Angle-0.5) > 1e-9 {
		t.Fatalf("angle = %v, want the turn bound 0.5", p.Angle)
	}
	if math.Abs(p.X-10*math.Cos(0.5)) > 1e-9 || math.Abs(p.Y-10*math.Sin(0.5)) > 1e-9 {
		t.Fatalf("position = (%v,%v), want movement along the clamped heading", p.X, p.Y)
	}
}

func TestStepMovesAtConfiguredSpeed(t *testing.T) {
	a := newProjectileArbiter(10, 0.5, 1, 0, 5, 8)
	mustTarget(t, a, "t1", 1000, 0)
	mustLaunch(t, a, impl.ProjectileSpec{ID: "p1", TargetID: "t1", Angle: 0})
	if _, err := a.Step(); err != nil {
		t.Fatalf("Step failed: %v", err)
	}
	p, _ := a.Projectile("p1")
	if math.Abs(p.X-10) > 1e-9 || math.Abs(p.Y) > 1e-9 {
		t.Fatalf("position = (%v,%v), want (10,0)", p.X, p.Y)
	}
}

func TestStepHitsTargetAndRetires(t *testing.T) {
	a := newProjectileArbiter(10, 0.5, 2, 0, 5, 8)
	mustTarget(t, a, "t1", 15, 0)
	mustLaunch(t, a, impl.ProjectileSpec{ID: "p1", TargetID: "t1", Angle: 0})
	if _, err := a.Step(); err != nil {
		t.Fatalf("first Step failed: %v", err)
	}
	if target, _ := a.Target("t1"); !target.Alive {
		t.Fatal("target was hit before the projectile reached it")
	}
	report, err := a.Step()
	if err != nil {
		t.Fatalf("second Step failed: %v", err)
	}
	if len(report.Hits) != 1 || report.Hits[0].TargetID != "t1" || report.Hits[0].Tick != 2 {
		t.Fatalf("hits = %+v, want one hit on t1 at tick 2", report.Hits)
	}
	target, _ := a.Target("t1")
	if target.Alive {
		t.Fatal("hit target is still alive")
	}
	p, _ := a.Projectile("p1")
	if p.State != "retired" {
		t.Fatalf("projectile state = %q, want retired", p.State)
	}
	stats := a.Stats()
	if stats.Hits != 1 || stats.Kills != 1 || stats.Retired != 1 {
		t.Fatalf("stats = %+v, want one hit, one kill and one retirement", stats)
	}
}

func TestStepKeepsFlyingAfterPierceConsumed(t *testing.T) {
	a := newProjectileArbiter(10, 0.5, 2, 1, 5, 8)
	mustTarget(t, a, "t1", 15, 0)
	mustLaunch(t, a, impl.ProjectileSpec{ID: "p1", TargetID: "t1", Angle: 0})
	if _, err := a.Step(); err != nil {
		t.Fatalf("first Step failed: %v", err)
	}
	report, err := a.Step()
	if err != nil {
		t.Fatalf("second Step failed: %v", err)
	}
	if len(report.Hits) != 1 {
		t.Fatalf("hits = %+v, want one hit", report.Hits)
	}
	p, _ := a.Projectile("p1")
	if p.State == "retired" {
		t.Fatal("projectile retired although one pierce remained")
	}
	if p.PiercesLeft != 0 {
		t.Fatalf("pierces left = %d, want 0", p.PiercesLeft)
	}
}

func TestStepTargetDownBecomesInertial(t *testing.T) {
	a := newProjectileArbiter(10, 0.5, 2, 0, 5, 8)
	mustTarget(t, a, "t1", 0, 100)
	mustLaunch(t, a, impl.ProjectileSpec{ID: "p1", TargetID: "t1", Angle: 0})
	if err := a.SetTargetAlive("t1", false); err != nil {
		t.Fatalf("SetTargetAlive failed: %v", err)
	}
	if _, err := a.Step(); err != nil {
		t.Fatalf("Step failed: %v", err)
	}
	p, _ := a.Projectile("p1")
	if p.State != "inertial" {
		t.Fatalf("state = %q, want inertial", p.State)
	}
	if math.Abs(p.Angle) > 1e-9 {
		t.Fatalf("angle = %v, want the original heading 0", p.Angle)
	}
	if math.Abs(p.X-10) > 1e-9 || math.Abs(p.Y) > 1e-9 {
		t.Fatalf("position = (%v,%v), want (10,0)", p.X, p.Y)
	}
}

func TestStepRetiresAfterLifetime(t *testing.T) {
	a := newProjectileArbiter(10, 0.5, 1, 0, 2, 8)
	mustTarget(t, a, "t1", 1000, 0)
	mustLaunch(t, a, impl.ProjectileSpec{ID: "p1", TargetID: "t1", Angle: 0})
	if _, err := a.Step(); err != nil {
		t.Fatalf("first Step failed: %v", err)
	}
	report, err := a.Step()
	if err != nil {
		t.Fatalf("second Step failed: %v", err)
	}
	if len(report.Retired) != 1 || report.Retired[0] != "p1" {
		t.Fatalf("retired = %+v, want p1", report.Retired)
	}
	p, _ := a.Projectile("p1")
	if p.State != "retired" {
		t.Fatalf("state = %q, want retired", p.State)
	}
	if _, err := a.Step(); err != nil {
		t.Fatalf("third Step failed: %v", err)
	}
	p, _ = a.Projectile("p1")
	if math.Abs(p.X-20) > 1e-9 {
		t.Fatalf("retired projectile moved to %v, want 20", p.X)
	}
}

func TestStepAdvancesTick(t *testing.T) {
	a := newProjectileArbiter(10, 0.5, 1, 0, 5, 8)
	if got := a.Tick(); got != 0 {
		t.Fatalf("initial tick = %d, want 0", got)
	}
	report, err := a.Step()
	if err != nil {
		t.Fatalf("Step failed: %v", err)
	}
	if report.Tick != 1 || a.Tick() != 1 {
		t.Fatalf("tick = %d/%d, want 1", report.Tick, a.Tick())
	}
	if len(report.Hits) != 0 || len(report.Retired) != 0 {
		t.Fatalf("empty report = %+v, want no hits or retirements", report)
	}
	if _, err := a.Step(); err != nil {
		t.Fatalf("second Step failed: %v", err)
	}
	if got := a.Tick(); got != 2 {
		t.Fatalf("tick = %d, want 2", got)
	}
}

func TestStatsCountsLaunchAndRejections(t *testing.T) {
	a := newProjectileArbiter(10, 0.5, 1, 0, 5, 8)
	mustTarget(t, a, "t1", 1000, 0)
	mustLaunch(t, a, impl.ProjectileSpec{ID: "p1", TargetID: "t1"})
	if _, err := a.Launch(impl.ProjectileSpec{ID: "p1", TargetID: "t1"}); !errors.Is(err, impl.ErrProjectileExists) {
		t.Fatalf("duplicate launch error = %v, want ErrProjectileExists", err)
	}
	if _, err := a.Launch(impl.ProjectileSpec{ID: "p2", TargetID: "ghost"}); !errors.Is(err, impl.ErrTargetUnknown) {
		t.Fatalf("unknown target launch error = %v, want ErrTargetUnknown", err)
	}
	stats := a.Stats()
	if stats.Launched != 1 || stats.Active != 1 || stats.Rejected != 2 {
		t.Fatalf("stats = %+v, want one launched, one active and two rejected", stats)
	}
}

func TestExportRestoreRoundTripsTargetsAndProjectiles(t *testing.T) {
	a := newProjectileArbiter(10, 0.5, 1, 0, 5, 8)
	mustTarget(t, a, "t1", 1000, 0)
	mustLaunch(t, a, impl.ProjectileSpec{ID: "p1", TargetID: "t1", Angle: 0})
	if _, err := a.Step(); err != nil {
		t.Fatalf("Step failed: %v", err)
	}
	data, err := a.Export()
	if err != nil {
		t.Fatalf("Export failed: %v", err)
	}
	restored := newProjectileArbiter(10, 0.5, 1, 0, 5, 8)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Tick() != a.Tick() {
		t.Fatalf("restored tick = %d, want %d", restored.Tick(), a.Tick())
	}
	original, _ := a.Projectile("p1")
	copied, ok := restored.Projectile("p1")
	if !ok || copied != original {
		t.Fatalf("restored projectile = %+v/%v, want %+v", copied, ok, original)
	}
	target, ok := restored.Target("t1")
	if !ok || target.X != 1000 || !target.Alive {
		t.Fatalf("restored target = %+v/%v", target, ok)
	}
	if restored.Stats() != a.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), a.Stats())
	}
}

func TestRestoreRejectsMalformedDataAndKeepsState(t *testing.T) {
	a := newProjectileArbiter(10, 0.5, 1, 0, 5, 8)
	mustTarget(t, a, "t1", 1000, 0)
	mustLaunch(t, a, impl.ProjectileSpec{ID: "p1", TargetID: "t1"})
	if err := a.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if p, ok := a.Projectile("p1"); !ok || p.State == "" {
		t.Fatalf("projectile after failed restore = %+v/%v", p, ok)
	}
	if _, ok := a.Target("t1"); !ok {
		t.Fatal("target after failed restore is missing")
	}
}

func TestLaunchAgainstDownedTargetStartsInertial(t *testing.T) {
	a := newProjectileArbiter(10, 0.5, 2, 0, 5, 8)
	mustTarget(t, a, "t1", 0, 100)
	if err := a.SetTargetAlive("t1", false); err != nil {
		t.Fatalf("SetTargetAlive failed: %v", err)
	}
	p := mustLaunch(t, a, impl.ProjectileSpec{ID: "p1", TargetID: "t1", Angle: 0})
	if p.State != "inertial" {
		t.Fatalf("launch state = %q, want inertial", p.State)
	}
	if p.Angle != 0 || p.X != 0 || p.Y != 0 {
		t.Fatalf("projectile = %+v, want the launch position and heading", p)
	}
}
