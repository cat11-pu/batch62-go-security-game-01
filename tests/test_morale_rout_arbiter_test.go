package task

import (
	"errors"
	"math"
	"reflect"
	"testing"

	impl "gsb/batch62-go-game-dev-05"
)

func newMoraleArbiter(rout, waver, hold, loss, gain, leaderLoss, rallyTicks, maxRallying, maxProcessed int) *impl.MoraleRoutArbiter {
	return impl.NewMoraleRoutArbiter(impl.MoraleConfig{
		RoutThreshold:       rout,
		WaverThreshold:      waver,
		HoldThreshold:       hold,
		MaxLossPerTick:      loss,
		MaxGainPerTick:      gain,
		LeaderLoss:          leaderLoss,
		RallyTicks:          rallyTicks,
		MaxRallying:         maxRallying,
		MaxProcessedPerTick: maxProcessed,
	})
}

func mustRegisterMoraleUnit(t *testing.T, a *impl.MoraleRoutArbiter, id string, morale, strength int) {
	t.Helper()
	if err := a.RegisterUnit(impl.MoraleUnitSpec{ID: id, Morale: morale, Strength: strength, LeaderAlive: true}); err != nil {
		t.Fatalf("RegisterUnit(%q, %d, %d) failed: %v", id, morale, strength, err)
	}
}

func mustAdvanceMoraleTick(t *testing.T, a *impl.MoraleRoutArbiter) impl.MoraleTickReport {
	t.Helper()
	report, err := a.AdvanceTick()
	if err != nil {
		t.Fatalf("AdvanceTick failed: %v", err)
	}
	return report
}

func TestRegisterUnitValidates(t *testing.T) {
	a := newMoraleArbiter(20, 40, 60, 100, 100, 30, 2, 4, 16)
	if err := a.RegisterUnit(impl.MoraleUnitSpec{ID: "", Morale: 50, Strength: 10, LeaderAlive: true}); !errors.Is(err, impl.ErrInvalidUnit) {
		t.Fatalf("blank unit error = %v, want ErrInvalidUnit", err)
	}
	if err := a.RegisterUnit(impl.MoraleUnitSpec{ID: "u1", Morale: 101, Strength: 10, LeaderAlive: true}); !errors.Is(err, impl.ErrInvalidUnit) {
		t.Fatalf("over-morale error = %v, want ErrInvalidUnit", err)
	}
	if err := a.RegisterUnit(impl.MoraleUnitSpec{ID: "u1", Morale: 50, Strength: 0, LeaderAlive: true}); !errors.Is(err, impl.ErrInvalidUnit) {
		t.Fatalf("zero strength error = %v, want ErrInvalidUnit", err)
	}
	if err := a.RegisterUnit(impl.MoraleUnitSpec{ID: "u1", Morale: 50, Strength: 10, LeaderAlive: true, X: math.NaN()}); !errors.Is(err, impl.ErrInvalidUnit) {
		t.Fatalf("NaN position error = %v, want ErrInvalidUnit", err)
	}
	mustRegisterMoraleUnit(t, a, "u1", 80, 100)
	unit, ok := a.Unit("u1")
	if !ok || unit.State != "stable" || unit.Morale != 80 || !unit.LeaderAlive {
		t.Fatalf("unit = %+v/%v, want a stable unit with leader", unit, ok)
	}
}

func TestRegisterUnitDuplicateAndRemove(t *testing.T) {
	a := newMoraleArbiter(20, 40, 60, 100, 100, 30, 2, 4, 16)
	mustRegisterMoraleUnit(t, a, "u1", 50, 100)
	if err := a.RegisterUnit(impl.MoraleUnitSpec{ID: "u1", Morale: 90, Strength: 100, LeaderAlive: true}); !errors.Is(err, impl.ErrUnitExists) {
		t.Fatalf("duplicate unit error = %v, want ErrUnitExists", err)
	}
	unit, _ := a.Unit("u1")
	if unit.Morale != 50 {
		t.Fatalf("morale = %d, want the first registration 50", unit.Morale)
	}
	if err := a.RemoveUnit("u1"); err != nil {
		t.Fatalf("RemoveUnit failed: %v", err)
	}
	if err := a.RemoveUnit("u1"); !errors.Is(err, impl.ErrUnitUnknown) {
		t.Fatalf("second remove error = %v, want ErrUnitUnknown", err)
	}
	if _, ok := a.Unit("u1"); ok {
		t.Fatal("removed unit is still registered")
	}
}

