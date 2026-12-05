package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch62-go-game-dev-06"
)

func newCrowdArbiter(cfg impl.CrowdConfig) *impl.CrowdAvoidanceArbiter {
	return impl.NewCrowdAvoidanceArbiter(cfg)
}

func crowdLimits() impl.CrowdConfig {
	return impl.CrowdConfig{
		MaxPairsPerFrame:    2,
		MaxRequestsPerFrame: 4,
		MaxStep:             10,
		DeadlockFrames:      2,
		SeparationGap:       2,
		ContactRange:        0,
	}
}

func mustRegisterUnit(t *testing.T, a *impl.CrowdAvoidanceArbiter, id string, power, x, y int) {
	t.Helper()
	if err := a.Register(impl.CrowdEntity{ID: id, Power: power, X: x, Y: y}); err != nil {
		t.Fatalf("Register(%q) failed: %v", id, err)
	}
}

func mustSubmitOrder(t *testing.T, a *impl.CrowdAvoidanceArbiter, frame int, id string, dx, dy int) {
	t.Helper()
	if err := a.Submit(impl.CrowdRequest{Frame: frame, EntityID: id, DX: dx, DY: dy}); err != nil {
		t.Fatalf("Submit(%d, %q) failed: %v", frame, id, err)
	}
}

func mustResolveFrame(t *testing.T, a *impl.CrowdAvoidanceArbiter, frame int) impl.FrameOutcome {
	t.Helper()
	outcome, err := a.Resolve(frame)
	if err != nil {
		t.Fatalf("Resolve(%d) failed: %v", frame, err)
	}
	return outcome
}

func mustCommitFrame(t *testing.T, a *impl.CrowdAvoidanceArbiter, frame int) {
	t.Helper()
	if err := a.Commit(frame); err != nil {
		t.Fatalf("Commit(%d) failed: %v", frame, err)
	}
}

func unitMove(t *testing.T, outcome impl.FrameOutcome, id string) impl.CrowdMove {
	t.Helper()
	for _, move := range outcome.Moves {
		if move.EntityID == id {
			return move
		}
	}
	t.Fatalf("outcome has no move for %q: %+v", id, outcome.Moves)
	return impl.CrowdMove{}
}

func mustPosition(t *testing.T, a *impl.CrowdAvoidanceArbiter, id string) impl.CrowdPoint {
	t.Helper()
	point, ok := a.Position(id)
	if !ok {
		t.Fatalf("Position(%q) reported a missing unit", id)
	}
	return point
}

