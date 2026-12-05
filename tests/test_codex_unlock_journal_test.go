package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch62-go-game-other-03"
)

func newJournal(maxCount, perFrame int) *impl.CodexUnlockJournal {
	return impl.NewCodexUnlockJournal(impl.JournalConfig{
		MaxCountPerEntry:      maxCount,
		MaxEncountersPerFrame: perFrame,
	})
}

func mustRegisterEntry(t *testing.T, j *impl.CodexUnlockJournal, entryID, chapter string, hidden bool, threshold int) {
	t.Helper()
	if err := j.RegisterEntry(entryID, chapter, hidden, threshold); err != nil {
		t.Fatalf("RegisterEntry(%q, %q) failed: %v", entryID, chapter, err)
	}
}

func mustEncounter(t *testing.T, j *impl.CodexUnlockJournal, encounterID, entryID string, frame uint64) impl.EntryState {
	t.Helper()
	state, err := j.RecordEncounter(encounterID, entryID, frame)
	if err != nil {
		t.Fatalf("RecordEncounter(%q, %q) failed: %v", encounterID, entryID, err)
	}
	return state
}

func TestRegisterEntryValidation(t *testing.T) {
	j := newJournal(5, 3)
	if err := j.RegisterEntry("", "ch1", false, 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank entry error = %v, want ErrInvalidRequest", err)
	}
	if err := j.RegisterEntry("e1", " ", false, 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank chapter error = %v, want ErrInvalidRequest", err)
	}
	if err := j.RegisterEntry("e1", "ch1", false, 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero threshold error = %v, want ErrInvalidRequest", err)
	}
	if err := j.RegisterEntry("e1", "ch1", false, 6); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("threshold above cap error = %v, want ErrInvalidRequest", err)
	}
	if err := newJournal(0, 3).RegisterEntry("e1", "ch1", false, 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero count cap error = %v, want ErrInvalidRequest", err)
	}
	if err := newJournal(5, 0).RegisterEntry("e1", "ch1", false, 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero frame budget error = %v, want ErrInvalidRequest", err)
	}
	mustRegisterEntry(t, j, "e1", "ch1", false, 2)
	if stats := j.Stats(); stats.Entries != 1 {
		t.Fatalf("entries = %d, want 1", stats.Entries)
	}
}

func TestRegisterEntryDuplicateAndUnknown(t *testing.T) {
	j := newJournal(5, 3)
	mustRegisterEntry(t, j, "e1", "ch1", false, 2)
	if err := j.RegisterEntry("e1", "ch1", false, 3); !errors.Is(err, impl.ErrEntryExists) {
		t.Fatalf("duplicate entry error = %v, want ErrEntryExists", err)
	}
	if _, err := j.Entry("ghost"); !errors.Is(err, impl.ErrEntryNotFound) {
		t.Fatalf("unknown entry error = %v, want ErrEntryNotFound", err)
	}
	if _, err := j.EncounterCount("ghost"); !errors.Is(err, impl.ErrEntryNotFound) {
		t.Fatalf("unknown count error = %v, want ErrEntryNotFound", err)
	}
}

func TestHiddenEntryQueryBlocked(t *testing.T) {
	j := newJournal(5, 3)
	mustRegisterEntry(t, j, "hidden", "ch1", true, 2)
	mustRegisterEntry(t, j, "visible", "ch1", false, 2)
	if _, err := j.Entry("hidden"); !errors.Is(err, impl.ErrEntryHidden) {
		t.Fatalf("hidden entry query error = %v, want ErrEntryHidden", err)
	}
	view, err := j.Entry("visible")
	if err != nil {
		t.Fatalf("visible entry query failed: %v", err)
	}
	if view.State != impl.StateUnknown || view.Count != 0 || view.Threshold != 2 {
		t.Fatalf("visible entry view = %+v, want unknown with count 0", view)
	}
}