func TestApplyCasualtiesValidatesAndWipesUnit(t *testing.T) {
	a := newMoraleArbiter(20, 40, 60, 100, 100, 30, 2, 4, 16)
	mustRegisterMoraleUnit(t, a, "u1", 80, 10)
	if err := a.ApplyCasualties("ghost", 1); !errors.Is(err, impl.ErrUnitUnknown) {
		t.Fatalf("unknown casualty error = %v, want ErrUnitUnknown", err)
	}
	if err := a.ApplyCasualties("u1", -1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative casualty error = %v, want ErrInvalidRequest", err)
	}
	if err := a.ApplyCasualties("u1", 10); err != nil {
		t.Fatalf("ApplyCasualties failed: %v", err)
	}
	report := mustAdvanceMoraleTick(t, a)
	if len(report.Removed) != 1 || report.Removed[0] != "u1" {
		t.Fatalf("removed = %+v, want u1", report.Removed)
	}
	if _, ok := a.Unit("u1"); ok {
		t.Fatal("wiped unit is still registered")
	}
	if stats := a.Stats(); stats.Removed != 1 {
		t.Fatalf("removed count = %d, want 1", stats.Removed)
	}
}

func TestCasualtiesDropBelowRoutLine(t *testing.T) {
	a := newMoraleArbiter(20, 40, 60, 100, 100, 30, 2, 4, 16)
	mustRegisterMoraleUnit(t, a, "u1", 30, 100)
	if err := a.ApplyCasualties("u1", 20); err != nil {
		t.Fatalf("ApplyCasualties failed: %v", err)
	}
	report := mustAdvanceMoraleTick(t, a)
	unit, _ := a.Unit("u1")
	if unit.Morale != 10 || unit.State != "routing" {
		t.Fatalf("unit = %+v, want routing at morale 10", unit)
	}
	if len(report.Transitions) != 1 || report.Transitions[0].From != "wavering" || report.Transitions[0].To != "routing" {
		t.Fatalf("transitions = %+v, want wavering to routing", report.Transitions)
	}
}

func TestMoraleBetweenLinesIsWavering(t *testing.T) {
	a := newMoraleArbiter(20, 40, 60, 100, 100, 30, 2, 4, 16)
	mustRegisterMoraleUnit(t, a, "u1", 30, 100)
	unit, _ := a.Unit("u1")
	if unit.State != "wavering" {
		t.Fatalf("state = %q, want wavering", unit.State)
	}
	report := mustAdvanceMoraleTick(t, a)
	if len(report.Transitions) != 0 {
		t.Fatalf("transitions = %+v, want none", report.Transitions)
	}
	unit, _ = a.Unit("u1")
	if unit.State != "wavering" || unit.Morale != 30 {
		t.Fatalf("unit = %+v, want wavering at morale 30", unit)
	}
	if stats := a.Stats(); stats.Wavering != 1 {
		t.Fatalf("wavering count = %d, want 1", stats.Wavering)
	}
}

func TestLeaderDeathPushesStableToWavering(t *testing.T) {
	a := newMoraleArbiter(20, 40, 60, 100, 100, 30, 2, 4, 16)
	mustRegisterMoraleUnit(t, a, "u1", 80, 100)
	if err := a.SetLeaderAlive("u1", false); err != nil {
		t.Fatalf("SetLeaderAlive failed: %v", err)
	}
	report := mustAdvanceMoraleTick(t, a)
	unit, _ := a.Unit("u1")
	if unit.State != "wavering" {
		t.Fatalf("state = %q, want wavering after leader loss", unit.State)
	}
	if unit.Morale != 50 {
		t.Fatalf("morale = %d, want 50 after the leader loss", unit.Morale)
	}
	if len(report.Transitions) != 1 || report.Transitions[0].From != "stable" || report.Transitions[0].To != "wavering" {
		t.Fatalf("transitions = %+v, want stable to wavering", report.Transitions)
	}
}

