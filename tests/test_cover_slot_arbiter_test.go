package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch62-go-game-dev-16"
)

func newCoverArbiter() *impl.CoverSlotArbiter {
	return impl.NewCoverSlotArbiter(impl.CoverConfig{
		MaxSlotsPerCover: 4,
		MaxCovers:        16,
		EjectSearchRange: 100,
	})
}

func mustCover(t *testing.T, a *impl.CoverSlotArbiter, spec impl.CoverSpec) {
	t.Helper()
	if err := a.RegisterCover(spec); err != nil {
		t.Fatalf("RegisterCover(%q) failed: %v", spec.CoverID, err)
	}
}

func mustOccupy(t *testing.T, a *impl.CoverSlotArbiter, req impl.CoverRequest) impl.Occupancy {
	t.Helper()
	occ, err := a.RequestSlot(req)
	if err != nil {
		t.Fatalf("RequestSlot(%q -> %q) failed: %v", req.EntityID, req.CoverID, err)
	}
	return occ
}

func TestRegisterCoverValidatesAndRejectsDuplicates(t *testing.T) {
	a := newCoverArbiter()
	if err := a.RegisterCover(impl.CoverSpec{CoverID: " ", Slots: 1, Directions: []string{"north"}}); !errors.Is(err, impl.ErrInvalidCover) {
		t.Fatalf("blank cover id error = %v, want ErrInvalidCover", err)
	}
	if err := a.RegisterCover(impl.CoverSpec{CoverID: "cover-a", Slots: 1}); !errors.Is(err, impl.ErrInvalidCover) {
		t.Fatalf("empty direction error = %v, want ErrInvalidCover", err)
	}
	if err := a.RegisterCover(impl.CoverSpec{CoverID: "cover-a", Slots: 0, Directions: []string{"north"}}); !errors.Is(err, impl.ErrInvalidCover) {
		t.Fatalf("zero slot error = %v, want ErrInvalidCover", err)
	}
	mustCover(t, a, impl.CoverSpec{CoverID: "cover-a", Position: 10, Slots: 2, Directions: []string{"north", "south"}})
	if err := a.RegisterCover(impl.CoverSpec{CoverID: "cover-a", Position: 10, Slots: 2, Directions: []string{"north"}}); !errors.Is(err, impl.ErrCoverExists) {
		t.Fatalf("duplicate cover error = %v, want ErrCoverExists", err)
	}
	if stats := a.Stats(); stats.Covers != 1 {
		t.Fatalf("covers = %d, want 1", stats.Covers)
	}
}

func TestRegisterCoverEnforcesBudget(t *testing.T) {
	a := impl.NewCoverSlotArbiter(impl.CoverConfig{MaxSlotsPerCover: 2, MaxCovers: 1, EjectSearchRange: 10})
	mustCover(t, a, impl.CoverSpec{CoverID: "cover-a", Position: 1, Slots: 2, Directions: []string{"north"}})
	if err := a.RegisterCover(impl.CoverSpec{CoverID: "cover-b", Position: 2, Slots: 1, Directions: []string{"north"}}); !errors.Is(err, impl.ErrCoverBudget) {
		t.Fatalf("second cover error = %v, want ErrCoverBudget", err)
	}
	if _, ok := a.Occupant("cover-b"); ok {
		t.Fatal("rejected cover was registered")
	}
	if err := a.RegisterCover(impl.CoverSpec{CoverID: "cover-c", Position: 3, Slots: 3, Directions: []string{"north"}}); !errors.Is(err, impl.ErrCoverBudget) {
		t.Fatalf("oversized cover error = %v, want ErrCoverBudget", err)
	}
}