func TestFirstEncounterDiscovers(t *testing.T) {
	j := newJournal(5, 3)
	mustRegisterEntry(t, j, "e1", "ch1", false, 2)
	state := mustEncounter(t, j, "enc-1", "e1", 10)
	if state != impl.StateDiscovered {
		t.Fatalf("state after first encounter = %q, want discovered", state)
	}
	view, err := j.Entry("e1")
	if err != nil {
		t.Fatalf("Entry failed: %v", err)
	}
	if view.Count != 1 || view.State != impl.StateDiscovered {
		t.Fatalf("view = %+v, want count 1 and discovered", view)
	}
	count, err := j.EncounterCount("e1")
	if err != nil || count != 1 {
		t.Fatalf("count = %d/%v, want 1", count, err)
	}
}

func TestThresholdUnlocks(t *testing.T) {
	j := newJournal(5, 3)
	mustRegisterEntry(t, j, "e1", "ch1", false, 2)
	if state := mustEncounter(t, j, "enc-1", "e1", 1); state != impl.StateDiscovered {
		t.Fatalf("first state = %q, want discovered", state)
	}
	if state := mustEncounter(t, j, "enc-2", "e1", 2); state != impl.StateUnlocked {
		t.Fatalf("second state = %q, want unlocked", state)
	}
	view, err := j.Entry("e1")
	if err != nil {
		t.Fatalf("Entry failed: %v", err)
	}
	if view.Count != 2 || view.State != impl.StateUnlocked {
		t.Fatalf("view = %+v, want count 2 and unlocked", view)
	}
}

func TestDuplicateEncounterIDIsIdempotent(t *testing.T) {
	j := newJournal(5, 3)
	mustRegisterEntry(t, j, "e1", "ch1", false, 3)
	if state := mustEncounter(t, j, "enc-1", "e1", 1); state != impl.StateDiscovered {
		t.Fatalf("first state = %q, want discovered", state)
	}
	if state := mustEncounter(t, j, "enc-1", "e1", 2); state != impl.StateDiscovered {
		t.Fatalf("duplicate state = %q, want discovered", state)
	}
	count, err := j.EncounterCount("e1")
	if err != nil || count != 1 {
		t.Fatalf("count after duplicate = %d/%v, want 1", count, err)
	}
	if state := mustEncounter(t, j, "enc-2", "e1", 3); state != impl.StateDiscovered {
		t.Fatalf("second distinct state = %q, want discovered", state)
	}
	count, err = j.EncounterCount("e1")
	if err != nil || count != 2 {
		t.Fatalf("count after distinct encounter = %d/%v, want 2", count, err)
	}
}

func TestCountCapCompletesEntry(t *testing.T) {
	j := newJournal(3, 3)
	mustRegisterEntry(t, j, "e1", "ch1", false, 2)
	if state := mustEncounter(t, j, "enc-1", "e1", 1); state != impl.StateDiscovered {
		t.Fatalf("first state = %q, want discovered", state)
	}
	if state := mustEncounter(t, j, "enc-2", "e1", 2); state != impl.StateUnlocked {
		t.Fatalf("second state = %q, want unlocked", state)
	}
	if state := mustEncounter(t, j, "enc-3", "e1", 3); state != impl.StateCompleted {
		t.Fatalf("third state = %q, want completed", state)
	}
	if state := mustEncounter(t, j, "enc-4", "e1", 4); state != impl.StateCompleted {
		t.Fatalf("fourth state = %q, want completed", state)
	}
	count, err := j.EncounterCount("e1")
	if err != nil || count != 3 {
		t.Fatalf("count at cap = %d/%v, want 3", count, err)
	}
}

