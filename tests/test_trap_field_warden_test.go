package task

import (
	"errors"
	"testing"

	impl "gsb/batch62-go-game-dev-03"
)

func newTrapWarden(arm, maxTraps, perOwner, lifetime int) *impl.TrapFieldWarden {
	return impl.NewTrapFieldWarden(impl.TrapConfig{
		ArmFrames:         arm,
		MaxTraps:          maxTraps,
		MaxTrapsPerOwner:  perOwner,
		TrapLifetimeTicks: lifetime,
	})
}

func mustPlaceTrap(t *testing.T, w *impl.TrapFieldWarden, spec impl.TrapSpec) impl.TrapState {
	t.Helper()
	trap, err := w.PlaceTrap(spec)
	if err != nil {
		t.Fatalf("PlaceTrap(%+v) failed: %v", spec, err)
	}
	return trap
}

func mustAdvanceTrapTick(t *testing.T, w *impl.TrapFieldWarden) impl.TrapTickReport {
	t.Helper()
	report, err := w.AdvanceTick()
	if err != nil {
		t.Fatalf("AdvanceTick failed: %v", err)
	}
	return report
}

func TestPlaceTrapValidatesInputAndRejectsDuplicates(t *testing.T) {
	w := newTrapWarden(2, 4, 2, 10)
	if _, err := w.PlaceTrap(impl.TrapSpec{ID: "", OwnerID: "o1", Radius: 5}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank trap error = %v, want ErrInvalidRequest", err)
	}
	if _, err := w.PlaceTrap(impl.TrapSpec{ID: "t1", OwnerID: "o1", Radius: 0}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero radius error = %v, want ErrInvalidRequest", err)
	}
	trap := mustPlaceTrap(t, w, impl.TrapSpec{ID: "t1", OwnerID: "o1", X: 0, Y: 0, Radius: 5})
	if trap.State != "placed" || trap.PlacedTick != 0 || trap.ArmedAtTick != 2 {
		t.Fatalf("placed trap = %+v, want placed with arming at tick 2", trap)
	}
	if _, err := w.PlaceTrap(impl.TrapSpec{ID: "t1", OwnerID: "o1", Radius: 5}); !errors.Is(err, impl.ErrTrapExists) {
		t.Fatalf("duplicate trap error = %v, want ErrTrapExists", err)
	}
	if refunded, err := w.DisarmTrap("ghost"); refunded || !errors.Is(err, impl.ErrTrapUnknown) {
		t.Fatalf("unknown disarm = %v/%v, want false and ErrTrapUnknown", refunded, err)
	}
	if err := w.SetTargetPosition("", 0, 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank target error = %v, want ErrInvalidRequest", err)
	}
}

func TestPlaceTrapEnforcesFieldBudget(t *testing.T) {
	w := newTrapWarden(1, 2, 10, 10)
	mustPlaceTrap(t, w, impl.TrapSpec{ID: "t1", OwnerID: "o1", Radius: 5})
	mustPlaceTrap(t, w, impl.TrapSpec{ID: "t2", OwnerID: "o2", Radius: 5})
	if _, err := w.PlaceTrap(impl.TrapSpec{ID: "t3", OwnerID: "o3", Radius: 5}); !errors.Is(err, impl.ErrTrapBudget) {
		t.Fatalf("over-budget error = %v, want ErrTrapBudget", err)
	}
	if _, ok := w.Trap("t3"); ok {
		t.Fatal("over-budget trap was stored")
	}
}

func TestPlaceTrapEnforcesOwnerBudget(t *testing.T) {
	w := newTrapWarden(1, 10, 1, 10)
	mustPlaceTrap(t, w, impl.TrapSpec{ID: "t1", OwnerID: "o1", Radius: 5})
	if _, err := w.PlaceTrap(impl.TrapSpec{ID: "t2", OwnerID: "o1", Radius: 5}); !errors.Is(err, impl.ErrOwnerTrapBudget) {
		t.Fatalf("per-owner over-budget error = %v, want ErrOwnerTrapBudget", err)
	}
	if _, err := w.PlaceTrap(impl.TrapSpec{ID: "t3", OwnerID: "o2", Radius: 5}); err != nil {
		t.Fatalf("second owner placement failed: %v", err)
	}
}