func TestRequestSlotRequiresAllowedDirection(t *testing.T) {
	a := newCoverArbiter()
	mustCover(t, a, impl.CoverSpec{CoverID: "cover-a", Position: 4, Slots: 1, Directions: []string{"north"}})
	if _, err := a.RequestSlot(impl.CoverRequest{EntityID: "alpha", CoverID: "cover-a", Direction: "south", Frame: 10, Seq: 1}); !errors.Is(err, impl.ErrInvalidDirection) {
		t.Fatalf("wrong direction error = %v, want ErrInvalidDirection", err)
	}
	if _, ok := a.EntityState("alpha"); ok {
		t.Fatal("rejected request created an occupancy")
	}
	occ := mustOccupy(t, a, impl.CoverRequest{EntityID: "alpha", CoverID: "cover-a", Direction: "north", Frame: 10, Seq: 2})
	if occ.CoverID != "cover-a" || occ.Direction != "north" || occ.EntryFrame != 10 || occ.Leaning {
		t.Fatalf("occupancy = %+v, want fresh north occupancy on cover-a", occ)
	}
	if stats := a.Stats(); stats.Rejected != 1 || stats.Occupied != 1 {
		t.Fatalf("stats = %+v, want one rejection and one occupancy", stats)
	}
}

func TestSingleSlotRejectsSecondOccupant(t *testing.T) {
	a := newCoverArbiter()
	mustCover(t, a, impl.CoverSpec{CoverID: "cover-a", Position: 6, Slots: 1, Directions: []string{"north"}})
	mustOccupy(t, a, impl.CoverRequest{EntityID: "alpha", CoverID: "cover-a", Direction: "north", Frame: 10, Seq: 1})
	if _, err := a.RequestSlot(impl.CoverRequest{EntityID: "bravo", CoverID: "cover-a", Direction: "north", Frame: 11, Seq: 1}); !errors.Is(err, impl.ErrCoverFull) {
		t.Fatalf("second occupant error = %v, want ErrCoverFull", err)
	}
	if _, ok := a.EntityState("bravo"); ok {
		t.Fatal("rejected occupant still holds a slot")
	}
	state, ok := a.Occupant("cover-a")
	if !ok || len(state.Occupants) != 1 || state.Occupants[0].EntityID != "alpha" {
		t.Fatalf("cover state = %+v/%v, want only alpha", state, ok)
	}
	if stats := a.Stats(); stats.Occupied != 1 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want one occupancy and one rejection", stats)
	}
}

func TestSubmitFrameResolvesSameFrameByEntityID(t *testing.T) {
	a := newCoverArbiter()
	mustCover(t, a, impl.CoverSpec{CoverID: "cover-a", Position: 2, Slots: 1, Directions: []string{"north"}})
	reqs := []impl.CoverRequest{
		{EntityID: "zulu", CoverID: "cover-a", Direction: "north", Frame: 20, Seq: 1},
		{EntityID: "alpha", CoverID: "cover-a", Direction: "north", Frame: 20, Seq: 1},
	}
	results, err := a.SubmitFrame(20, reqs)
	if err != nil {
		t.Fatalf("SubmitFrame failed: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("results = %d, want 2", len(results))
	}
	if results[0].Err != nil || results[0].Occupancy.EntityID != "alpha" {
		t.Fatalf("first result = %+v, want alpha to win", results[0])
	}
	if !errors.Is(results[1].Err, impl.ErrCoverFull) {
		t.Fatalf("second result error = %v, want ErrCoverFull", results[1].Err)
	}
	state, ok := a.Occupant("cover-a")
	if !ok || len(state.Occupants) != 1 || state.Occupants[0].EntityID != "alpha" {
		t.Fatalf("cover state = %+v/%v, want only alpha", state, ok)
	}
}

func TestSubmitFrameRejectsStaleFrame(t *testing.T) {
	a := newCoverArbiter()
	mustCover(t, a, impl.CoverSpec{CoverID: "cover-a", Position: 8, Slots: 2, Directions: []string{"north"}})
	if _, err := a.SubmitFrame(30, []impl.CoverRequest{{EntityID: "alpha", CoverID: "cover-a", Direction: "north", Frame: 30, Seq: 1}}); err != nil {
		t.Fatalf("first SubmitFrame failed: %v", err)
	}
	if _, err := a.SubmitFrame(29, []impl.CoverRequest{{EntityID: "bravo", CoverID: "cover-a", Direction: "north", Frame: 29, Seq: 1}}); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("stale batch error = %v, want ErrFrameOrder", err)
	}
	if _, ok := a.EntityState("bravo"); ok {
		t.Fatal("stale batch still created an occupancy")
	}
}

