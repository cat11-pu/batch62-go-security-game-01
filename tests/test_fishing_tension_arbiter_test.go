package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch62-go-game-dev-14"
)

func newFishingArbiter(tensionLimit, reelTarget int) *impl.FishingTensionArbiter {
	return impl.NewFishingTensionArbiter(impl.FishingConfig{
		TensionLimit:    tensionLimit,
		ReelTarget:      reelTarget,
		ReelGain:        2,
		StruggleTension: 15,
		MaxOpsPerFrame:  3,
		PhaseTable: []impl.PhaseSpan{
			{Kind: impl.PhaseStruggle, Frames: 4},
			{Kind: impl.PhaseRest, Frames: 2},
		},
	})
}

func mustFishingFrame(t *testing.T, a *impl.FishingTensionArbiter, frame int64) {
	t.Helper()
	if err := a.SetFrame(frame); err != nil {
		t.Fatalf("SetFrame(%d) failed: %v", frame, err)
	}
}

func mustCast(t *testing.T, a *impl.FishingTensionArbiter, playerID, castID string) impl.FishingSession {
	t.Helper()
	session, err := a.Cast(playerID, castID)
	if err != nil {
		t.Fatalf("Cast(%q, %q) failed: %v", playerID, castID, err)
	}
	return session
}

func mustBite(t *testing.T, a *impl.FishingTensionArbiter, playerID string) impl.FishingSession {
	t.Helper()
	session, err := a.Bite(playerID)
	if err != nil {
		t.Fatalf("Bite(%q) failed: %v", playerID, err)
	}
	return session
}

func mustReel(t *testing.T, a *impl.FishingTensionArbiter, playerID string, opNo int64) impl.FishingSession {
	t.Helper()
	session, err := a.Reel(playerID, opNo)
	if err != nil {
		t.Fatalf("Reel(%q, %d) failed: %v", playerID, opNo, err)
	}
	return session
}

func TestCastValidatesAndSingleSession(t *testing.T) {
	a := newFishingArbiter(100, 10)
	mustFishingFrame(t, a, 10)
	if _, err := a.Cast(" ", "cast-1"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank player error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.Cast("player-1", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank cast error = %v, want ErrInvalidRequest", err)
	}
	first := mustCast(t, a, "player-1", "cast-1")
	if first.State != impl.FishWaiting || first.CastFrame != 10 || first.PlayerID != "player-1" {
		t.Fatalf("first session = %+v, want waiting at frame 10", first)
	}
	if _, err := a.Cast("player-1", "cast-2"); !errors.Is(err, impl.ErrAlreadyFishing) {
		t.Fatalf("second cast error = %v, want ErrAlreadyFishing", err)
	}
	mustCast(t, a, "player-2", "cast-2")
	if stats := a.Stats(); stats.Casts != 2 || stats.Waiting != 2 {
		t.Fatalf("stats = %+v, want two waiting casts", stats)
	}
}

func TestBiteStartsFightAndRejectsWrongState(t *testing.T) {
	a := newFishingArbiter(100, 10)
	mustFishingFrame(t, a, 10)
	if _, err := a.Bite("player-ghost"); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("unknown bite error = %v, want ErrSessionNotFound", err)
	}
	mustCast(t, a, "player-1", "cast-1")
	fighting := mustBite(t, a, "player-1")
	if fighting.State != impl.FishFighting || fighting.HookFrame != 10 || fighting.Phase != impl.PhaseStruggle {
		t.Fatalf("fighting session = %+v, want struggle phase hooked at frame 10", fighting)
	}
	if _, err := a.Bite("player-1"); !errors.Is(err, impl.ErrNotWaiting) {
		t.Fatalf("second bite error = %v, want ErrNotWaiting", err)
	}
	if stats := a.Stats(); stats.Fighting != 1 || stats.Waiting != 0 {
		t.Fatalf("stats = %+v, want one fighting session", stats)
	}
}