func TestTrapLookupAndListing(t *testing.T) {
	w := newTrapWarden(1, 4, 2, 10)
	mustPlaceTrap(t, w, impl.TrapSpec{ID: "t2", OwnerID: "o1", Radius: 5})
	mustPlaceTrap(t, w, impl.TrapSpec{ID: "t1", OwnerID: "o1", Radius: 5})
	traps := w.Traps()
	if len(traps) != 2 || traps[0].ID != "t1" || traps[1].ID != "t2" {
		t.Fatalf("traps = %+v, want t1 then t2", traps)
	}
	trap, ok := w.Trap("t1")
	if !ok || trap.State != "placed" {
		t.Fatalf("Trap = %+v/%v, want a placed trap", trap, ok)
	}
	if _, ok := w.Trap("ghost"); ok {
		t.Fatal("unknown trap was reported")
	}
}

func TestTrapArmsAfterConfiguredFrames(t *testing.T) {
	w := newTrapWarden(2, 4, 2, 10)
	mustPlaceTrap(t, w, impl.TrapSpec{ID: "t1", OwnerID: "o1", Radius: 5})
	first := mustAdvanceTrapTick(t, w)
	if first.Tick != 1 || len(first.Armed) != 0 {
		t.Fatalf("first report = %+v, want tick 1 without arming", first)
	}
	trap, _ := w.Trap("t1")
	if trap.State != "placed" {
		t.Fatalf("state after one tick = %q, want placed", trap.State)
	}
	second := mustAdvanceTrapTick(t, w)
	if second.Tick != 2 || len(second.Armed) != 1 || second.Armed[0] != "t1" {
		t.Fatalf("second report = %+v, want t1 armed at tick 2", second)
	}
	trap, _ = w.Trap("t1")
	if trap.State != "armed" {
		t.Fatalf("state after arming = %q, want armed", trap.State)
	}
	if stats := w.Stats(); stats.Armed != 1 {
		t.Fatalf("armed count = %d, want 1", stats.Armed)
	}
}

func TestNoTriggerBeforeArm(t *testing.T) {
	w := newTrapWarden(2, 4, 2, 10)
	mustPlaceTrap(t, w, impl.TrapSpec{ID: "t1", OwnerID: "o1", X: 0, Y: 0, Radius: 5})
	if err := w.SetTargetPosition("e1", 0, 0); err != nil {
		t.Fatalf("SetTargetPosition failed: %v", err)
	}
	report := mustAdvanceTrapTick(t, w)
	if len(report.Triggers) != 0 {
		t.Fatalf("triggers before arming = %+v, want none", report.Triggers)
	}
	trap, _ := w.Trap("t1")
	if trap.State != "placed" {
		t.Fatalf("state = %q, want placed", trap.State)
	}
}

func TestTriggerPicksLowestTargetIDOnSameTick(t *testing.T) {
	w := newTrapWarden(1, 4, 2, 10)
	mustPlaceTrap(t, w, impl.TrapSpec{ID: "t1", OwnerID: "o1", X: 0, Y: 0, Radius: 10})
	mustAdvanceTrapTick(t, w)
	if err := w.SetTargetPosition("bravo", 1, 1); err != nil {
		t.Fatalf("SetTargetPosition bravo failed: %v", err)
	}
	if err := w.SetTargetPosition("alpha", -1, -1); err != nil {
		t.Fatalf("SetTargetPosition alpha failed: %v", err)
	}
	report := mustAdvanceTrapTick(t, w)
	if len(report.Triggers) != 1 {
		t.Fatalf("triggers = %+v, want one trigger", report.Triggers)
	}
	trigger := report.Triggers[0]
	if trigger.TargetID != "alpha" || trigger.TrapID != "t1" || trigger.Tick != 2 {
		t.Fatalf("trigger = %+v, want alpha on t1 at tick 2", trigger)
	}
	trap, _ := w.Trap("t1")
	if trap.State != "consumed" {
		t.Fatalf("state = %q, want consumed", trap.State)
	}
}