func TestLeaveReleasesSlotAndValidatesFrame(t *testing.T) {
	a := newCoverArbiter()
	mustCover(t, a, impl.CoverSpec{CoverID: "cover-a", Position: 12, Slots: 1, Directions: []string{"north"}})
	mustOccupy(t, a, impl.CoverRequest{EntityID: "alpha", CoverID: "cover-a", Direction: "north", Frame: 10, Seq: 1})
	if err := a.Leave("alpha", 9); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("stale leave error = %v, want ErrFrameOrder", err)
	}
	if err := a.Leave("alpha", 12); err != nil {
		t.Fatalf("Leave failed: %v", err)
	}
	if _, ok := a.EntityState("alpha"); ok {
		t.Fatal("entity still holds a slot after leaving")
	}
	mustOccupy(t, a, impl.CoverRequest{EntityID: "bravo", CoverID: "cover-a", Direction: "north", Frame: 13, Seq: 1})
	if err := a.Leave("alpha", 14); !errors.Is(err, impl.ErrNotOccupying) {
		t.Fatalf("second leave error = %v, want ErrNotOccupying", err)
	}
}

func TestLeanKeepsOccupancy(t *testing.T) {
	a := newCoverArbiter()
	mustCover(t, a, impl.CoverSpec{CoverID: "cover-a", Position: 14, Slots: 2, Directions: []string{"north"}})
	mustOccupy(t, a, impl.CoverRequest{EntityID: "alpha", CoverID: "cover-a", Direction: "north", Frame: 10, Seq: 1})
	occ, err := a.Lean("alpha", 11, true)
	if err != nil {
		t.Fatalf("Lean(true) failed: %v", err)
	}
	if !occ.Leaning {
		t.Fatalf("occupancy = %+v, want leaning", occ)
	}
	state, ok := a.Occupant("cover-a")
	if !ok || len(state.Occupants) != 1 {
		t.Fatalf("cover state = %+v/%v, want the leaning occupant", state, ok)
	}
	if _, err := a.Lean("alpha", 12, true); err != nil {
		t.Fatalf("repeated Lean(true) failed: %v", err)
	}
	if stats := a.Stats(); stats.Leaning != 1 {
		t.Fatalf("leaning = %d, want 1", stats.Leaning)
	}
	occ, err = a.Lean("alpha", 13, false)
	if err != nil || occ.Leaning {
		t.Fatalf("Lean(false) = %+v/%v, want not leaning", occ, err)
	}
	if stats := a.Stats(); stats.Leaning != 0 || stats.Occupied != 1 {
		t.Fatalf("stats = %+v, want no leaning and one occupancy", stats)
	}
}

func TestDestroyCoverEjectsToNearestFreeCover(t *testing.T) {
	a := newCoverArbiter()
	mustCover(t, a, impl.CoverSpec{CoverID: "cover-mid", Position: 10, Slots: 2, Directions: []string{"north"}})
	mustCover(t, a, impl.CoverSpec{CoverID: "cover-near", Position: 9, Slots: 1, Directions: []string{"north"}})
	mustCover(t, a, impl.CoverSpec{CoverID: "cover-far", Position: 12, Slots: 1, Directions: []string{"north"}})
	mustOccupy(t, a, impl.CoverRequest{EntityID: "alpha", CoverID: "cover-mid", Direction: "north", Frame: 10, Seq: 1})
	ejections, err := a.DestroyCover("cover-mid", 20)
	if err != nil {
		t.Fatalf("DestroyCover failed: %v", err)
	}
	if len(ejections) != 1 {
		t.Fatalf("ejections = %d, want 1", len(ejections))
	}
	if ejections[0].EntityID != "alpha" || ejections[0].ToCover != "cover-near" || ejections[0].Uncovered {
		t.Fatalf("ejection = %+v, want alpha moved to cover-near", ejections[0])
	}
	occ, ok := a.EntityState("alpha")
	if !ok || occ.CoverID != "cover-near" {
		t.Fatalf("entity state = %+v/%v, want cover-near", occ, ok)
	}
	state, ok := a.Occupant("cover-mid")
	if !ok || !state.Destroyed || len(state.Occupants) != 0 {
		t.Fatalf("destroyed cover = %+v/%v, want no occupants", state, ok)
	}
}