func TestReelRequiresFightingSession(t *testing.T) {
	a := newFishingArbiter(100, 10)
	mustFishingFrame(t, a, 10)
	if _, err := a.Reel("player-ghost", 1); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("unknown reel error = %v, want ErrSessionNotFound", err)
	}
	mustCast(t, a, "player-1", "cast-1")
	if _, err := a.Reel("player-1", 1); !errors.Is(err, impl.ErrNotFighting) {
		t.Fatalf("reel while waiting error = %v, want ErrNotFighting", err)
	}
	mustBite(t, a, "player-1")
	if _, err := a.Reel("player-1", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero operation error = %v, want ErrInvalidRequest", err)
	}
}

func TestReelSettlesOnAdvance(t *testing.T) {
	a := newFishingArbiter(100, 10)
	mustFishingFrame(t, a, 10)
	mustCast(t, a, "player-1", "cast-1")
	mustBite(t, a, "player-1")
	pending := mustReel(t, a, "player-1", 1)
	if pending.PendingOps != 1 || pending.SettledOps != 0 {
		t.Fatalf("pending session = %+v, want one pending operation", pending)
	}
	if _, err := a.AdvanceTo(11); err != nil {
		t.Fatalf("AdvanceTo(11) failed: %v", err)
	}
	session, ok := a.Session("player-1")
	if !ok || session.Tension != 15 || session.Reel != 2 || session.SettledOps != 1 || session.LastOpNo != 1 {
		t.Fatalf("session after settle = %+v/%v, want tension 15, reel 2 and one settled op", session, ok)
	}
	if stats := a.Stats(); stats.Ops != 1 {
		t.Fatalf("settled ops = %d, want 1", stats.Ops)
	}
}

func TestTensionLimitBreaksLine(t *testing.T) {
	a := newFishingArbiter(20, 10)
	mustFishingFrame(t, a, 10)
	mustCast(t, a, "player-1", "cast-1")
	mustBite(t, a, "player-1")
	mustReel(t, a, "player-1", 1)
	if _, err := a.AdvanceTo(11); err != nil {
		t.Fatalf("AdvanceTo(11) failed: %v", err)
	}
	mustReel(t, a, "player-1", 2)
	if _, err := a.AdvanceTo(12); err != nil {
		t.Fatalf("AdvanceTo(12) failed: %v", err)
	}
	session, ok := a.Session("player-1")
	if !ok || session.State != impl.FishBroken {
		t.Fatalf("session = %+v/%v, want broken line", session, ok)
	}
	if session.Tension < 20 || session.Reel >= 10 {
		t.Fatalf("broken session = %+v, want tension at limit and reel below target", session)
	}
	if stats := a.Stats(); stats.Broken != 1 || stats.Caught != 0 {
		t.Fatalf("stats = %+v, want one broken line and no catch", stats)
	}
}

func TestReelProgressCatchesFish(t *testing.T) {
	a := newFishingArbiter(1000, 4)
	mustFishingFrame(t, a, 10)
	mustCast(t, a, "player-1", "cast-1")
	mustBite(t, a, "player-1")
	mustReel(t, a, "player-1", 1)
	if _, err := a.AdvanceTo(11); err != nil {
		t.Fatalf("AdvanceTo(11) failed: %v", err)
	}
	mustReel(t, a, "player-1", 2)
	if _, err := a.AdvanceTo(12); err != nil {
		t.Fatalf("AdvanceTo(12) failed: %v", err)
	}
	session, ok := a.Session("player-1")
	if !ok || session.State != impl.FishCaught || session.Reel < 4 {
		t.Fatalf("session = %+v/%v, want caught fish with full reel", session, ok)
	}
	if session.Tension >= 1000 {
		t.Fatalf("caught session tension = %d, want below limit", session.Tension)
	}
	if stats := a.Stats(); stats.Caught != 1 || stats.Broken != 0 {
		t.Fatalf("stats = %+v, want one catch and no broken line", stats)
	}
}