func TestFrameEncounterBudget(t *testing.T) {
	j := newJournal(5, 2)
	mustRegisterEntry(t, j, "e1", "ch1", false, 5)
	mustEncounter(t, j, "enc-1", "e1", 10)
	mustEncounter(t, j, "enc-2", "e1", 10)
	if _, err := j.RecordEncounter("enc-3", "e1", 10); !errors.Is(err, impl.ErrFrameBudget) {
		t.Fatalf("overflow encounter error = %v, want ErrFrameBudget", err)
	}
	count, err := j.EncounterCount("e1")
	if err != nil || count != 2 {
		t.Fatalf("count after budget rejection = %d/%v, want 2", count, err)
	}
	if state := mustEncounter(t, j, "enc-3", "e1", 11); state != impl.StateDiscovered {
		t.Fatalf("next frame state = %q, want discovered", state)
	}
	count, err = j.EncounterCount("e1")
	if err != nil || count != 3 {
		t.Fatalf("count on next frame = %d/%v, want 3", count, err)
	}
}

func TestChapterProgressRequiresRefresh(t *testing.T) {
	j := newJournal(5, 5)
	mustRegisterEntry(t, j, "e1", "ch1", false, 1)
	mustRegisterEntry(t, j, "e2", "ch1", false, 1)
	mustEncounter(t, j, "enc-1", "e1", 1)
	mustEncounter(t, j, "enc-2", "e2", 2)
	frozen, err := j.ChapterProgress("ch1")
	if err != nil {
		t.Fatalf("ChapterProgress failed: %v", err)
	}
	if frozen.Generation != 0 || frozen.Total != 0 || frozen.Unlocked != 0 || frozen.Percent != 0 {
		t.Fatalf("unrefreshed progress = %+v, want an empty generation 0", frozen)
	}
	refreshed, err := j.RefreshChapter("ch1")
	if err != nil {
		t.Fatalf("RefreshChapter failed: %v", err)
	}
	if refreshed.Generation != 1 || refreshed.Total != 2 || refreshed.Unlocked != 2 || refreshed.Percent != 100 {
		t.Fatalf("refreshed progress = %+v, want 2/2 at generation 1", refreshed)
	}
	again, err := j.ChapterProgress("ch1")
	if err != nil || again != refreshed {
		t.Fatalf("frozen progress = %+v/%v, want %+v", again, err, refreshed)
	}
}

func TestChapterRefreshGeneration(t *testing.T) {
	j := newJournal(5, 5)
	mustRegisterEntry(t, j, "e1", "ch1", false, 1)
	mustEncounter(t, j, "enc-1", "e1", 1)
	first, err := j.RefreshChapter("ch1")
	if err != nil {
		t.Fatalf("first refresh failed: %v", err)
	}
	if first.Generation != 1 || first.Percent != 100 {
		t.Fatalf("first progress = %+v, want generation 1 at 100", first)
	}
	second, err := j.RefreshChapter("ch1")
	if err != nil {
		t.Fatalf("second refresh failed: %v", err)
	}
	if second.Generation != 2 || second.Unlocked != 1 || second.Percent != 100 {
		t.Fatalf("second progress = %+v, want generation 2 at 100", second)
	}
	mustRegisterEntry(t, j, "e2", "ch2", false, 1)
	mustEncounter(t, j, "enc-2", "e2", 2)
	other, err := j.RefreshChapter("ch2")
	if err != nil {
		t.Fatalf("other chapter refresh failed: %v", err)
	}
	if other.Generation != 1 || other.Total != 1 || other.Percent != 100 {
		t.Fatalf("other chapter progress = %+v, want generation 1 at 100", other)
	}
}

func TestRefreshUnknownChapter(t *testing.T) {
	j := newJournal(5, 5)
	if _, err := j.RefreshChapter("missing"); !errors.Is(err, impl.ErrChapterNotFound) {
		t.Fatalf("refresh unknown chapter error = %v, want ErrChapterNotFound", err)
	}
	if _, err := j.ChapterProgress("missing"); !errors.Is(err, impl.ErrChapterNotFound) {
		t.Fatalf("progress unknown chapter error = %v, want ErrChapterNotFound", err)
	}
}

