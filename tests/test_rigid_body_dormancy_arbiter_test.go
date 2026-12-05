package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch62-go-game-dev-07"
)

func newDormancyArbiter(cfg impl.DormancyConfig) *impl.RigidBodyDormancyArbiter {
	return impl.NewRigidBodyDormancyArbiter(cfg)
}

func dormancyLimits() impl.DormancyConfig {
	return impl.DormancyConfig{
		SleepSpeed:         0,
		SleepFrames:        2,
		WakeBudgetPerFrame: 10,
	}
}

func mustAddRigidBody(t *testing.T, a *impl.RigidBodyDormancyArbiter, id string, x, y int) {
	t.Helper()
	if err := a.AddBody(impl.RigidBody{ID: id, X: x, Y: y}); err != nil {
		t.Fatalf("AddBody(%q) failed: %v", id, err)
	}
}

func mustJoinBodies(t *testing.T, a *impl.RigidBodyDormancyArbiter, first, second string) {
	t.Helper()
	if err := a.AddContact(first, second); err != nil {
		t.Fatalf("AddContact(%q, %q) failed: %v", first, second, err)
	}
}

func mustStepFrame(t *testing.T, a *impl.RigidBodyDormancyArbiter, frame int, velocities map[string]impl.Velocity) impl.DormancyFrame {
	t.Helper()
	report, err := a.Step(frame, velocities)
	if err != nil {
		t.Fatalf("Step(%d) failed: %v", frame, err)
	}
	return report
}

func mustStrikeBody(t *testing.T, a *impl.RigidBodyDormancyArbiter, id string) {
	t.Helper()
	if err := a.Strike(id); err != nil {
		t.Fatalf("Strike(%q) failed: %v", id, err)
	}
}

func mustBodyView(t *testing.T, a *impl.RigidBodyDormancyArbiter, id string) impl.BodyView {
	t.Helper()
	view, ok := a.Body(id)
	if !ok {
		t.Fatalf("Body(%q) reported a missing body", id)
	}
	return view
}

func TestAddBodyValidatesAndRejectsDuplicates(t *testing.T) {
	a := newDormancyArbiter(dormancyLimits())
	if err := a.AddBody(impl.RigidBody{ID: " "}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank body error = %v, want ErrInvalidRequest", err)
	}
	mustAddRigidBody(t, a, "body-a", 1, 2)
	if err := a.AddBody(impl.RigidBody{ID: "body-a"}); !errors.Is(err, impl.ErrBodyExists) {
		t.Fatalf("duplicate body error = %v, want ErrBodyExists", err)
	}
	view := mustBodyView(t, a, "body-a")
	if view.State != impl.BodyActive || view.X != 1 || view.Y != 2 || view.LowSpeedFrames != 0 {
		t.Fatalf("body view = %+v, want an active body at (1,2)", view)
	}
	if err := a.RemoveBody("body-ghost"); !errors.Is(err, impl.ErrBodyNotFound) {
		t.Fatalf("remove unknown body error = %v, want ErrBodyNotFound", err)
	}
	if err := a.RemoveBody("body-a"); err != nil {
		t.Fatalf("RemoveBody(body-a) failed: %v", err)
	}
	if _, ok := a.Body("body-a"); ok {
		t.Fatal("removed body is still present")
	}
	if stats := a.Stats(); stats.Bodies != 0 {
		t.Fatalf("stats = %+v, want no bodies", stats)
	}
}

func TestAddContactValidatesAndIsIdempotent(t *testing.T) {
	a := newDormancyArbiter(dormancyLimits())
	mustAddRigidBody(t, a, "body-a", 0, 0)
	mustAddRigidBody(t, a, "body-b", 1, 0)
	if err := a.AddContact("", "body-a"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank contact error = %v, want ErrInvalidRequest", err)
	}
	if err := a.AddContact("body-a", "body-a"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("self contact error = %v, want ErrInvalidRequest", err)
	}
	if err := a.AddContact("body-a", "body-ghost"); !errors.Is(err, impl.ErrBodyNotFound) {
		t.Fatalf("unknown contact error = %v, want ErrBodyNotFound", err)
	}
	mustJoinBodies(t, a, "body-a", "body-b")
	mustJoinBodies(t, a, "body-b", "body-a")
	if stats := a.Stats(); stats.Contacts != 1 {
		t.Fatalf("contacts = %d, want one undirected edge", stats.Contacts)
	}
	if err := a.RemoveContact("body-a", "body-b"); err != nil {
		t.Fatalf("RemoveContact failed: %v", err)
	}
	if err := a.RemoveContact("body-a", "body-b"); err != nil {
		t.Fatalf("second RemoveContact failed: %v", err)
	}
	if stats := a.Stats(); stats.Contacts != 0 {
		t.Fatalf("contacts after removal = %d, want zero", stats.Contacts)
	}
	if err := a.RemoveContact("body-a", "body-ghost"); !errors.Is(err, impl.ErrBodyNotFound) {
		t.Fatalf("unknown removal error = %v, want ErrBodyNotFound", err)
	}
}