func TestEndCastAbandonsSession(t *testing.T) {
	a := newFishingArbiter(100, 10)
	mustFishingFrame(t, a, 10)
	mustCast(t, a, "player-1", "cast-1")
	mustBite(t, a, "player-1")
	ended, err := a.EndCast("player-1")
	if err != nil {
		t.Fatalf("EndCast failed: %v", err)
	}
	if ended.State != impl.FishEnded {
		t.Fatalf("ended session = %+v, want ended without catch", ended)
	}
	if _, err := a.Reel("player-1", 1); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("reel after end error = %v, want ErrSessionClosed", err)
	}
	if stats := a.Stats(); stats.Ended != 1 || stats.Fighting != 0 {
		t.Fatalf("stats = %+v, want one ended session", stats)
	}
	mustCast(t, a, "player-1", "cast-2")
}

func TestReelAfterSessionClosedRejected(t *testing.T) {
	a := newFishingArbiter(1000, 2)
	mustFishingFrame(t, a, 10)
	mustCast(t, a, "player-1", "cast-1")
	mustBite(t, a, "player-1")
	mustReel(t, a, "player-1", 1)
	if _, err := a.AdvanceTo(11); err != nil {
		t.Fatalf("AdvanceTo failed: %v", err)
	}
	session, _ := a.Session("player-1")
	if session.State != impl.FishCaught {
		t.Fatalf("state = %q, want caught", session.State)
	}
	if _, err := a.Reel("player-1", 2); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("reel after catch error = %v, want ErrSessionClosed", err)
	}
	if _, err := a.EndCast("player-1"); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("end after catch error = %v, want ErrSessionClosed", err)
	}
}

func TestSameFrameOnlySmallestOpSettles(t *testing.T) {
	a := newFishingArbiter(100, 10)
	mustFishingFrame(t, a, 10)
	mustCast(t, a, "player-1", "cast-1")
	mustBite(t, a, "player-1")
	mustReel(t, a, "player-1", 9)
	mustReel(t, a, "player-1", 4)
	if _, err := a.AdvanceTo(11); err != nil {
		t.Fatalf("AdvanceTo failed: %v", err)
	}
	session, _ := a.Session("player-1")
	if session.SettledOps != 1 || session.LastOpNo != 4 {
		t.Fatalf("session = %+v, want only operation 4 settled", session)
	}
	if session.Tension != 15 || session.Reel != 2 {
		t.Fatalf("session values = %+v, want a single application", session)
	}
}

func TestRepeatedOpNumberIsIdempotent(t *testing.T) {
	a := newFishingArbiter(100, 10)
	mustFishingFrame(t, a, 10)
	mustCast(t, a, "player-1", "cast-1")
	mustBite(t, a, "player-1")
	mustReel(t, a, "player-1", 5)
	repeated := mustReel(t, a, "player-1", 5)
	if repeated.PendingOps != 1 {
		t.Fatalf("pending operations = %d, want 1 after repeated submission", repeated.PendingOps)
	}
	if _, err := a.AdvanceTo(11); err != nil {
		t.Fatalf("AdvanceTo failed: %v", err)
	}
	session, _ := a.Session("player-1")
	if session.SettledOps != 1 || session.Tension != 15 || session.Reel != 2 {
		t.Fatalf("session = %+v, want one settled operation", session)
	}
}

func TestOutOfOrderOpRejected(t *testing.T) {
	a := newFishingArbiter(100, 10)
	mustFishingFrame(t, a, 10)
	mustCast(t, a, "player-1", "cast-1")
	mustBite(t, a, "player-1")
	mustReel(t, a, "player-1", 5)
	if _, err := a.AdvanceTo(11); err != nil {
		t.Fatalf("AdvanceTo failed: %v", err)
	}
	before, _ := a.Session("player-1")
	if _, err := a.Reel("player-1", 3); !errors.Is(err, impl.ErrOutOfOrder) {
		t.Fatalf("backwards operation error = %v, want ErrOutOfOrder", err)
	}
	after, _ := a.Session("player-1")
	if after.Tension != before.Tension || after.Reel != before.Reel || after.SettledOps != before.SettledOps {
		t.Fatalf("session after rejected op = %+v, want %+v", after, before)
	}
}

