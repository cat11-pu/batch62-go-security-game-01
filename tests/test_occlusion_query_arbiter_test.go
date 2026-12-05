package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch62-go-game-render-02"
)

func newArbiter(latency, budget, threshold int) *impl.OcclusionQueryArbiter {
	return impl.NewOcclusionQueryArbiter(impl.QueryConfig{
		LatencyFrames:      latency,
		MaxQueriesPerFrame: budget,
		HideThreshold:      threshold,
	})
}

func mustRegister(t *testing.T, a *impl.OcclusionQueryArbiter, id string) {
	t.Helper()
	if err := a.Register(id); err != nil {
		t.Fatalf("Register(%q) failed: %v", id, err)
	}
}

func mustBeginFrame(t *testing.T, a *impl.OcclusionQueryArbiter, frame int) {
	t.Helper()
	if err := a.BeginFrame(frame); err != nil {
		t.Fatalf("BeginFrame(%d) failed: %v", frame, err)
	}
}

func mustSubmit(t *testing.T, a *impl.OcclusionQueryArbiter, id string) impl.QueryTicket {
	t.Helper()
	ticket, err := a.Submit(id)
	if err != nil {
		t.Fatalf("Submit(%q) failed: %v", id, err)
	}
	return ticket
}

func mustReadback(t *testing.T, a *impl.OcclusionQueryArbiter, id string, generation uint64, samples int) impl.ReadbackOutcome {
	t.Helper()
	out, err := a.Readback(impl.QueryResult{ID: id, Generation: generation, Samples: samples})
	if err != nil {
		t.Fatalf("Readback(%q, gen %d) failed: %v", id, generation, err)
	}
	return out
}

func TestConfigAndInitialState(t *testing.T) {
	a := newArbiter(2, 3, 2)
	cfg := a.Config()
	if cfg.LatencyFrames != 2 || cfg.MaxQueriesPerFrame != 3 || cfg.HideThreshold != 2 {
		t.Fatalf("Config = %+v, want latency two, budget three and threshold two", cfg)
	}
	if got := a.Frame(); got != 0 {
		t.Fatalf("initial Frame = %d, want 0", got)
	}
	if got := a.VisibleSet(); len(got) != 0 {
		t.Fatalf("initial VisibleSet = %v, want empty", got)
	}
	if got := a.Pending(); len(got) != 0 {
		t.Fatalf("initial Pending = %v, want empty", got)
	}
	if got := a.Stats(); got != (impl.ArbiterStats{}) {
		t.Fatalf("initial Stats = %+v, want zero", got)
	}
	if _, err := a.Submit("hero"); !errors.Is(err, impl.ErrNoFrame) {
		t.Fatalf("Submit before BeginFrame error = %v, want ErrNoFrame", err)
	}
	if _, ok := a.Visibility("hero"); ok {
		t.Fatal("Visibility reported an unregistered object")
	}
}

func TestRegisterValidation(t *testing.T) {
	a := newArbiter(1, 0, 1)
	if err := a.Register("   "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank id error = %v, want ErrInvalidRequest", err)
	}
	mustRegister(t, a, "hero")
	if err := a.Register("hero"); !errors.Is(err, impl.ErrObjectExists) {
		t.Fatalf("duplicate id error = %v, want ErrObjectExists", err)
	}
	v, ok := a.Visibility("hero")
	if !ok {
		t.Fatal("Visibility missed the registered object")
	}
	if !v.Visible || v.Samples != 0 || v.MissStreak != 0 || v.Generation != 0 || v.Pending {
		t.Fatalf("new object visibility = %+v, want visible with zero counters", v)
	}
	if _, ok := a.Visibility("ghost"); ok {
		t.Fatal("Visibility reported an unknown object")
	}
	if got := a.Stats(); got.Visible != 1 || got.Hidden != 0 {
		t.Fatalf("stats after register = %+v, want one visible and zero hidden", got)
	}
}