func TestStepEnforcesFrameOrder(t *testing.T) {
	a := newDormancyArbiter(dormancyLimits())
	mustAddRigidBody(t, a, "body-a", 0, 0)
	if _, err := a.Step(0, nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero frame error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.Step(2, nil); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("skipped frame error = %v, want ErrFrameOrder", err)
	}
	mustStepFrame(t, a, 1, nil)
	if _, err := a.Step(1, nil); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("repeated frame error = %v, want ErrFrameOrder", err)
	}
	if _, err := a.Step(3, nil); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("future frame error = %v, want ErrFrameOrder", err)
	}
	mustStepFrame(t, a, 2, nil)
}

func TestActiveBodiesIntegrateVelocity(t *testing.T) {
	cfg := dormancyLimits()
	cfg.SleepFrames = 5
	a := newDormancyArbiter(cfg)
	mustAddRigidBody(t, a, "body-a", 0, 0)
	mustAddRigidBody(t, a, "body-b", 5, 5)
	report := mustStepFrame(t, a, 1, map[string]impl.Velocity{
		"body-a": {VX: 2, VY: -1},
	})
	if !reflect.DeepEqual(report.Moved, []string{"body-a"}) {
		t.Fatalf("moved bodies = %v, want only body-a", report.Moved)
	}
	first := mustBodyView(t, a, "body-a")
	if first.X != 2 || first.Y != -1 {
		t.Fatalf("body-a position = (%d,%d), want (2,-1)", first.X, first.Y)
	}
	second := mustBodyView(t, a, "body-b")
	if second.X != 5 || second.Y != 5 {
		t.Fatalf("body-b position = (%d,%d), want (5,5)", second.X, second.Y)
	}
	if len(report.Woken) != 0 || len(report.Slept) != 0 {
		t.Fatalf("report = %+v, want no wake or sleep transitions", report)
	}
}

func TestIslandSleepsAfterLowSpeedWindow(t *testing.T) {
	a := newDormancyArbiter(dormancyLimits())
	mustAddRigidBody(t, a, "body-a", 0, 0)
	mustAddRigidBody(t, a, "body-b", 1, 0)
	mustJoinBodies(t, a, "body-a", "body-b")
	mustStepFrame(t, a, 1, nil)
	first := mustBodyView(t, a, "body-a")
	if first.State != impl.BodyCandidate || first.LowSpeedFrames != 1 {
		t.Fatalf("first frame body = %+v, want a candidate with one low-speed frame", first)
	}
	report := mustStepFrame(t, a, 2, nil)
	if !reflect.DeepEqual(report.Slept, []string{"body-a", "body-b"}) {
		t.Fatalf("slept bodies = %v, want the whole island", report.Slept)
	}
	for _, id := range []string{"body-a", "body-b"} {
		view := mustBodyView(t, a, id)
		if view.State != impl.BodySleeping || view.LowSpeedFrames != 0 {
			t.Fatalf("%s = %+v, want a sleeping body with a cleared counter", id, view)
		}
	}
	stats := a.Stats()
	if stats.SleepingBodies != 2 || stats.SleepEvents != 1 {
		t.Fatalf("stats = %+v, want two sleeping bodies and one sleep event", stats)
	}
}

func TestSpeedSpikeResetsIslandCounter(t *testing.T) {
	a := newDormancyArbiter(dormancyLimits())
	mustAddRigidBody(t, a, "body-a", 0, 0)
	mustAddRigidBody(t, a, "body-b", 1, 0)
	mustJoinBodies(t, a, "body-a", "body-b")
	mustStepFrame(t, a, 1, nil)
	mustStepFrame(t, a, 2, map[string]impl.Velocity{
		"body-b": {VX: 1, VY: 0},
	})
	for _, id := range []string{"body-a", "body-b"} {
		view := mustBodyView(t, a, id)
		if view.State == impl.BodySleeping || view.LowSpeedFrames != 0 {
			t.Fatalf("%s = %+v, want a reset low-speed counter", id, view)
		}
	}
	mustStepFrame(t, a, 3, nil)
	if view := mustBodyView(t, a, "body-a"); view.State == impl.BodySleeping {
		t.Fatalf("body slept one frame too early: %+v", view)
	}
	report := mustStepFrame(t, a, 4, nil)
	if !reflect.DeepEqual(report.Slept, []string{"body-a", "body-b"}) {
		t.Fatalf("slept bodies = %v, want the whole island", report.Slept)
	}
	if stats := a.Stats(); stats.SleepEvents != 1 {
		t.Fatalf("sleep events = %d, want one", stats.SleepEvents)
	}
}