func TestRegisterValidatesAndRejectsDuplicates(t *testing.T) {
	a := newCrowdArbiter(crowdLimits())
	if err := a.Register(impl.CrowdEntity{ID: " ", Power: 1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank unit error = %v, want ErrInvalidRequest", err)
	}
	mustRegisterUnit(t, a, "unit-a", 3, 1, 2)
	if err := a.Register(impl.CrowdEntity{ID: "unit-a", Power: 9}); !errors.Is(err, impl.ErrEntityExists) {
		t.Fatalf("duplicate unit error = %v, want ErrEntityExists", err)
	}
	entity, ok := a.Entity("unit-a")
	if !ok || entity.Power != 3 {
		t.Fatalf("Entity(unit-a) = %+v/%v, want power 3", entity, ok)
	}
	if _, ok := a.Entity("unit-ghost"); ok {
		t.Fatal("Entity reported an unregistered unit")
	}
	if err := a.Remove("unit-ghost"); !errors.Is(err, impl.ErrEntityNotFound) {
		t.Fatalf("remove unknown unit error = %v, want ErrEntityNotFound", err)
	}
	if err := a.Remove("unit-a"); err != nil {
		t.Fatalf("Remove(unit-a) failed: %v", err)
	}
	if _, ok := a.Entity("unit-a"); ok {
		t.Fatal("removed unit is still registered")
	}
}

func TestConfigExposesFrameBudgets(t *testing.T) {
	cfg := impl.CrowdConfig{
		MaxPairsPerFrame:    1,
		MaxRequestsPerFrame: 2,
		MaxStep:             4,
		DeadlockFrames:      3,
		SeparationGap:       5,
		ContactRange:        1,
	}
	a := newCrowdArbiter(cfg)
	if got := a.Config(); got != cfg {
		t.Fatalf("Config = %+v, want %+v", got, cfg)
	}
	mustRegisterUnit(t, a, "unit-a", 1, 0, 0)
	if point := mustPosition(t, a, "unit-a"); point != (impl.CrowdPoint{X: 0, Y: 0}) {
		t.Fatalf("position = %+v, want origin", point)
	}
	if stats := a.Stats(); stats.Entities != 1 {
		t.Fatalf("stats = %+v, want one unit", stats)
	}
}

func TestSubmitValidatesUnitAndFrame(t *testing.T) {
	a := newCrowdArbiter(crowdLimits())
	if err := a.Submit(impl.CrowdRequest{Frame: 1, EntityID: " ", DX: 1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank unit error = %v, want ErrInvalidRequest", err)
	}
	mustRegisterUnit(t, a, "unit-a", 2, 0, 0)
	if err := a.Submit(impl.CrowdRequest{Frame: 1, EntityID: "unit-ghost", DX: 1}); !errors.Is(err, impl.ErrEntityNotFound) {
		t.Fatalf("unknown unit error = %v, want ErrEntityNotFound", err)
	}
	if err := a.Submit(impl.CrowdRequest{Frame: 0, EntityID: "unit-a", DX: 1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero frame error = %v, want ErrInvalidRequest", err)
	}
	mustSubmitOrder(t, a, 1, "unit-a", 5, 0)
	mustSubmitOrder(t, a, 1, "unit-a", -7, 0)
	if pending := a.Pending(1); pending != 1 {
		t.Fatalf("pending orders = %d, want one", pending)
	}
	mustSubmitOrder(t, a, 2, "unit-a", 1, 0)
	if pending := a.Pending(2); pending != 1 {
		t.Fatalf("pending orders for frame 2 = %d, want one", pending)
	}
	outcome := mustResolveFrame(t, a, 1)
	move := unitMove(t, outcome, "unit-a")
	if move.DX != 5 || move.Halted || move.Deferred {
		t.Fatalf("first order = %+v, want dx 5 without halt or defer", move)
	}
}

func TestResolveClampsStepAndCommitMoves(t *testing.T) {
	cfg := crowdLimits()
	cfg.MaxStep = 3
	a := newCrowdArbiter(cfg)
	mustRegisterUnit(t, a, "unit-a", 5, 10, 10)
	mustSubmitOrder(t, a, 1, "unit-a", 5, -7)
	outcome := mustResolveFrame(t, a, 1)
	move := unitMove(t, outcome, "unit-a")
	if move.DX != 3 || move.DY != -3 {
		t.Fatalf("clamped move = %+v, want (3,-3)", move)
	}
	mustCommitFrame(t, a, 1)
	if point := mustPosition(t, a, "unit-a"); point != (impl.CrowdPoint{X: 13, Y: 7}) {
		t.Fatalf("position after commit = %+v, want (13,7)", point)
	}
	stats := a.Stats()
	if stats.CommittedFrames != 1 || stats.TotalMoves != 1 || stats.HaltedMoves != 0 {
		t.Fatalf("stats after commit = %+v, want one committed move", stats)
	}
}

func TestHigherPowerMoverPassesStationaryUnit(t *testing.T) {
	a := newCrowdArbiter(crowdLimits())
	mustRegisterUnit(t, a, "unit-a", 9, 0, 0)
	mustRegisterUnit(t, a, "unit-b", 1, 2, 0)
	mustSubmitOrder(t, a, 1, "unit-a", 2, 0)
	outcome := mustResolveFrame(t, a, 1)
	move := unitMove(t, outcome, "unit-a")
	if move.Halted || move.DX != 2 || move.DY != 0 {
		t.Fatalf("strong mover = %+v, want a full pass", move)
	}
	mustCommitFrame(t, a, 1)
	if point := mustPosition(t, a, "unit-a"); point != (impl.CrowdPoint{X: 2, Y: 0}) {
		t.Fatalf("strong mover position = %+v, want (2,0)", point)
	}
	if point := mustPosition(t, a, "unit-b"); point != (impl.CrowdPoint{X: 2, Y: 0}) {
		t.Fatalf("stationary unit position = %+v, want (2,0)", point)
	}
}

func TestLowerPowerMoverHaltsAtBlocker(t *testing.T) {
	a := newCrowdArbiter(crowdLimits())
	mustRegisterUnit(t, a, "unit-a", 1, 0, 0)
	mustRegisterUnit(t, a, "unit-b", 9, 2, 0)
	mustSubmitOrder(t, a, 1, "unit-a", 2, 0)
	outcome := mustResolveFrame(t, a, 1)
	move := unitMove(t, outcome, "unit-a")
	if !move.Halted || move.DX != 0 || move.DY != 0 {
		t.Fatalf("weak mover = %+v, want a halt at the blocker", move)
	}
	if outcome.Halted != 1 {
		t.Fatalf("halted count = %d, want 1", outcome.Halted)
	}
	mustCommitFrame(t, a, 1)
	if point := mustPosition(t, a, "unit-a"); point != (impl.CrowdPoint{X: 0, Y: 0}) {
		t.Fatalf("halted unit position = %+v, want origin", point)
	}
	if stats := a.Stats(); stats.HaltedMoves != 1 {
		t.Fatalf("stats = %+v, want one halted move", stats)
	}
}

func TestEqualPowerSmallerIdentifierPasses(t *testing.T) {
	a := newCrowdArbiter(crowdLimits())
	mustRegisterUnit(t, a, "unit-a", 5, 0, 0)
	mustRegisterUnit(t, a, "unit-b", 5, 2, 0)
	mustSubmitOrder(t, a, 1, "unit-a", 2, 0)
	mustSubmitOrder(t, a, 1, "unit-b", -2, 0)
	outcome := mustResolveFrame(t, a, 1)
	first := unitMove(t, outcome, "unit-a")
	second := unitMove(t, outcome, "unit-b")
	if first.Halted || first.DX != 2 {
		t.Fatalf("smaller identifier move = %+v, want a full pass", first)
	}
	if !second.Halted || second.DX != 0 {
		t.Fatalf("larger identifier move = %+v, want a halt", second)
	}
	mustCommitFrame(t, a, 1)
	if point := mustPosition(t, a, "unit-a"); point.X != 2 {
		t.Fatalf("smaller identifier position = %+v, want x 2", point)
	}
	if point := mustPosition(t, a, "unit-b"); point.X != 2 {
		t.Fatalf("larger identifier position = %+v, want x 2", point)
	}
}

func TestContactRangeControlsBlocking(t *testing.T) {
	tight := crowdLimits()
	tight.ContactRange = 1
	a := newCrowdArbiter(tight)
	mustRegisterUnit(t, a, "unit-a", 1, 0, 0)
	mustRegisterUnit(t, a, "unit-b", 9, 2, 0)
	mustSubmitOrder(t, a, 1, "unit-a", 1, 0)
	if move := unitMove(t, mustResolveFrame(t, a, 1), "unit-a"); !move.Halted {
		t.Fatalf("adjacent blocker move = %+v, want a halt", move)
	}

	loose := crowdLimits()
	loose.ContactRange = 0
	b := newCrowdArbiter(loose)
	mustRegisterUnit(t, b, "unit-a", 1, 0, 0)
	mustRegisterUnit(t, b, "unit-b", 9, 2, 0)
	mustSubmitOrder(t, b, 1, "unit-a", 1, 0)
	if move := unitMove(t, mustResolveFrame(t, b, 1), "unit-a"); move.Halted {
		t.Fatalf("distant blocker move = %+v, want no halt", move)
	}
}

func TestPairBudgetLimitsExaminedPairs(t *testing.T) {
	one := crowdLimits()
	one.MaxPairsPerFrame = 1
	a := newCrowdArbiter(one)
	mustRegisterUnit(t, a, "unit-a", 5, 0, 0)
	mustRegisterUnit(t, a, "unit-b", 1, 2, 0)
	mustRegisterUnit(t, a, "unit-c", 9, 2, 0)
	mustSubmitOrder(t, a, 1, "unit-a", 2, 0)
	first := mustResolveFrame(t, a, 1)
	if move := unitMove(t, first, "unit-a"); move.Halted {
		t.Fatalf("budgeted move = %+v, want the unchecked blocker to be ignored", move)
	}
	if first.PairsExamined != 1 {
		t.Fatalf("examined pairs = %d, want 1", first.PairsExamined)
	}

	two := crowdLimits()
	two.MaxPairsPerFrame = 2
	b := newCrowdArbiter(two)
	mustRegisterUnit(t, b, "unit-a", 5, 0, 0)
	mustRegisterUnit(t, b, "unit-b", 1, 2, 0)
	mustRegisterUnit(t, b, "unit-c", 9, 2, 0)
	mustSubmitOrder(t, b, 1, "unit-a", 2, 0)
	second := mustResolveFrame(t, b, 1)
	if move := unitMove(t, second, "unit-a"); !move.Halted {
		t.Fatalf("second blocker move = %+v, want a halt", move)
	}
}

func TestDeadlockForcedSeparationAtCap(t *testing.T) {
	a := newCrowdArbiter(crowdLimits())
	mustRegisterUnit(t, a, "unit-a", 1, 0, 0)
	mustRegisterUnit(t, a, "unit-b", 9, 1, 0)
	mustSubmitOrder(t, a, 1, "unit-a", 1, 0)
	first := mustResolveFrame(t, a, 1)
	if move := unitMove(t, first, "unit-a"); !move.Halted || move.Forced {
		t.Fatalf("first frame move = %+v, want a plain halt", move)
	}
	mustCommitFrame(t, a, 1)
	mustSubmitOrder(t, a, 2, "unit-a", 1, 0)
	second := mustResolveFrame(t, a, 2)
	move := unitMove(t, second, "unit-a")
	if !move.Forced || move.DX == 0 || move.DY != 0 {
		t.Fatalf("second frame move = %+v, want a forced separation", move)
	}
	if second.Forced != 1 {
		t.Fatalf("forced count = %d, want 1", second.Forced)
	}
	mustCommitFrame(t, a, 2)
	if point := mustPosition(t, a, "unit-a"); point != (impl.CrowdPoint{X: -2, Y: 0}) {
		t.Fatalf("separated position = %+v, want (-2,0)", point)
	}
	if stats := a.Stats(); stats.ForcedSeparations != 1 {
		t.Fatalf("stats = %+v, want one forced separation", stats)
	}
}

func TestResolveIdempotentAndFrameOrder(t *testing.T) {
	a := newCrowdArbiter(crowdLimits())
	mustRegisterUnit(t, a, "unit-a", 1, 0, 0)
	mustSubmitOrder(t, a, 1, "unit-a", 4, 0)
	first := mustResolveFrame(t, a, 1)
	again := mustResolveFrame(t, a, 1)
	if !reflect.DeepEqual(first, again) {
		t.Fatalf("second resolve = %+v, want %+v", again, first)
	}
	if stats := a.Stats(); stats.ResolvedFrames != 1 {
		t.Fatalf("resolved frames = %d, want 1", stats.ResolvedFrames)
	}
	if _, err := a.Resolve(3); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("future frame error = %v, want ErrFrameOrder", err)
	}
	if err := a.Commit(2); !errors.Is(err, impl.ErrNotResolved) {
		t.Fatalf("unresolved commit error = %v, want ErrNotResolved", err)
	}
	mustCommitFrame(t, a, 1)
	if err := a.Commit(1); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("second commit error = %v, want ErrFrameOrder", err)
	}
	if _, err := a.Resolve(1); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("resolving committed frame error = %v, want ErrFrameOrder", err)
	}
	if err := a.Submit(impl.CrowdRequest{Frame: 1, EntityID: "unit-a", DX: 1}); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("stale order error = %v, want ErrFrameOrder", err)
	}
}