func TestStats(t *testing.T) {
	j := newJournal(5, 5)
	mustRegisterEntry(t, j, "e1", "ch-a", false, 1)
	mustRegisterEntry(t, j, "e2", "ch-a", false, 2)
	mustRegisterEntry(t, j, "e3", "ch-b", false, 5)
	mustEncounter(t, j, "enc-1", "e1", 1)
	mustEncounter(t, j, "enc-2", "e2", 2)
	stats := j.Stats()
	if stats.Entries != 3 || stats.Discovered != 1 || stats.Unlocked != 1 || stats.Completed != 0 || stats.Encounters != 2 || stats.Chapters != 2 {
		t.Fatalf("stats = %+v, want 3 entries with one discovered and one unlocked", stats)
	}
}

func TestSnapshotRestoreJournal(t *testing.T) {
	j := newJournal(5, 5)
	mustRegisterEntry(t, j, "e1", "ch1", false, 2)
	mustEncounter(t, j, "enc-1", "e1", 1)
	mustEncounter(t, j, "enc-2", "e1", 2)
	if _, err := j.RefreshChapter("ch1"); err != nil {
		t.Fatalf("RefreshChapter failed: %v", err)
	}
	data, err := j.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newJournal(5, 5)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	view, err := restored.Entry("e1")
	if err != nil {
		t.Fatalf("restored Entry failed: %v", err)
	}
	if view.Count != 2 || view.State != impl.StateUnlocked {
		t.Fatalf("restored view = %+v, want count 2 unlocked", view)
	}
	if state := mustEncounter(t, restored, "enc-1", "e1", 3); state != impl.StateUnlocked {
		t.Fatalf("duplicate after restore state = %q, want unlocked", state)
	}
	count, err := restored.EncounterCount("e1")
	if err != nil || count != 2 {
		t.Fatalf("count after restored duplicate = %d/%v, want 2", count, err)
	}
	progress, err := restored.RefreshChapter("ch1")
	if err != nil {
		t.Fatalf("restored refresh failed: %v", err)
	}
	if progress.Generation != 2 || progress.Total != 1 || progress.Percent != 100 {
		t.Fatalf("restored progress = %+v, want generation 2 at 100", progress)
	}
}

func TestRestoreRejectsMalformed(t *testing.T) {
	j := newJournal(5, 5)
	mustRegisterEntry(t, j, "e1", "ch1", false, 2)
	mustEncounter(t, j, "enc-1", "e1", 1)
	before := j.Stats()
	if err := j.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := j.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after := j.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	count, err := j.EncounterCount("e1")
	if err != nil || count != 1 {
		t.Fatalf("count after bad restore = %d/%v, want 1", count, err)
	}
}

func TestConcurrentEncountersRespectCapAndDedupe(t *testing.T) {
	j := newJournal(10, 100)
	mustRegisterEntry(t, j, "e1", "ch1", false, 5)
	const unique = 20
	const duplicates = 10
	var wg sync.WaitGroup
	errs := make(chan error, unique+duplicates)
	for i := 0; i < unique; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, err := j.RecordEncounter("enc-"+string(rune('a'+n)), "e1", 1)
			errs <- err
		}(i)
	}
	for i := 0; i < duplicates; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := j.RecordEncounter("enc-shared", "e1", 1)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent encounter error = %v, want nil", err)
		}
	}
	count, err := j.EncounterCount("e1")
	if err != nil || count != 10 {
		t.Fatalf("count after concurrent encounters = %d/%v, want 10", count, err)
	}
	view, err := j.Entry("e1")
	if err != nil {
		t.Fatalf("Entry failed: %v", err)
	}
	if view.State != impl.StateCompleted {
		t.Fatalf("state = %q, want completed", view.State)
	}
	if state := mustEncounter(t, j, "enc-shared", "e1", 2); state != impl.StateCompleted {
		t.Fatalf("shared duplicate after cap state = %q, want completed", state)
	}
	count, err = j.EncounterCount("e1")
	if err != nil || count != 10 {
		t.Fatalf("count after shared duplicate = %d/%v, want 10", count, err)
	}
}