func TestIsolatedBodySleepsAlone(t *testing.T) {
	a := newDormancyArbiter(dormancyLimits())
	mustAddRigidBody(t, a, "body-solo", 3, 4)
	mustStepFrame(t, a, 1, nil)
	if view := mustBodyView(t, a, "body-solo"); view.State != impl.BodyCandidate {
		t.Fatalf("body = %+v, want a candidate", view)
	}
	report := mustStepFrame(t, a, 2, nil)
	if !reflect.DeepEqual(report.Slept, []string{"body-solo"}) {
		t.Fatalf("slept bodies = %v, want the isolated body", report.Slept)
	}
	island, ok := a.Island("body-solo")
	if !ok || !island.Sleeping || !reflect.DeepEqual(island.Members, []string{"body-solo"}) {
		t.Fatalf("island = %+v/%v, want a sleeping single-member island", island, ok)
	}
}

func TestStrikeWakesWholeIsland(t *testing.T) {
	a := newDormancyArbiter(dormancyLimits())
	for _, id := range []string{"body-a", "body-b", "body-c", "body-d"} {
		mustAddRigidBody(t, a, id, 0, 0)
	}
	mustJoinBodies(t, a, "body-a", "body-b")
	mustJoinBodies(t, a, "body-b", "body-c")
	mustJoinBodies(t, a, "body-c", "body-d")
	mustStepFrame(t, a, 1, nil)
	mustStepFrame(t, a, 2, nil)
	mustStrikeBody(t, a, "body-a")
	report := mustStepFrame(t, a, 3, nil)
	if !reflect.DeepEqual(report.Woken, []string{"body-b", "body-c", "body-d"}) {
		t.Fatalf("woken bodies = %v, want the rest of the island in identifier order", report.Woken)
	}
	if report.Pending != 0 {
		t.Fatalf("pending wakes = %d, want zero", report.Pending)
	}
	stats := a.Stats()
	if stats.WakeEvents != 4 || stats.SleepingBodies != 0 {
		t.Fatalf("stats = %+v, want four wake events and no sleeping bodies", stats)
	}
}

func TestStrikeValidatesAndIgnoresActiveBody(t *testing.T) {
	a := newDormancyArbiter(dormancyLimits())
	if err := a.Strike(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank strike error = %v, want ErrInvalidRequest", err)
	}
	mustAddRigidBody(t, a, "body-a", 0, 0)
	if err := a.Strike("body-ghost"); !errors.Is(err, impl.ErrBodyNotFound) {
		t.Fatalf("unknown strike error = %v, want ErrBodyNotFound", err)
	}
	mustStrikeBody(t, a, "body-a")
	mustStrikeBody(t, a, "body-a")
	if stats := a.Stats(); stats.WakeEvents != 0 {
		t.Fatalf("wake events = %d, want zero for active bodies", stats.WakeEvents)
	}
	if view := mustBodyView(t, a, "body-a"); view.State != impl.BodyActive {
		t.Fatalf("body = %+v, want active", view)
	}
}

func TestRemoveBodyDropsContacts(t *testing.T) {
	a := newDormancyArbiter(dormancyLimits())
	mustAddRigidBody(t, a, "body-a", 0, 0)
	mustAddRigidBody(t, a, "body-b", 1, 0)
	mustAddRigidBody(t, a, "body-c", 2, 0)
	mustJoinBodies(t, a, "body-a", "body-b")
	mustJoinBodies(t, a, "body-b", "body-c")
	if err := a.RemoveBody("body-b"); err != nil {
		t.Fatalf("RemoveBody(body-b) failed: %v", err)
	}
	stats := a.Stats()
	if stats.Bodies != 2 || stats.Contacts != 0 || stats.Islands != 2 {
		t.Fatalf("stats = %+v, want two bodies, no contacts and two islands", stats)
	}
	if _, ok := a.Body("body-b"); ok {
		t.Fatal("removed body still exists")
	}
}

func TestRemoveContactSplitsIslands(t *testing.T) {
	a := newDormancyArbiter(dormancyLimits())
	mustAddRigidBody(t, a, "body-a", 0, 0)
	mustAddRigidBody(t, a, "body-b", 1, 0)
	mustAddRigidBody(t, a, "body-c", 2, 0)
	mustJoinBodies(t, a, "body-a", "body-b")
	mustJoinBodies(t, a, "body-b", "body-c")
	if islands := a.Islands(); len(islands) != 1 || !reflect.DeepEqual(islands[0].Members, []string{"body-a", "body-b", "body-c"}) {
		t.Fatalf("islands before removal = %+v, want one island", islands)
	}
	if err := a.RemoveContact("body-a", "body-b"); err != nil {
		t.Fatalf("RemoveContact failed: %v", err)
	}
	islands := a.Islands()
	if len(islands) != 2 {
		t.Fatalf("islands after removal = %+v, want two", islands)
	}
	if islands[0].MinID != "body-a" || !reflect.DeepEqual(islands[0].Members, []string{"body-a"}) {
		t.Fatalf("first island = %+v, want body-a alone", islands[0])
	}
	if islands[1].MinID != "body-b" || !reflect.DeepEqual(islands[1].Members, []string{"body-b", "body-c"}) {
		t.Fatalf("second island = %+v, want body-b with body-c", islands[1])
	}
}