func TestRemoveDropsPendingOrders(t *testing.T) {
	a := newCrowdArbiter(crowdLimits())
	mustRegisterUnit(t, a, "unit-a", 1, 0, 0)
	mustRegisterUnit(t, a, "unit-b", 1, 5, 0)
	mustSubmitOrder(t, a, 1, "unit-a", 1, 0)
	mustSubmitOrder(t, a, 1, "unit-b", 1, 0)
	if err := a.Remove("unit-b"); err != nil {
		t.Fatalf("Remove(unit-b) failed: %v", err)
	}
	if pending := a.Pending(1); pending != 1 {
		t.Fatalf("pending orders = %d, want one", pending)
	}
	outcome := mustResolveFrame(t, a, 1)
	if len(outcome.Moves) != 1 || outcome.Moves[0].EntityID != "unit-a" {
		t.Fatalf("moves = %+v, want only unit-a", outcome.Moves)
	}
	mustCommitFrame(t, a, 1)
	if _, ok := a.Position("unit-b"); ok {
		t.Fatal("removed unit still has a position")
	}
	if stats := a.Stats(); stats.Entities != 1 {
		t.Fatalf("stats = %+v, want one unit", stats)
	}
}

func TestSnapshotRestorePreservesCrowdState(t *testing.T) {
	a := newCrowdArbiter(crowdLimits())
	mustRegisterUnit(t, a, "unit-a", 1, 0, 0)
	mustRegisterUnit(t, a, "unit-b", 9, 1, 0)
	mustSubmitOrder(t, a, 1, "unit-a", 1, 0)
	mustResolveFrame(t, a, 1)
	mustCommitFrame(t, a, 1)
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newCrowdArbiter(impl.CrowdConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != a.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), a.Config())
	}
	if restored.Stats() != a.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), a.Stats())
	}
	if point := mustPosition(t, restored, "unit-a"); point != (impl.CrowdPoint{X: 0, Y: 0}) {
		t.Fatalf("restored position = %+v, want origin", point)
	}
	mustSubmitOrder(t, restored, 2, "unit-a", 1, 0)
	outcome := mustResolveFrame(t, restored, 2)
	if move := unitMove(t, outcome, "unit-a"); !move.Forced {
		t.Fatalf("move after restore = %+v, want the restored deadlock count to force separation", move)
	}
	mustCommitFrame(t, restored, 2)
	if point := mustPosition(t, restored, "unit-a"); point != (impl.CrowdPoint{X: -2, Y: 0}) {
		t.Fatalf("position after restored separation = %+v, want (-2,0)", point)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	a := newCrowdArbiter(crowdLimits())
	mustRegisterUnit(t, a, "unit-a", 2, 3, 4)
	mustSubmitOrder(t, a, 1, "unit-a", 1, 0)
	if err := a.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("empty restore error = %v, want ErrBadSnapshot", err)
	}
	if point := mustPosition(t, a, "unit-a"); point != (impl.CrowdPoint{X: 3, Y: 4}) {
		t.Fatalf("position after bad restore = %+v, want (3,4)", point)
	}
	if pending := a.Pending(1); pending != 1 {
		t.Fatalf("pending orders after bad restore = %d, want one", pending)
	}
	if outcome := mustResolveFrame(t, a, 1); unitMove(t, outcome, "unit-a").DX != 1 {
		t.Fatalf("order lost after bad restore: %+v", outcome.Moves)
	}
}

func TestConcurrentSubmitKeepsOneOrder(t *testing.T) {
	a := newCrowdArbiter(crowdLimits())
	mustRegisterUnit(t, a, "unit-a", 4, 0, 0)

	const workers = 32
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = a.Submit(impl.CrowdRequest{Frame: 1, EntityID: "unit-a", DX: 1, DY: 0})
		}()
	}
	wg.Wait()
	if pending := a.Pending(1); pending != 1 {
		t.Fatalf("pending orders = %d, want one", pending)
	}
	outcome := mustResolveFrame(t, a, 1)
	if len(outcome.Moves) != 1 {
		t.Fatalf("moves = %+v, want exactly one", outcome.Moves)
	}
	if move := outcome.Moves[0]; move.DX != 1 || move.Halted {
		t.Fatalf("move = %+v, want the single accepted order", move)
	}
	mustCommitFrame(t, a, 1)
	if point := mustPosition(t, a, "unit-a"); point != (impl.CrowdPoint{X: 1, Y: 0}) {
		t.Fatalf("position = %+v, want (1,0)", point)
	}
	if pending := a.Pending(1); pending != 0 {
		t.Fatalf("pending orders after commit = %d, want zero", pending)
	}
}