func TestUnregisterIsIdempotent(t *testing.T) {
	a := newArbiter(2, 0, 1)
	mustRegister(t, a, "hero")
	mustRegister(t, a, "rock")
	mustBeginFrame(t, a, 1)
	ticket := mustSubmit(t, a, "hero")
	if err := a.Unregister("hero"); err != nil {
		t.Fatalf("Unregister failed: %v", err)
	}
	if err := a.Unregister("hero"); err != nil {
		t.Fatalf("second Unregister should succeed, got %v", err)
	}
	if err := a.Unregister("ghost"); !errors.Is(err, impl.ErrObjectUnknown) {
		t.Fatalf("unknown unregister error = %v, want ErrObjectUnknown", err)
	}
	if got := a.Stats().Discarded; got != 1 {
		t.Fatalf("discarded after unregister = %d, want 1", got)
	}
	if _, err := a.Readback(impl.QueryResult{ID: "hero", Generation: ticket.Generation, Samples: 4}); !errors.Is(err, impl.ErrStaleResult) {
		t.Fatalf("readback for unregistered object error = %v, want ErrStaleResult", err)
	}
	if got := a.Stats().Discarded; got != 2 {
		t.Fatalf("discarded after stale readback = %d, want 2", got)
	}
	if _, ok := a.Visibility("rock"); !ok {
		t.Fatal("Unregister removed an unrelated object")
	}
	if got := a.Pending(); len(got) != 0 {
		t.Fatalf("Pending = %v, want empty", got)
	}
}

func TestBeginFrameStrictlyIncreases(t *testing.T) {
	a := newArbiter(0, 0, 1)
	mustRegister(t, a, "hero")
	mustBeginFrame(t, a, 2)
	if err := a.BeginFrame(2); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("repeated frame error = %v, want ErrFrameOrder", err)
	}
	if err := a.BeginFrame(1); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("regressed frame error = %v, want ErrFrameOrder", err)
	}
	if got := a.Frame(); got != 2 {
		t.Fatalf("Frame = %d, want 2", got)
	}
	mustBeginFrame(t, a, 3)
	if got := a.Stats().Frames; got != 2 {
		t.Fatalf("frame counter = %d, want 2", got)
	}
}

func TestSubmitTicketFields(t *testing.T) {
	a := newArbiter(3, 0, 1)
	mustRegister(t, a, "hero")
	if _, err := a.Submit("hero"); !errors.Is(err, impl.ErrNoFrame) {
		t.Fatalf("Submit before frame error = %v, want ErrNoFrame", err)
	}
	mustBeginFrame(t, a, 4)
	if _, err := a.Submit("ghost"); !errors.Is(err, impl.ErrObjectUnknown) {
		t.Fatalf("Submit for unknown object error = %v, want ErrObjectUnknown", err)
	}
	ticket := mustSubmit(t, a, "hero")
	if ticket.ID != "hero" || ticket.Generation != 1 || ticket.Frame != 4 || ticket.DueFrame != 7 {
		t.Fatalf("ticket = %+v, want hero generation one frame four due seven", ticket)
	}
	v, ok := a.Visibility("hero")
	if !ok || !v.Pending || v.Generation != 1 {
		t.Fatalf("visibility after submit = %+v ok=%v, want pending generation one", v, ok)
	}
	pending := a.Pending()
	if len(pending) != 1 || pending[0] != "hero" {
		t.Fatalf("Pending = %v, want [hero]", pending)
	}
	if got := a.Stats().Issued; got != 1 {
		t.Fatalf("issued = %d, want 1", got)
	}
}

func TestQueryBudgetPerFrame(t *testing.T) {
	a := newArbiter(1, 2, 1)
	for _, id := range []string{"alpha", "bravo", "charlie"} {
		mustRegister(t, a, id)
	}
	mustBeginFrame(t, a, 1)
	mustSubmit(t, a, "alpha")
	mustSubmit(t, a, "bravo")
	if _, err := a.Submit("charlie"); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("over-budget submit error = %v, want ErrBudgetExhausted", err)
	}
	v, ok := a.Visibility("charlie")
	if !ok || v.Generation != 0 || v.Pending {
		t.Fatalf("over-budget object visibility = %+v ok=%v, want untouched generation zero", v, ok)
	}
	if got := a.Stats().Issued; got != 2 {
		t.Fatalf("issued after budget stop = %d, want 2", got)
	}
	mustBeginFrame(t, a, 2)
	ticket := mustSubmit(t, a, "charlie")
	if ticket.Generation != 1 || ticket.DueFrame != 3 {
		t.Fatalf("next-frame ticket = %+v, want generation one due three", ticket)
	}
	mustSubmit(t, a, "alpha")
	if _, err := a.Submit("bravo"); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("second over-budget submit error = %v, want ErrBudgetExhausted", err)
	}
}