func TestStatsAndIslandOrdering(t *testing.T) {
	a := newDormancyArbiter(dormancyLimits())
	mustAddRigidBody(t, a, "body-c", 0, 0)
	mustAddRigidBody(t, a, "body-a", 1, 0)
	mustAddRigidBody(t, a, "body-b", 2, 0)
	mustAddRigidBody(t, a, "body-d", 3, 0)
	mustJoinBodies(t, a, "body-d", "body-b")
	islands := a.Islands()
	if len(islands) != 3 {
		t.Fatalf("islands = %+v, want three", islands)
	}
	if islands[0].MinID != "body-a" || islands[1].MinID != "body-b" || islands[2].MinID != "body-c" {
		t.Fatalf("island order = %+v, want body-a, body-b, body-c", islands)
	}
	if !reflect.DeepEqual(islands[1].Members, []string{"body-b", "body-d"}) {
		t.Fatalf("second island members = %v, want sorted members", islands[1].Members)
	}
	stats := a.Stats()
	if stats.Bodies != 4 || stats.Contacts != 1 || stats.Islands != 3 || stats.Frames != 0 {
		t.Fatalf("stats = %+v, want four bodies, one contact, three islands", stats)
	}
	mustStepFrame(t, a, 1, nil)
	if stats := a.Stats(); stats.Frames != 1 || stats.SleepingBodies != 0 {
		t.Fatalf("stats after step = %+v, want one frame and no sleeping bodies", stats)
	}
}

func TestSnapshotRestorePreservesSleepState(t *testing.T) {
	a := newDormancyArbiter(dormancyLimits())
	mustAddRigidBody(t, a, "body-a", 0, 0)
	mustAddRigidBody(t, a, "body-b", 1, 0)
	mustJoinBodies(t, a, "body-a", "body-b")
	mustStepFrame(t, a, 1, nil)
	mustStepFrame(t, a, 2, nil)
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newDormancyArbiter(impl.DormancyConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != a.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), a.Config())
	}
	if restored.Stats() != a.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), a.Stats())
	}
	for _, id := range []string{"body-a", "body-b"} {
		if view := mustBodyView(t, restored, id); view.State != impl.BodySleeping {
			t.Fatalf("restored %s = %+v, want sleeping", id, view)
		}
	}
	mustStrikeBody(t, restored, "body-a")
	report := mustStepFrame(t, restored, 3, nil)
	if !reflect.DeepEqual(report.Woken, []string{"body-b"}) {
		t.Fatalf("woken after restore = %v, want body-b", report.Woken)
	}
	if stats := restored.Stats(); stats.WakeEvents != 2 {
		t.Fatalf("wake events after restore = %d, want two", stats.WakeEvents)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	a := newDormancyArbiter(dormancyLimits())
	mustAddRigidBody(t, a, "body-a", 2, 3)
	mustStepFrame(t, a, 1, nil)
	if err := a.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("empty restore error = %v, want ErrBadSnapshot", err)
	}
	view := mustBodyView(t, a, "body-a")
	if view.X != 2 || view.Y != 3 || view.LowSpeedFrames != 1 {
		t.Fatalf("body after bad restore = %+v, want the original state", view)
	}
	if stats := a.Stats(); stats.Frames != 1 {
		t.Fatalf("frames after bad restore = %d, want one", stats.Frames)
	}
	mustStepFrame(t, a, 2, nil)
}

func TestConcurrentStrikeWakesOnce(t *testing.T) {
	a := newDormancyArbiter(dormancyLimits())
	mustAddRigidBody(t, a, "body-a", 0, 0)
	mustStepFrame(t, a, 1, nil)
	mustStepFrame(t, a, 2, nil)
	if view := mustBodyView(t, a, "body-a"); view.State != impl.BodySleeping {
		t.Fatalf("body before strike = %+v, want sleeping", view)
	}

	const workers = 32
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = a.Strike("body-a")
		}()
	}
	wg.Wait()
	if stats := a.Stats(); stats.WakeEvents != 1 || stats.PendingWakes != 0 {
		t.Fatalf("stats after concurrent strikes = %+v, want one wake event", stats)
	}
	if view := mustBodyView(t, a, "body-a"); view.State != impl.BodyActive {
		t.Fatalf("body after strike = %+v, want active", view)
	}
}