func TestPerFrameOpBudget(t *testing.T) {
	a := newFishingArbiter(100, 10)
	mustFishingFrame(t, a, 10)
	mustCast(t, a, "player-1", "cast-1")
	mustBite(t, a, "player-1")
	mustReel(t, a, "player-1", 1)
	mustReel(t, a, "player-1", 2)
	mustReel(t, a, "player-1", 3)
	if _, err := a.Reel("player-1", 4); !errors.Is(err, impl.ErrOpBudget) {
		t.Fatalf("over-budget operation error = %v, want ErrOpBudget", err)
	}
	if _, err := a.AdvanceTo(11); err != nil {
		t.Fatalf("AdvanceTo failed: %v", err)
	}
	session, _ := a.Session("player-1")
	if session.SettledOps != 1 || session.LastOpNo != 1 {
		t.Fatalf("session = %+v, want only the smallest operation settled", session)
	}
}

func TestAdvanceToRejectsBackwards(t *testing.T) {
	a := newFishingArbiter(100, 10)
	mustFishingFrame(t, a, 10)
	mustCast(t, a, "player-1", "cast-1")
	mustBite(t, a, "player-1")
	mustReel(t, a, "player-1", 1)
	if _, err := a.AdvanceTo(11); err != nil {
		t.Fatalf("AdvanceTo(11) failed: %v", err)
	}
	before, _ := a.Session("player-1")
	if _, err := a.AdvanceTo(10); !errors.Is(err, impl.ErrFrameBackwards) {
		t.Fatalf("backwards advance error = %v, want ErrFrameBackwards", err)
	}
	after, _ := a.Session("player-1")
	if after.Tension != before.Tension || after.Reel != before.Reel || after.SettledOps != before.SettledOps {
		t.Fatalf("session after rejected advance = %+v, want %+v", after, before)
	}
}

func TestSnapshotRestorePreservesFight(t *testing.T) {
	a := newFishingArbiter(100, 10)
	mustFishingFrame(t, a, 10)
	mustCast(t, a, "player-1", "cast-1")
	mustBite(t, a, "player-1")
	mustReel(t, a, "player-1", 1)
	if _, err := a.AdvanceTo(11); err != nil {
		t.Fatalf("AdvanceTo failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newFishingArbiter(100, 10)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !reflect.DeepEqual(restored.Config(), a.Config()) {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), a.Config())
	}
	session, ok := restored.Session("player-1")
	if !ok || session.State != impl.FishFighting || session.Tension != 15 || session.Reel != 2 || session.HookFrame != 10 {
		t.Fatalf("restored session = %+v/%v, want the ongoing fight", session, ok)
	}
	mustReel(t, restored, "player-1", 2)
	if _, err := restored.AdvanceTo(12); err != nil {
		t.Fatalf("AdvanceTo after restore failed: %v", err)
	}
	continued, _ := restored.Session("player-1")
	if continued.Tension != 30 || continued.Reel != 4 || continued.SettledOps != 2 {
		t.Fatalf("continued session = %+v, want second operation settled", continued)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	after, _ := restored.Session("player-1")
	if after.Tension != 30 || after.Reel != 4 {
		t.Fatalf("session after bad restore = %+v, want previous state intact", after)
	}
}

func TestConcurrentReelSameOpSettlesOnce(t *testing.T) {
	a := newFishingArbiter(100, 10)
	mustFishingFrame(t, a, 10)
	mustCast(t, a, "player-1", "cast-1")
	mustBite(t, a, "player-1")
	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := a.Reel("player-1", 1)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent reel error = %v, want nil", err)
		}
	}
	if _, err := a.AdvanceTo(11); err != nil {
		t.Fatalf("AdvanceTo failed: %v", err)
	}
	session, _ := a.Session("player-1")
	if session.SettledOps != 1 || session.Tension != 15 || session.Reel != 2 {
		t.Fatalf("session = %+v, want a single settled operation", session)
	}
	if stats := a.Stats(); stats.Ops != 1 {
		t.Fatalf("settled ops = %d, want 1", stats.Ops)
	}
}