func TestResubmitInvalidatesOlderGeneration(t *testing.T) {
	a := newArbiter(2, 0, 1)
	mustRegister(t, a, "hero")
	mustBeginFrame(t, a, 1)
	first := mustSubmit(t, a, "hero")
	mustBeginFrame(t, a, 2)
	second := mustSubmit(t, a, "hero")
	if first.Generation != 1 || second.Generation != 2 || second.DueFrame != 4 {
		t.Fatalf("tickets = %+v and %+v, want generations one and two with due four", first, second)
	}
	if got := a.Stats().Discarded; got != 1 {
		t.Fatalf("discarded after resubmit = %d, want 1", got)
	}
	if _, err := a.Readback(impl.QueryResult{ID: "hero", Generation: first.Generation, Samples: 9}); !errors.Is(err, impl.ErrStaleResult) {
		t.Fatalf("old generation readback error = %v, want ErrStaleResult", err)
	}
	if got := a.Stats().Discarded; got != 2 {
		t.Fatalf("discarded after old readback = %d, want 2", got)
	}
	v, ok := a.Visibility("hero")
	if !ok || !v.Visible || v.Samples != 0 {
		t.Fatalf("visibility after stale readback = %+v ok=%v, want still visible and untouched", v, ok)
	}
	if pending := a.Pending(); len(pending) != 1 || pending[0] != "hero" {
		t.Fatalf("Pending = %v, want only the latest generation", pending)
	}
	mustBeginFrame(t, a, 4)
	out := mustReadback(t, a, "hero", second.Generation, 4)
	if out.Generation != 2 || out.Samples != 4 || !out.Visible || out.Changed {
		t.Fatalf("outcome = %+v, want generation two samples four visible unchanged", out)
	}
}

func TestResultTooEarlyKeepsInFlight(t *testing.T) {
	a := newArbiter(2, 0, 1)
	mustRegister(t, a, "hero")
	mustBeginFrame(t, a, 1)
	ticket := mustSubmit(t, a, "hero")
	mustBeginFrame(t, a, 2)
	if _, err := a.Readback(impl.QueryResult{ID: "hero", Generation: ticket.Generation, Samples: 5}); !errors.Is(err, impl.ErrResultTooEarly) {
		t.Fatalf("early readback error = %v, want ErrResultTooEarly", err)
	}
	v, ok := a.Visibility("hero")
	if !ok || !v.Pending || v.Samples != 0 {
		t.Fatalf("visibility after early readback = %+v ok=%v, want pending with zero samples", v, ok)
	}
	if got := a.Stats().Retired; got != 0 {
		t.Fatalf("retired after early readback = %d, want 0", got)
	}
	mustBeginFrame(t, a, 3)
	out := mustReadback(t, a, "hero", ticket.Generation, 5)
	if out.Samples != 5 || !out.Visible {
		t.Fatalf("outcome = %+v, want samples five and visible", out)
	}
	v, _ = a.Visibility("hero")
	if v.Pending {
		t.Fatalf("visibility still pending after due readback: %+v", v)
	}
	if got := a.Stats().Retired; got != 1 {
		t.Fatalf("retired = %d, want 1", got)
	}
}

func TestPositiveSamplesVisibleAndZeroLatency(t *testing.T) {
	a := newArbiter(0, 0, 1)
	mustRegister(t, a, "hero")
	mustBeginFrame(t, a, 1)
	ticket := mustSubmit(t, a, "hero")
	if ticket.DueFrame != 1 {
		t.Fatalf("due frame with zero latency = %d, want 1", ticket.DueFrame)
	}
	out := mustReadback(t, a, "hero", ticket.Generation, 6)
	if out.ID != "hero" || out.Generation != 1 || out.Samples != 6 || !out.Visible || out.MissStreak != 0 {
		t.Fatalf("outcome = %+v, want hero generation one samples six visible with zero streak", out)
	}
	v, ok := a.Visibility("hero")
	if !ok || !v.Visible || v.Samples != 6 || v.MissStreak != 0 || v.Pending || v.Generation != 1 {
		t.Fatalf("visibility = %+v ok=%v, want visible samples six generation one", v, ok)
	}
}

