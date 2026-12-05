package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch62-go-game-dev-15"
)

func newParryArbiter() *impl.ParryWindowArbiter {
	return impl.NewParryWindowArbiter(impl.ParryConfig{
		ParryFrames:      3,
		BlockFrames:      3,
		GuardLimit:       100,
		BlockCost:        10,
		ParryCost:        0,
		ConsecutiveLimit: 2,
		CounterFrames:    5,
	})
}

func mustParryFrame(t *testing.T, a *impl.ParryWindowArbiter, frame int64) {
	t.Helper()
	if err := a.SetFrame(frame); err != nil {
		t.Fatalf("SetFrame(%d) failed: %v", frame, err)
	}
}

func mustStartBlock(t *testing.T, a *impl.ParryWindowArbiter, defenderID string) impl.GuardState {
	t.Helper()
	state, err := a.StartBlock(defenderID)
	if err != nil {
		t.Fatalf("StartBlock(%q) failed: %v", defenderID, err)
	}
	return state
}

func mustHit(t *testing.T, a *impl.ParryWindowArbiter, defenderID string, attackNo int64) impl.HitResult {
	t.Helper()
	result, err := a.IncomingHit(defenderID, attackNo)
	if err != nil {
		t.Fatalf("IncomingHit(%q, %d) failed: %v", defenderID, attackNo, err)
	}
	return result
}

func TestStartBlockValidatesAndInitializes(t *testing.T) {
	a := newParryArbiter()
	mustParryFrame(t, a, 10)
	if _, err := a.StartBlock(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank defender error = %v, want ErrInvalidRequest", err)
	}
	state := mustStartBlock(t, a, "defender-1")
	if !state.Active || state.Phase != impl.GuardPhaseParry || state.StartFrame != 10 {
		t.Fatalf("guard state = %+v, want an active parry window at frame 10", state)
	}
	if state.GuardValue != 100 || state.ConsecutiveParries != 0 || state.CounterUntilFrame != 0 {
		t.Fatalf("fresh guard = %+v, want full value and no counter", state)
	}
	if _, err := a.StartBlock("defender-1"); !errors.Is(err, impl.ErrAlreadyGuarding) {
		t.Fatalf("second start error = %v, want ErrAlreadyGuarding", err)
	}
}

func TestStartBlockReplacesExpiredGuard(t *testing.T) {
	a := newParryArbiter()
	mustParryFrame(t, a, 10)
	mustStartBlock(t, a, "defender-1")
	if err := a.AdvanceTo(16); err != nil {
		t.Fatalf("AdvanceTo failed: %v", err)
	}
	expired, ok := a.GuardState("defender-1")
	if !ok || expired.Active || expired.Phase != impl.GuardPhaseExpired {
		t.Fatalf("expired guard = %+v/%v, want inactive expired guard", expired, ok)
	}
	renewed := mustStartBlock(t, a, "defender-1")
	if !renewed.Active || renewed.StartFrame != 16 || renewed.GuardValue != 100 {
		t.Fatalf("renewed guard = %+v, want a fresh guard at frame 16", renewed)
	}
}

func TestIncomingHitRequiresActiveGuard(t *testing.T) {
	a := newParryArbiter()
	mustParryFrame(t, a, 10)
	if _, err := a.IncomingHit("defender-ghost", 1); !errors.Is(err, impl.ErrNotGuarding) {
		t.Fatalf("unknown defender error = %v, want ErrNotGuarding", err)
	}
	mustStartBlock(t, a, "defender-1")
	if _, err := a.IncomingHit("defender-1", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero attack error = %v, want ErrInvalidRequest", err)
	}
}

func TestHitInParryWindowOpensCounter(t *testing.T) {
	a := newParryArbiter()
	mustParryFrame(t, a, 10)
	mustStartBlock(t, a, "defender-1")
	result := mustHit(t, a, "defender-1", 1)
	if result.Kind != impl.HitParry || result.Frame != 10 {
		t.Fatalf("hit result = %+v, want parry at frame 10", result)
	}
	if result.CounterUntilFrame != 15 || result.ConsecutiveParries != 1 || result.GuardValue != 100 {
		t.Fatalf("parry result = %+v, want counter until 15 and first consecutive parry", result)
	}
	until, ok := a.CounterUntil("defender-1")
	if !ok || until != 15 {
		t.Fatalf("CounterUntil = %d/%v, want 15/true", until, ok)
	}
	if stats := a.Stats(); stats.Parries != 1 {
		t.Fatalf("parries = %d, want 1", stats.Parries)
	}
}