func TestTriggerConsumesTrapOnce(t *testing.T) {
	w := newTrapWarden(1, 4, 2, 10)
	mustPlaceTrap(t, w, impl.TrapSpec{ID: "t1", OwnerID: "o1", X: 0, Y: 0, Radius: 5})
	mustAdvanceTrapTick(t, w)
	if err := w.SetTargetPosition("e1", 0, 0); err != nil {
		t.Fatalf("SetTargetPosition failed: %v", err)
	}
	first := mustAdvanceTrapTick(t, w)
	if len(first.Triggers) != 1 {
		t.Fatalf("first triggers = %+v, want one", first.Triggers)
	}
	second := mustAdvanceTrapTick(t, w)
	if len(second.Triggers) != 0 {
		t.Fatalf("second triggers = %+v, want none", second.Triggers)
	}
	if stats := w.Stats(); stats.Triggered != 1 {
		t.Fatalf("triggered count = %d, want 1", stats.Triggered)
	}
}

func TestDisarmUnarmedRefunds(t *testing.T) {
	w := newTrapWarden(2, 1, 1, 10)
	mustPlaceTrap(t, w, impl.TrapSpec{ID: "t1", OwnerID: "o1", Radius: 5})
	refunded, err := w.DisarmTrap("t1")
	if err != nil || !refunded {
		t.Fatalf("DisarmTrap = %v/%v, want refunded", refunded, err)
	}
	trap, _ := w.Trap("t1")
	if trap.State != "disarmed" {
		t.Fatalf("state = %q, want disarmed", trap.State)
	}
	if stats := w.Stats(); stats.Refunded != 1 || stats.Disarmed != 1 {
		t.Fatalf("stats = %+v, want one refund and one disarm", stats)
	}
	if _, err := w.PlaceTrap(impl.TrapSpec{ID: "t2", OwnerID: "o1", Radius: 5}); err != nil {
		t.Fatalf("placement after refund failed: %v", err)
	}
}

func TestDisarmArmedRejects(t *testing.T) {
	w := newTrapWarden(1, 4, 2, 10)
	mustPlaceTrap(t, w, impl.TrapSpec{ID: "t1", OwnerID: "o1", Radius: 5})
	mustAdvanceTrapTick(t, w)
	refunded, err := w.DisarmTrap("t1")
	if refunded || !errors.Is(err, impl.ErrTrapArmed) {
		t.Fatalf("armed disarm = %v/%v, want false and ErrTrapArmed", refunded, err)
	}
	trap, _ := w.Trap("t1")
	if trap.State != "armed" {
		t.Fatalf("state = %q, want armed", trap.State)
	}
	if stats := w.Stats(); stats.Refunded != 0 {
		t.Fatalf("refunded = %d, want 0", stats.Refunded)
	}
}

func TestTrapExpiresAfterLifetime(t *testing.T) {
	w := newTrapWarden(1, 4, 2, 2)
	mustPlaceTrap(t, w, impl.TrapSpec{ID: "t1", OwnerID: "o1", Radius: 5})
	mustAdvanceTrapTick(t, w)
	report := mustAdvanceTrapTick(t, w)
	if len(report.Expired) != 1 || report.Expired[0] != "t1" {
		t.Fatalf("expired = %+v, want t1", report.Expired)
	}
	trap, _ := w.Trap("t1")
	if trap.State != "expired" {
		t.Fatalf("state = %q, want expired", trap.State)
	}
	if stats := w.Stats(); stats.Expired != 1 {
		t.Fatalf("expired count = %d, want 1", stats.Expired)
	}
}