func TestDestroyedCoverRejectsRequests(t *testing.T) {
	a := newCoverArbiter()
	mustCover(t, a, impl.CoverSpec{CoverID: "cover-a", Position: 1, Slots: 1, Directions: []string{"north"}})
	if _, err := a.DestroyCover("cover-a", 10); err != nil {
		t.Fatalf("DestroyCover failed: %v", err)
	}
	if _, err := a.DestroyCover("cover-a", 11); err != nil {
		t.Fatalf("repeated DestroyCover failed: %v", err)
	}
	if _, err := a.RequestSlot(impl.CoverRequest{EntityID: "alpha", CoverID: "cover-a", Direction: "north", Frame: 12, Seq: 1}); !errors.Is(err, impl.ErrCoverDestroyed) {
		t.Fatalf("request to destroyed cover error = %v, want ErrCoverDestroyed", err)
	}
	if _, err := a.DestroyCover("cover-ghost", 13); !errors.Is(err, impl.ErrCoverNotFound) {
		t.Fatalf("unknown cover destroy error = %v, want ErrCoverNotFound", err)
	}
}

func TestOccupantsAreOrderedByEntry(t *testing.T) {
	a := newCoverArbiter()
	mustCover(t, a, impl.CoverSpec{CoverID: "cover-a", Position: 3, Slots: 3, Directions: []string{"north"}})
	mustOccupy(t, a, impl.CoverRequest{EntityID: "mike", CoverID: "cover-a", Direction: "north", Frame: 9, Seq: 1})
	mustOccupy(t, a, impl.CoverRequest{EntityID: "zulu", CoverID: "cover-a", Direction: "north", Frame: 10, Seq: 2})
	mustOccupy(t, a, impl.CoverRequest{EntityID: "alpha", CoverID: "cover-a", Direction: "north", Frame: 10, Seq: 3})
	state, ok := a.Occupant("cover-a")
	if !ok || len(state.Occupants) != 3 {
		t.Fatalf("cover state = %+v/%v, want three occupants", state, ok)
	}
	want := []string{"mike", "zulu", "alpha"}
	for i, id := range want {
		if state.Occupants[i].EntityID != id {
			t.Fatalf("occupant %d = %q, want %q", i, state.Occupants[i].EntityID, id)
		}
	}
	if _, ok := a.Occupant("cover-ghost"); ok {
		t.Fatal("unknown cover reported as present")
	}
}

func TestStatsTrackCounters(t *testing.T) {
	a := newCoverArbiter()
	mustCover(t, a, impl.CoverSpec{CoverID: "cover-a", Position: 2, Slots: 1, Directions: []string{"north"}})
	mustCover(t, a, impl.CoverSpec{CoverID: "cover-b", Position: 5, Slots: 1, Directions: []string{"north"}})
	mustOccupy(t, a, impl.CoverRequest{EntityID: "alpha", CoverID: "cover-a", Direction: "north", Frame: 10, Seq: 1})
	if _, err := a.Lean("alpha", 11, true); err != nil {
		t.Fatalf("Lean failed: %v", err)
	}
	if _, err := a.RequestSlot(impl.CoverRequest{EntityID: "bravo", CoverID: "cover-b", Direction: "south", Frame: 12, Seq: 1}); !errors.Is(err, impl.ErrInvalidDirection) {
		t.Fatalf("wrong direction error = %v, want ErrInvalidDirection", err)
	}
	if _, err := a.DestroyCover("cover-a", 13); err != nil {
		t.Fatalf("DestroyCover failed: %v", err)
	}
	stats := a.Stats()
	if stats.Covers != 2 || stats.Occupied != 1 || stats.Leaning != 0 || stats.Ejected != 1 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want 2 covers, 1 occupied, 0 leaning, 1 ejected, 1 rejected", stats)
	}
}