func TestHitAfterParryWindowBlocks(t *testing.T) {
	a := newParryArbiter()
	mustParryFrame(t, a, 10)
	mustStartBlock(t, a, "defender-1")
	if err := a.AdvanceTo(13); err != nil {
		t.Fatalf("AdvanceTo failed: %v", err)
	}
	result := mustHit(t, a, "defender-1", 1)
	if result.Kind != impl.HitBlock || result.GuardValue != 90 {
		t.Fatalf("block result = %+v, want block with guard value 90", result)
	}
	state, _ := a.GuardState("defender-1")
	if state.Phase != impl.GuardPhaseBlock || !state.Active || state.GuardValue != 90 {
		t.Fatalf("guard state = %+v, want active block phase with value 90", state)
	}
}

func TestHitAfterBlockWindowExpires(t *testing.T) {
	a := newParryArbiter()
	mustParryFrame(t, a, 10)
	mustStartBlock(t, a, "defender-1")
	if err := a.AdvanceTo(16); err != nil {
		t.Fatalf("AdvanceTo failed: %v", err)
	}
	if _, err := a.IncomingHit("defender-1", 1); !errors.Is(err, impl.ErrGuardExpired) {
		t.Fatalf("expired hit error = %v, want ErrGuardExpired", err)
	}
	state, ok := a.GuardState("defender-1")
	if !ok || state.Active || state.Phase != impl.GuardPhaseExpired {
		t.Fatalf("guard after expiry = %+v/%v, want inactive expired guard", state, ok)
	}
}

func TestConsecutiveParriesLimited(t *testing.T) {
	a := newParryArbiter()
	mustParryFrame(t, a, 10)
	mustStartBlock(t, a, "defender-1")
	first := mustHit(t, a, "defender-1", 1)
	second := mustHit(t, a, "defender-1", 2)
	third := mustHit(t, a, "defender-1", 3)
	if first.Kind != impl.HitParry || second.Kind != impl.HitParry {
		t.Fatalf("first two hits = %q/%q, want parry", first.Kind, second.Kind)
	}
	if third.Kind != impl.HitBlock {
		t.Fatalf("third hit = %q, want block after reaching the consecutive limit", third.Kind)
	}
	if third.GuardValue != 90 {
		t.Fatalf("third hit guard value = %d, want 90", third.GuardValue)
	}
	if stats := a.Stats(); stats.Parries != 2 || stats.Blocks != 1 {
		t.Fatalf("stats = %+v, want two parries and one block", stats)
	}
}

func TestCounterWindowExpires(t *testing.T) {
	a := newParryArbiter()
	mustParryFrame(t, a, 10)
	mustStartBlock(t, a, "defender-1")
	mustHit(t, a, "defender-1", 1)
	if err := a.AdvanceTo(15); err != nil {
		t.Fatalf("AdvanceTo(15) failed: %v", err)
	}
	if until, ok := a.CounterUntil("defender-1"); !ok || until != 15 {
		t.Fatalf("counter at frame 15 = %d/%v, want 15/true", until, ok)
	}
	if err := a.AdvanceTo(16); err != nil {
		t.Fatalf("AdvanceTo(16) failed: %v", err)
	}
	if until, ok := a.CounterUntil("defender-1"); ok {
		t.Fatalf("counter at frame 16 = %d/%v, want closed", until, ok)
	}
}

func TestRepeatedAttackNumberIsIdempotent(t *testing.T) {
	a := newParryArbiter()
	mustParryFrame(t, a, 10)
	mustStartBlock(t, a, "defender-1")
	first := mustHit(t, a, "defender-1", 5)
	repeated := mustHit(t, a, "defender-1", 5)
	if repeated.Kind != first.Kind || repeated.CounterUntilFrame != first.CounterUntilFrame {
		t.Fatalf("repeated result = %+v, want %+v", repeated, first)
	}
	state, _ := a.GuardState("defender-1")
	if state.ConsecutiveParries != 1 || state.GuardValue != 100 {
		t.Fatalf("guard after repeated attack = %+v, want one parry and full value", state)
	}
	if stats := a.Stats(); stats.Parries != 1 {
		t.Fatalf("parries = %d, want 1", stats.Parries)
	}
}

func TestEndGuardStopsHits(t *testing.T) {
	a := newParryArbiter()
	mustParryFrame(t, a, 10)
	mustStartBlock(t, a, "defender-1")
	if err := a.EndGuard("defender-1"); err != nil {
		t.Fatalf("EndGuard failed: %v", err)
	}
	if _, err := a.IncomingHit("defender-1", 1); !errors.Is(err, impl.ErrNotGuarding) {
		t.Fatalf("hit after EndGuard error = %v, want ErrNotGuarding", err)
	}
	if err := a.EndGuard("defender-1"); !errors.Is(err, impl.ErrNotGuarding) {
		t.Fatalf("second EndGuard error = %v, want ErrNotGuarding", err)
	}
	state, ok := a.GuardState("defender-1")
	if !ok || state.Active {
		t.Fatalf("guard after end = %+v/%v, want inactive", state, ok)
	}
}