func TestHideThresholdConsecutiveMisses(t *testing.T) {
	a := newArbiter(0, 0, 3)
	mustRegister(t, a, "hero")
	mustBeginFrame(t, a, 1)
	first := mustSubmit(t, a, "hero")
	out := mustReadback(t, a, "hero", first.Generation, 0)
	if !out.Visible || out.MissStreak != 1 || out.Changed {
		t.Fatalf("first miss = %+v, want still visible with streak one", out)
	}
	second := mustSubmit(t, a, "hero")
	out = mustReadback(t, a, "hero", second.Generation, 0)
	if !out.Visible || out.MissStreak != 2 || out.Changed {
		t.Fatalf("second miss = %+v, want still visible with streak two", out)
	}
	third := mustSubmit(t, a, "hero")
	out = mustReadback(t, a, "hero", third.Generation, 0)
	if out.Visible || out.MissStreak != 3 || !out.Changed {
		t.Fatalf("third miss = %+v, want hidden with streak three", out)
	}
	if got := a.VisibleSet(); len(got) != 0 {
		t.Fatalf("VisibleSet = %v, want empty", got)
	}
	if st := a.Stats(); st.Visible != 0 || st.Hidden != 1 {
		t.Fatalf("stats = %+v, want zero visible and one hidden", st)
	}
	fourth := mustSubmit(t, a, "hero")
	v, ok := a.Visibility("hero")
	if !ok || v.Visible {
		t.Fatalf("visibility after resubmit = %+v ok=%v, want still hidden", v, ok)
	}
	out = mustReadback(t, a, "hero", fourth.Generation, 2)
	if !out.Visible || out.MissStreak != 0 || !out.Changed {
		t.Fatalf("recovery = %+v, want visible with reset streak", out)
	}
	if got := a.VisibleSet(); len(got) != 1 || got[0] != "hero" {
		t.Fatalf("VisibleSet = %v, want [hero]", got)
	}
}

func TestStaleAndBadResultsRejected(t *testing.T) {
	a := newArbiter(0, 0, 1)
	mustRegister(t, a, "hero")
	mustBeginFrame(t, a, 1)
	ticket := mustSubmit(t, a, "hero")
	if _, err := a.Readback(impl.QueryResult{ID: "hero", Generation: 99, Samples: 3}); !errors.Is(err, impl.ErrStaleResult) {
		t.Fatalf("wrong generation error = %v, want ErrStaleResult", err)
	}
	if _, err := a.Readback(impl.QueryResult{ID: "ghost", Generation: 1, Samples: 3}); !errors.Is(err, impl.ErrStaleResult) {
		t.Fatalf("unregistered id error = %v, want ErrStaleResult", err)
	}
	if _, err := a.Readback(impl.QueryResult{ID: "hero", Generation: ticket.Generation, Samples: -1}); !errors.Is(err, impl.ErrBadResult) {
		t.Fatalf("negative samples error = %v, want ErrBadResult", err)
	}
	v, ok := a.Visibility("hero")
	if !ok || !v.Visible || v.Samples != 0 || v.MissStreak != 0 || !v.Pending {
		t.Fatalf("visibility after rejected results = %+v ok=%v, want untouched and pending", v, ok)
	}
	out := mustReadback(t, a, "hero", ticket.Generation, 3)
	if out.Samples != 3 || !out.Visible {
		t.Fatalf("outcome = %+v, want samples three and visible", out)
	}
	if _, err := a.Readback(impl.QueryResult{ID: "hero", Generation: ticket.Generation, Samples: 3}); !errors.Is(err, impl.ErrStaleResult) {
		t.Fatalf("repeated readback error = %v, want ErrStaleResult", err)
	}
	if got := a.Stats().Discarded; got != 3 {
		t.Fatalf("discarded = %d, want 3", got)
	}
}

func TestVisibleSetAndPendingOrdering(t *testing.T) {
	a := newArbiter(0, 0, 1)
	for _, id := range []string{"zebra", "alpha", "mike"} {
		mustRegister(t, a, id)
	}
	mustBeginFrame(t, a, 1)
	mustSubmit(t, a, "zebra")
	mustSubmit(t, a, "alpha")
	pending := a.Pending()
	if len(pending) != 2 || pending[0] != "alpha" || pending[1] != "zebra" {
		t.Fatalf("Pending = %v, want [alpha zebra]", pending)
	}
	visible := a.VisibleSet()
	if len(visible) != 3 || visible[0] != "alpha" || visible[1] != "mike" || visible[2] != "zebra" {
		t.Fatalf("VisibleSet = %v, want [alpha mike zebra]", visible)
	}
	ticket := mustSubmit(t, a, "mike")
	out := mustReadback(t, a, "mike", ticket.Generation, 0)
	if out.Visible {
		t.Fatalf("outcome = %+v, want mike hidden", out)
	}
	visible = a.VisibleSet()
	if len(visible) != 2 || visible[0] != "alpha" || visible[1] != "zebra" {
		t.Fatalf("VisibleSet after hiding mike = %v, want [alpha zebra]", visible)
	}
	pending = a.Pending()
	if len(pending) != 2 || pending[0] != "alpha" || pending[1] != "zebra" {
		t.Fatalf("Pending after hiding mike = %v, want [alpha zebra]", pending)
	}
}