func TestSnapshotRestorePreservesState(t *testing.T) {
	a := newCoverArbiter()
	mustCover(t, a, impl.CoverSpec{CoverID: "cover-a", Position: 2, Slots: 2, Directions: []string{"north"}})
	mustCover(t, a, impl.CoverSpec{CoverID: "cover-b", Position: 7, Slots: 1, Directions: []string{"north"}})
	mustOccupy(t, a, impl.CoverRequest{EntityID: "alpha", CoverID: "cover-a", Direction: "north", Frame: 10, Seq: 1})
	if _, err := a.Lean("alpha", 11, true); err != nil {
		t.Fatalf("Lean failed: %v", err)
	}
	if _, err := a.DestroyCover("cover-b", 12); err != nil {
		t.Fatalf("DestroyCover failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newCoverArbiter()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	occ, ok := restored.EntityState("alpha")
	if !ok || occ.CoverID != "cover-a" || !occ.Leaning {
		t.Fatalf("restored occupancy = %+v/%v, want leaning alpha on cover-a", occ, ok)
	}
	state, ok := restored.Occupant("cover-b")
	if !ok || !state.Destroyed {
		t.Fatalf("restored cover-b = %+v/%v, want destroyed", state, ok)
	}
	if _, err := restored.RequestSlot(impl.CoverRequest{EntityID: "bravo", CoverID: "cover-b", Direction: "north", Frame: 13, Seq: 1}); !errors.Is(err, impl.ErrCoverDestroyed) {
		t.Fatalf("request after restore error = %v, want ErrCoverDestroyed", err)
	}
	if err := restored.Leave("alpha", 14); err != nil {
		t.Fatalf("Leave after restore failed: %v", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	a := newCoverArbiter()
	mustCover(t, a, impl.CoverSpec{CoverID: "cover-a", Position: 2, Slots: 1, Directions: []string{"north"}})
	mustOccupy(t, a, impl.CoverRequest{EntityID: "alpha", CoverID: "cover-a", Direction: "north", Frame: 10, Seq: 1})
	if err := a.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	occ, ok := a.EntityState("alpha")
	if !ok || occ.CoverID != "cover-a" {
		t.Fatalf("occupancy after bad restore = %+v/%v, want cover-a", occ, ok)
	}
}

func TestConcurrentRequestsToSingleSlot(t *testing.T) {
	a := newCoverArbiter()
	mustCover(t, a, impl.CoverSpec{CoverID: "cover-a", Position: 2, Slots: 1, Directions: []string{"north"}})

	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			entity := "entity-" + string(rune('a'+index))
			_, err := a.RequestSlot(impl.CoverRequest{EntityID: entity, CoverID: "cover-a", Direction: "north", Frame: 10, Seq: 1})
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	success := 0
	full := 0
	for err := range errs {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrCoverFull):
			full++
		default:
			t.Fatalf("unexpected request error = %v", err)
		}
	}
	if success != 1 || full != workers-1 {
		t.Fatalf("success/full = %d/%d, want 1/%d", success, full, workers-1)
	}
	if stats := a.Stats(); stats.Occupied != 1 {
		t.Fatalf("occupied = %d, want 1", stats.Occupied)
	}
	if state, ok := a.Occupant("cover-a"); !ok || len(state.Occupants) != 1 {
		t.Fatalf("cover state = %+v/%v, want one occupant", state, ok)
	}
}