func TestAdvanceToRejectsBackwards(t *testing.T) {
	a := newParryArbiter()
	mustParryFrame(t, a, 10)
	mustStartBlock(t, a, "defender-1")
	mustHit(t, a, "defender-1", 1)
	before, _ := a.GuardState("defender-1")
	if err := a.AdvanceTo(9); !errors.Is(err, impl.ErrFrameBackwards) {
		t.Fatalf("backwards advance error = %v, want ErrFrameBackwards", err)
	}
	after, _ := a.GuardState("defender-1")
	if after.Active != before.Active || after.CounterUntilFrame != before.CounterUntilFrame || after.ConsecutiveParries != before.ConsecutiveParries {
		t.Fatalf("guard after rejected advance = %+v, want %+v", after, before)
	}
	if until, ok := a.CounterUntil("defender-1"); !ok || until != 15 {
		t.Fatalf("counter after rejected advance = %d/%v, want 15/true", until, ok)
	}
}

func TestGuardValueAndStats(t *testing.T) {
	a := newParryArbiter()
	mustParryFrame(t, a, 10)
	mustStartBlock(t, a, "defender-1")
	if err := a.AdvanceTo(13); err != nil {
		t.Fatalf("AdvanceTo failed: %v", err)
	}
	mustHit(t, a, "defender-1", 1)
	mustHit(t, a, "defender-1", 2)
	state, ok := a.GuardState("defender-1")
	if !ok || state.GuardValue != 80 || state.Phase != impl.GuardPhaseBlock {
		t.Fatalf("guard state = %+v/%v, want block value 80", state, ok)
	}
	stats := a.Stats()
	if stats.Guarding != 1 || stats.Blocks != 2 || stats.Parries != 0 || stats.Breaks != 0 {
		t.Fatalf("stats = %+v, want one guard with two blocks", stats)
	}
}

func TestSnapshotRestorePreservesGuardAndCounter(t *testing.T) {
	a := newParryArbiter()
	mustParryFrame(t, a, 10)
	mustStartBlock(t, a, "defender-1")
	mustHit(t, a, "defender-1", 1)
	if err := a.AdvanceTo(11); err != nil {
		t.Fatalf("AdvanceTo failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newParryArbiter()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !reflect.DeepEqual(restored.Config(), a.Config()) {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), a.Config())
	}
	state, ok := restored.GuardState("defender-1")
	if !ok || !state.Active || state.StartFrame != 10 || state.ConsecutiveParries != 1 || state.CounterUntilFrame != 15 {
		t.Fatalf("restored guard = %+v/%v, want the ongoing parry state", state, ok)
	}
	if until, ok := restored.CounterUntil("defender-1"); !ok || until != 15 {
		t.Fatalf("restored counter = %d/%v, want 15/true", until, ok)
	}
	second := mustHit(t, restored, "defender-1", 2)
	if second.Kind != impl.HitParry || second.ConsecutiveParries != 2 || second.CounterUntilFrame != 16 {
		t.Fatalf("second parry after restore = %+v, want consecutive count and counter continued", second)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	after, _ := restored.GuardState("defender-1")
	if after.ConsecutiveParries != 2 || after.CounterUntilFrame != 16 {
		t.Fatalf("guard after bad restore = %+v, want previous state intact", after)
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	a := newParryArbiter()
	mustParryFrame(t, a, 10)
	mustStartBlock(t, a, "defender-1")
	if err := a.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	state, ok := a.GuardState("defender-1")
	if !ok || !state.Active || state.StartFrame != 10 {
		t.Fatalf("guard after bad restore = %+v/%v, want previous guard intact", state, ok)
	}
}

func TestConcurrentSameAttackSettlesOnce(t *testing.T) {
	a := newParryArbiter()
	mustParryFrame(t, a, 10)
	mustStartBlock(t, a, "defender-1")
	const workers = 32
	var wg sync.WaitGroup
	results := make(chan impl.HitResult, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := a.IncomingHit("defender-1", 7)
			results <- result
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent hit error = %v, want nil", err)
		}
	}
	for result := range results {
		if result.Kind != impl.HitParry || result.CounterUntilFrame != 15 {
			t.Fatalf("concurrent result = %+v, want the single parry result", result)
		}
	}
	state, _ := a.GuardState("defender-1")
	if state.ConsecutiveParries != 1 || state.GuardValue != 100 {
		t.Fatalf("guard after concurrent hits = %+v, want one parry", state)
	}
	if stats := a.Stats(); stats.Parries != 1 {
		t.Fatalf("parries = %d, want 1", stats.Parries)
	}
}