func TestRoutingBeginsRally(t *testing.T) {
	a := newMoraleArbiter(20, 40, 60, 100, 100, 30, 2, 4, 16)
	mustRegisterMoraleUnit(t, a, "u1", 10, 100)
	report := mustAdvanceMoraleTick(t, a)
	unit, _ := a.Unit("u1")
	if unit.State != "rallying" {
		t.Fatalf("state = %q, want rallying", unit.State)
	}
	if unit.Morale != 40 || unit.RallyProgress != 0 {
		t.Fatalf("unit = %+v, want morale at the waver line and zero progress", unit)
	}
	if len(report.Transitions) != 1 || report.Transitions[0].From != "routing" || report.Transitions[0].To != "rallying" {
		t.Fatalf("transitions = %+v, want routing to rallying", report.Transitions)
	}
}

func TestRallyCompletesAfterRequiredTicks(t *testing.T) {
	a := newMoraleArbiter(20, 40, 60, 100, 100, 30, 2, 4, 16)
	mustRegisterMoraleUnit(t, a, "u1", 10, 100)
	mustAdvanceMoraleTick(t, a)
	if unit, _ := a.Unit("u1"); unit.State != "rallying" {
		t.Fatalf("state = %q, want rallying", unit.State)
	}
	mustAdvanceMoraleTick(t, a)
	second, _ := a.Unit("u1")
	if second.State != "rallying" || second.RallyProgress != 1 {
		t.Fatalf("unit = %+v, want rallying with progress 1", second)
	}
	report := mustAdvanceMoraleTick(t, a)
	final, _ := a.Unit("u1")
	if final.State != "stable" || final.RallyProgress != 0 {
		t.Fatalf("unit = %+v, want stable", final)
	}
	if len(report.Transitions) != 1 || report.Transitions[0].From != "rallying" || report.Transitions[0].To != "stable" {
		t.Fatalf("transitions = %+v, want rallying to stable", report.Transitions)
	}
}

func TestRallyNeedsHoldLine(t *testing.T) {
	a := newMoraleArbiter(20, 40, 95, 100, 10, 30, 1, 4, 16)
	mustRegisterMoraleUnit(t, a, "u1", 10, 100)
	for i := 0; i < 4; i++ {
		mustAdvanceMoraleTick(t, a)
	}
	unit, _ := a.Unit("u1")
	if unit.State != "rallying" {
		t.Fatalf("state = %q, want still rallying below the hold line", unit.State)
	}
	if unit.Morale >= 95 {
		t.Fatalf("morale = %d, want below the hold line", unit.Morale)
	}
}

func TestMaxRallyingBudget(t *testing.T) {
	a := newMoraleArbiter(20, 40, 60, 100, 100, 30, 2, 1, 16)
	mustRegisterMoraleUnit(t, a, "a", 10, 100)
	mustRegisterMoraleUnit(t, a, "b", 10, 100)
	mustAdvanceMoraleTick(t, a)
	first, _ := a.Unit("a")
	second, _ := a.Unit("b")
	if first.State != "rallying" || second.State != "routing" {
		t.Fatalf("states = %q/%q, want rallying/routing", first.State, second.State)
	}
	stats := a.Stats()
	if stats.Rallying != 1 || stats.Routing != 1 {
		t.Fatalf("stats = %+v, want one rallying and one routing", stats)
	}
}