func TestSnapshotRestoreKeepsInFlightState(t *testing.T) {
	a := newArbiter(2, 0, 1)
	mustRegister(t, a, "hero")
	mustRegister(t, a, "rock")
	mustBeginFrame(t, a, 1)
	mustSubmit(t, a, "hero")
	rockTicket := mustSubmit(t, a, "rock")
	mustBeginFrame(t, a, 2)
	heroTicket := mustSubmit(t, a, "hero")
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewOcclusionQueryArbiter(impl.QueryConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Config(); got.LatencyFrames != 2 || got.HideThreshold != 1 {
		t.Fatalf("restored Config = %+v, want the snapshotted configuration", got)
	}
	if got := restored.Frame(); got != 2 {
		t.Fatalf("restored Frame = %d, want 2", got)
	}
	if pending := restored.Pending(); len(pending) != 2 || pending[0] != "hero" || pending[1] != "rock" {
		t.Fatalf("restored Pending = %v, want [hero rock]", pending)
	}
	if got := restored.Stats(); got.Issued != 3 || got.Discarded != 1 || got.Frames != 2 {
		t.Fatalf("restored Stats = %+v, want three issued, one discarded and two frames", got)
	}
	if _, err := restored.Readback(impl.QueryResult{ID: "hero", Generation: 1, Samples: 3}); !errors.Is(err, impl.ErrStaleResult) {
		t.Fatalf("stale generation after restore error = %v, want ErrStaleResult", err)
	}
	mustBeginFrame(t, restored, 3)
	out := mustReadback(t, restored, "rock", rockTicket.Generation, 7)
	if out.Samples != 7 || !out.Visible {
		t.Fatalf("restored rock outcome = %+v, want samples seven and visible", out)
	}
	mustBeginFrame(t, restored, 4)
	out = mustReadback(t, restored, "hero", heroTicket.Generation, 0)
	if out.Visible {
		t.Fatalf("restored hero outcome = %+v, want hidden", out)
	}
	ticket := mustSubmit(t, restored, "hero")
	if ticket.Generation != 3 {
		t.Fatalf("generation after restore = %d, want 3", ticket.Generation)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	a := newArbiter(0, 0, 1)
	mustRegister(t, a, "hero")
	mustBeginFrame(t, a, 1)
	ticket := mustSubmit(t, a, "hero")
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if got := a.Frame(); got != 1 {
		t.Fatalf("Frame after bad restore = %d, want 1", got)
	}
	if pending := a.Pending(); len(pending) != 1 || pending[0] != "hero" {
		t.Fatalf("Pending after bad restore = %v, want [hero]", pending)
	}
	out := mustReadback(t, a, "hero", ticket.Generation, 2)
	if out.Samples != 2 || !out.Visible {
		t.Fatalf("outcome after bad restore = %+v, want samples two and visible", out)
	}
}

func TestConcurrentBeginFrameOnlyOneSucceeds(t *testing.T) {
	a := newArbiter(0, 0, 1)
	mustRegister(t, a, "hero")
	const workers = 16
	successes := make([]bool, workers)
	orderErrs := make([]bool, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			err := a.BeginFrame(1)
			if err == nil {
				successes[slot] = true
				return
			}
			if errors.Is(err, impl.ErrFrameOrder) {
				orderErrs[slot] = true
			}
		}(i)
	}
	wg.Wait()
	okCount := 0
	for i := 0; i < workers; i++ {
		if successes[i] {
			okCount++
			continue
		}
		if !orderErrs[i] {
			t.Fatalf("concurrent BeginFrame %d returned an unexpected error", i)
		}
	}
	if okCount != 1 {
		t.Fatalf("successful concurrent BeginFrame calls = %d, want 1", okCount)
	}
	if got := a.Frame(); got != 1 {
		t.Fatalf("Frame = %d, want 1", got)
	}
	if got := a.Stats().Frames; got != 1 {
		t.Fatalf("frames = %d, want 1", got)
	}
}