func TestRemoveTargetStopsTrigger(t *testing.T) {
	w := newTrapWarden(1, 4, 2, 10)
	mustPlaceTrap(t, w, impl.TrapSpec{ID: "t1", OwnerID: "o1", X: 0, Y: 0, Radius: 5})
	if err := w.SetTargetPosition("e1", 0, 0); err != nil {
		t.Fatalf("SetTargetPosition failed: %v", err)
	}
	if err := w.RemoveTarget("e1"); err != nil {
		t.Fatalf("RemoveTarget failed: %v", err)
	}
	report := mustAdvanceTrapTick(t, w)
	if len(report.Triggers) != 0 {
		t.Fatalf("triggers = %+v, want none after target removal", report.Triggers)
	}
	if err := w.RemoveTarget("e1"); !errors.Is(err, impl.ErrTargetUnknown) {
		t.Fatalf("second removal error = %v, want ErrTargetUnknown", err)
	}
}

func TestStatsCountsPlacementAndTrigger(t *testing.T) {
	w := newTrapWarden(1, 4, 2, 10)
	mustPlaceTrap(t, w, impl.TrapSpec{ID: "t1", OwnerID: "o1", X: 0, Y: 0, Radius: 5})
	mustPlaceTrap(t, w, impl.TrapSpec{ID: "t2", OwnerID: "o2", X: 100, Y: 0, Radius: 5})
	if _, err := w.PlaceTrap(impl.TrapSpec{ID: "t1", OwnerID: "o1", Radius: 5}); !errors.Is(err, impl.ErrTrapExists) {
		t.Fatalf("duplicate error = %v, want ErrTrapExists", err)
	}
	mustAdvanceTrapTick(t, w)
	if err := w.SetTargetPosition("e1", 0, 0); err != nil {
		t.Fatalf("SetTargetPosition failed: %v", err)
	}
	report := mustAdvanceTrapTick(t, w)
	if len(report.Armed) != 0 || len(report.Triggers) != 1 {
		t.Fatalf("report = %+v, want no new arming and one trigger", report)
	}
	stats := w.Stats()
	if stats.Placed != 2 || stats.Armed != 2 || stats.Triggered != 1 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want 2 placed, 2 armed, 1 triggered, 1 rejected", stats)
	}
}

func TestExportRestoreRoundTripsTrapState(t *testing.T) {
	w := newTrapWarden(1, 4, 2, 10)
	mustPlaceTrap(t, w, impl.TrapSpec{ID: "t1", OwnerID: "o1", X: 0, Y: 0, Radius: 5})
	mustAdvanceTrapTick(t, w)
	if err := w.SetTargetPosition("e1", 0, 0); err != nil {
		t.Fatalf("SetTargetPosition failed: %v", err)
	}
	mustAdvanceTrapTick(t, w)
	data, err := w.Export()
	if err != nil {
		t.Fatalf("Export failed: %v", err)
	}
	restored := newTrapWarden(1, 4, 2, 10)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	original, _ := w.Trap("t1")
	copied, ok := restored.Trap("t1")
	if !ok || copied != original {
		t.Fatalf("restored trap = %+v/%v, want %+v", copied, ok, original)
	}
	if restored.Stats() != w.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), w.Stats())
	}
	report := mustAdvanceTrapTick(t, restored)
	if report.Tick != 3 || len(report.Triggers) != 0 {
		t.Fatalf("restored tick = %+v, want tick 3 without a second trigger", report)
	}
}

func TestRestoreRejectsMalformedDataAndKeepsState(t *testing.T) {
	w := newTrapWarden(1, 4, 2, 10)
	mustPlaceTrap(t, w, impl.TrapSpec{ID: "t1", OwnerID: "o1", Radius: 5})
	if err := w.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := w.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	trap, ok := w.Trap("t1")
	if !ok || trap.State != "placed" {
		t.Fatalf("trap after failed restore = %+v/%v, want placed t1", trap, ok)
	}
}