func TestMaxProcessedPerTickBudget(t *testing.T) {
	a := newMoraleArbiter(20, 40, 60, 100, 100, 30, 2, 4, 1)
	mustRegisterMoraleUnit(t, a, "a", 10, 100)
	mustRegisterMoraleUnit(t, a, "b", 10, 100)
	report := mustAdvanceMoraleTick(t, a)
	if report.Processed != 1 {
		t.Fatalf("processed = %d, want 1", report.Processed)
	}
	first, _ := a.Unit("a")
	second, _ := a.Unit("b")
	if first.State != "rallying" {
		t.Fatalf("first state = %q, want rallying", first.State)
	}
	if second.State != "routing" || second.Morale != 10 {
		t.Fatalf("second unit = %+v, want untouched routing unit", second)
	}
}

func TestCommandAcceptedWhenStable(t *testing.T) {
	a := newMoraleArbiter(20, 40, 60, 100, 100, 30, 2, 4, 16)
	mustRegisterMoraleUnit(t, a, "u1", 80, 100)
	if err := a.IssueCommand("u1", "advance"); err != nil {
		t.Fatalf("IssueCommand failed: %v", err)
	}
	if err := a.IssueCommand("u1", "dance"); !errors.Is(err, impl.ErrUnknownCommand) {
		t.Fatalf("unknown command error = %v, want ErrUnknownCommand", err)
	}
	if err := a.IssueCommand("ghost", "advance"); !errors.Is(err, impl.ErrUnitUnknown) {
		t.Fatalf("unknown unit error = %v, want ErrUnitUnknown", err)
	}
}

func TestStatsCountsStatesAndRejections(t *testing.T) {
	a := newMoraleArbiter(20, 40, 60, 100, 100, 30, 2, 4, 16)
	mustRegisterMoraleUnit(t, a, "a", 80, 100)
	mustRegisterMoraleUnit(t, a, "b", 10, 100)
	if err := a.RegisterUnit(impl.MoraleUnitSpec{ID: "a", Morale: 90, Strength: 100, LeaderAlive: true}); !errors.Is(err, impl.ErrUnitExists) {
		t.Fatalf("duplicate unit error = %v, want ErrUnitExists", err)
	}
	if err := a.IssueCommand("a", "dance"); !errors.Is(err, impl.ErrUnknownCommand) {
		t.Fatalf("unknown command error = %v, want ErrUnknownCommand", err)
	}
	stats := a.Stats()
	if stats.Units != 2 || stats.Stable != 1 || stats.Routing != 1 || stats.Rejected != 2 {
		t.Fatalf("stats = %+v, want two units, one stable, one routing and two rejections", stats)
	}
}

func TestExportRestoreRoundTripsMoraleState(t *testing.T) {
	a := newMoraleArbiter(20, 40, 60, 100, 100, 30, 2, 4, 16)
	mustRegisterMoraleUnit(t, a, "u1", 10, 100)
	mustAdvanceMoraleTick(t, a)
	mustAdvanceMoraleTick(t, a)
	if err := a.SetRallyPoint("u1", 5, 6); err != nil {
		t.Fatalf("SetRallyPoint failed: %v", err)
	}
	data, err := a.Export()
	if err != nil {
		t.Fatalf("Export failed: %v", err)
	}
	restored := newMoraleArbiter(20, 40, 60, 100, 100, 30, 2, 4, 16)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	original, _ := a.Unit("u1")
	copied, ok := restored.Unit("u1")
	if !ok || copied != original {
		t.Fatalf("restored unit = %+v/%v, want %+v", copied, ok, original)
	}
	if restored.Stats() != a.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), a.Stats())
	}
	first := mustAdvanceMoraleTick(t, a)
	second := mustAdvanceMoraleTick(t, restored)
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("restored report = %+v, want %+v", second, first)
	}
}

func TestRestoreRejectsMalformedDataAndKeepsState(t *testing.T) {
	a := newMoraleArbiter(20, 40, 60, 100, 100, 30, 2, 4, 16)
	mustRegisterMoraleUnit(t, a, "u1", 50, 100)
	if err := a.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	unit, ok := a.Unit("u1")
	if !ok || unit.Morale != 50 || unit.State != "stable" {
		t.Fatalf("unit after failed restore = %+v/%v, want stable morale 50", unit, ok)
	}
}
