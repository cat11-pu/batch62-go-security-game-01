package task

import (
	"errors"
	"testing"

	impl "gsb/batch62-go-game-other-02"
)

func newTimer(maxSegments, maxPauses int) *impl.SpeedrunSplitTimer {
	return impl.NewSpeedrunSplitTimer(impl.TimerConfig{
		MaxSegments: maxSegments,
		MaxPauses:   maxPauses,
	})
}

func mustStart(t *testing.T, timer *impl.SpeedrunSplitTimer, frame uint64) {
	t.Helper()
	if err := timer.Start(frame); err != nil {
		t.Fatalf("Start(%d) failed: %v", frame, err)
	}
}

func mustCheckpoint(t *testing.T, timer *impl.SpeedrunSplitTimer, index int, frame uint64) impl.Split {
	t.Helper()
	split, err := timer.Checkpoint(index, frame)
	if err != nil {
		t.Fatalf("Checkpoint(%d, %d) failed: %v", index, frame, err)
	}
	return split
}

func mustFinish(t *testing.T, timer *impl.SpeedrunSplitTimer, frame uint64) impl.RunSummary {
	t.Helper()
	summary, err := timer.Finish(frame)
	if err != nil {
		t.Fatalf("Finish(%d) failed: %v", frame, err)
	}
	return summary
}

func TestConfigAndStartValidation(t *testing.T) {
	if err := newTimer(0, 3).Start(0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero segment budget error = %v, want ErrInvalidRequest", err)
	}
	if err := newTimer(3, 0).Start(0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero pause budget error = %v, want ErrInvalidRequest", err)
	}
	timer := newTimer(3, 3)
	if err := timer.Pause(10); !errors.Is(err, impl.ErrNotRunning) {
		t.Fatalf("pause before start error = %v, want ErrNotRunning", err)
	}
	if _, err := timer.Checkpoint(1, 10); !errors.Is(err, impl.ErrNotRunning) {
		t.Fatalf("checkpoint before start error = %v, want ErrNotRunning", err)
	}
	if _, err := timer.Finish(10); !errors.Is(err, impl.ErrNotRunning) {
		t.Fatalf("finish before start error = %v, want ErrNotRunning", err)
	}
	if _, ok := timer.TotalFrames(); ok {
		t.Fatal("TotalFrames reported a value before start")
	}
	mustStart(t, timer, 100)
	if err := timer.Start(100); !errors.Is(err, impl.ErrAlreadyRunning) {
		t.Fatalf("second start error = %v, want ErrAlreadyRunning", err)
	}
}

func TestEventFrameOrder(t *testing.T) {
	timer := newTimer(4, 4)
	mustStart(t, timer, 100)
	if split := mustCheckpoint(t, timer, 1, 200); split.Elapsed != 100 || split.Delta != 100 {
		t.Fatalf("first split = %+v, want elapsed 100 delta 100", split)
	}
	if _, err := timer.Checkpoint(2, 190); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("backward checkpoint error = %v, want ErrFrameOrder", err)
	}
	if err := timer.Pause(180); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("backward pause error = %v, want ErrFrameOrder", err)
	}
	if split := mustCheckpoint(t, timer, 3, 200); split.Elapsed != 100 || split.Delta != 0 {
		t.Fatalf("same frame split = %+v, want elapsed 100 delta 0", split)
	}
}

func TestFirstSplitDeltaAndTotal(t *testing.T) {
	timer := newTimer(4, 4)
	mustStart(t, timer, 100)
	split := mustCheckpoint(t, timer, 1, 130)
	if split.Index != 1 || split.Frame != 130 || split.Elapsed != 30 || split.Delta != 30 {
		t.Fatalf("first split = %+v, want index 1 frame 130 elapsed 30 delta 30", split)
	}
	total, ok := timer.TotalFrames()
	if !ok || total != 30 {
		t.Fatalf("total frames = %d/%v, want 30", total, ok)
	}
	if stats := timer.Stats(); stats.Segments != 1 {
		t.Fatalf("segments = %d, want 1", stats.Segments)
	}
}

func TestConsecutiveSplits(t *testing.T) {
	timer := newTimer(4, 4)
	mustStart(t, timer, 100)
	first := mustCheckpoint(t, timer, 1, 130)
	second := mustCheckpoint(t, timer, 2, 160)
	third := mustCheckpoint(t, timer, 3, 200)
	if first.Delta != 30 || second.Delta != 30 || third.Delta != 40 {
		t.Fatalf("deltas = %d/%d/%d, want 30/30/40", first.Delta, second.Delta, third.Delta)
	}
	if second.Elapsed != 60 || third.Elapsed != 100 {
		t.Fatalf("elapsed = %d/%d, want 60/100", second.Elapsed, third.Elapsed)
	}
	segments := timer.Segments()
	if len(segments) != 3 || segments[2].Index != 3 || segments[2].Delta != 40 {
		t.Fatalf("segments = %+v, want three ordered splits", segments)
	}
}

func TestPauseExcludesFrames(t *testing.T) {
	timer := newTimer(4, 4)
	mustStart(t, timer, 100)
	if err := timer.Pause(110); err != nil {
		t.Fatalf("Pause failed: %v", err)
	}
	if err := timer.Resume(150); err != nil {
		t.Fatalf("Resume failed: %v", err)
	}
	split := mustCheckpoint(t, timer, 1, 200)
	if split.Elapsed != 60 || split.Delta != 60 {
		t.Fatalf("split = %+v, want elapsed 60 delta 60", split)
	}
	total, ok := timer.TotalFrames()
	if !ok || total != 60 {
		t.Fatalf("total frames = %d/%v, want 60", total, ok)
	}
	if stats := timer.Stats(); stats.Pauses != 1 {
		t.Fatalf("pauses = %d, want 1", stats.Pauses)
	}
}

func TestPauseStateErrors(t *testing.T) {
	timer := newTimer(4, 4)
	mustStart(t, timer, 100)
	if err := timer.Resume(110); !errors.Is(err, impl.ErrNotPaused) {
		t.Fatalf("resume without pause error = %v, want ErrNotPaused", err)
	}
	if err := timer.Pause(110); err != nil {
		t.Fatalf("Pause failed: %v", err)
	}
	if err := timer.Pause(120); !errors.Is(err, impl.ErrAlreadyPaused) {
		t.Fatalf("second pause error = %v, want ErrAlreadyPaused", err)
	}
	if err := timer.Resume(105); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("resume before pause error = %v, want ErrFrameOrder", err)
	}
	if err := timer.Resume(130); err != nil {
		t.Fatalf("Resume failed: %v", err)
	}
	if err := timer.Pause(140); err != nil {
		t.Fatalf("second Pause failed: %v", err)
	}
	if err := timer.Resume(150); err != nil {
		t.Fatalf("second Resume failed: %v", err)
	}
	split := mustCheckpoint(t, timer, 1, 160)
	if split.Elapsed != 30 {
		t.Fatalf("elapsed with two pauses = %d, want 30", split.Elapsed)
	}
}

func TestPauseBudget(t *testing.T) {
	timer := newTimer(4, 2)
	mustStart(t, timer, 100)
	if err := timer.Pause(110); err != nil {
		t.Fatalf("first Pause failed: %v", err)
	}
	if err := timer.Resume(120); err != nil {
		t.Fatalf("first Resume failed: %v", err)
	}
	if err := timer.Pause(130); err != nil {
		t.Fatalf("second Pause failed: %v", err)
	}
	if err := timer.Resume(140); err != nil {
		t.Fatalf("second Resume failed: %v", err)
	}
	if err := timer.Pause(150); !errors.Is(err, impl.ErrPauseBudget) {
		t.Fatalf("third pause error = %v, want ErrPauseBudget", err)
	}
	if stats := timer.Stats(); stats.Pauses != 2 {
		t.Fatalf("pauses = %d, want 2", stats.Pauses)
	}
	split := mustCheckpoint(t, timer, 1, 160)
	if split.Elapsed != 40 {
		t.Fatalf("elapsed after rejected pause = %d, want 40", split.Elapsed)
	}
}

func TestSplitBudget(t *testing.T) {
	timer := newTimer(2, 4)
	mustStart(t, timer, 0)
	mustCheckpoint(t, timer, 1, 10)
	mustCheckpoint(t, timer, 2, 20)
	if _, err := timer.Checkpoint(3, 30); !errors.Is(err, impl.ErrSplitBudget) {
		t.Fatalf("third split error = %v, want ErrSplitBudget", err)
	}
	segments := timer.Segments()
	if len(segments) != 2 || segments[1].Index != 2 {
		t.Fatalf("segments after budget rejection = %+v, want two splits", segments)
	}
}

func TestSplitIndexValidation(t *testing.T) {
	timer := newTimer(4, 4)
	mustStart(t, timer, 0)
	if _, err := timer.Checkpoint(0, 10); !errors.Is(err, impl.ErrInvalidSplit) {
		t.Fatalf("zero index error = %v, want ErrInvalidSplit", err)
	}
	if _, err := timer.Checkpoint(-1, 10); !errors.Is(err, impl.ErrInvalidSplit) {
		t.Fatalf("negative index error = %v, want ErrInvalidSplit", err)
	}
	if len(timer.Segments()) != 0 {
		t.Fatalf("segments = %+v, want none after invalid indexes", timer.Segments())
	}
	split := mustCheckpoint(t, timer, 1, 10)
	if split.Delta != 10 {
		t.Fatalf("valid split delta = %d, want 10", split.Delta)
	}
}

func TestFinishSummary(t *testing.T) {
	timer := newTimer(4, 4)
	mustStart(t, timer, 100)
	mustCheckpoint(t, timer, 1, 130)
	summary := mustFinish(t, timer, 160)
	if summary.StartFrame != 100 || summary.EndFrame != 160 || summary.Total != 60 || summary.Segments != 1 || summary.Pauses != 0 {
		t.Fatalf("summary = %+v, want start 100 end 160 total 60 with one split", summary)
	}
	if len(timer.Segments()) != 1 {
		t.Fatalf("sealed segments = %+v, want one preserved split", timer.Segments())
	}
	if _, ok := timer.TotalFrames(); ok {
		t.Fatal("TotalFrames reported a value after finish")
	}
	if _, err := timer.Finish(170); !errors.Is(err, impl.ErrAlreadyFinished) {
		t.Fatalf("second finish error = %v, want ErrAlreadyFinished", err)
	}
	stats := timer.Stats()
	if stats.Runs != 1 || stats.Finished != 1 || stats.Segments != 1 {
		t.Fatalf("stats = %+v, want one run and one finish", stats)
	}
}

func TestResetKeepsBest(t *testing.T) {
	timer := newTimer(4, 4)
	mustStart(t, timer, 0)
	mustCheckpoint(t, timer, 1, 30)
	mustFinish(t, timer, 40)
	if err := timer.Reset(); err != nil {
		t.Fatalf("Reset failed: %v", err)
	}
	best, ok := timer.Best(1)
	if !ok || best.Delta != 30 {
		t.Fatalf("best after reset = %+v/%v, want delta 30", best, ok)
	}
	if len(timer.Segments()) != 0 {
		t.Fatalf("segments after reset = %+v, want none", timer.Segments())
	}
	if _, ok := timer.TotalFrames(); ok {
		t.Fatal("TotalFrames reported a value after reset")
	}
	mustStart(t, timer, 100)
	mustCheckpoint(t, timer, 1, 160)
	mustFinish(t, timer, 170)
	best, ok = timer.Best(1)
	if !ok || best.Delta != 30 {
		t.Fatalf("best after slower run = %+v/%v, want delta 30", best, ok)
	}
}

func TestBestAfterMultipleRuns(t *testing.T) {
	timer := newTimer(4, 4)
	mustStart(t, timer, 0)
	mustCheckpoint(t, timer, 1, 50)
	mustFinish(t, timer, 60)
	if err := timer.Reset(); err != nil {
		t.Fatalf("Reset failed: %v", err)
	}
	mustStart(t, timer, 100)
	mustCheckpoint(t, timer, 1, 130)
	mustFinish(t, timer, 140)
	best, ok := timer.Best(1)
	if !ok || best.Delta != 30 {
		t.Fatalf("best split = %+v/%v, want delta 30", best, ok)
	}
	if _, ok := timer.Best(2); ok {
		t.Fatal("Best reported an index that never appeared")
	}
}

func TestStats(t *testing.T) {
	timer := newTimer(4, 4)
	mustStart(t, timer, 0)
	if err := timer.Pause(10); err != nil {
		t.Fatalf("Pause failed: %v", err)
	}
	if err := timer.Resume(20); err != nil {
		t.Fatalf("Resume failed: %v", err)
	}
	mustCheckpoint(t, timer, 1, 40)
	mustCheckpoint(t, timer, 2, 70)
	summary := mustFinish(t, timer, 80)
	if summary.Total != 70 || summary.Segments != 2 || summary.Pauses != 1 {
		t.Fatalf("summary = %+v, want total 70 with two splits and one pause", summary)
	}
	stats := timer.Stats()
	if stats.Runs != 1 || stats.Finished != 1 || stats.Segments != 2 || stats.Pauses != 1 || stats.BestEntries != 2 {
		t.Fatalf("stats = %+v, want 1/1/2/1/2", stats)
	}
	if err := timer.Reset(); err != nil {
		t.Fatalf("Reset failed: %v", err)
	}
	if got := timer.Stats().BestEntries; got != 2 {
		t.Fatalf("best entries after reset = %d, want 2", got)
	}
}

func TestSnapshotRestoreMidRun(t *testing.T) {
	timer := newTimer(4, 4)
	mustStart(t, timer, 100)
	if err := timer.Pause(110); err != nil {
		t.Fatalf("Pause failed: %v", err)
	}
	if err := timer.Resume(130); err != nil {
		t.Fatalf("Resume failed: %v", err)
	}
	mustCheckpoint(t, timer, 1, 150)
	if err := timer.Pause(160); err != nil {
		t.Fatalf("second Pause failed: %v", err)
	}
	data, err := timer.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newTimer(4, 4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	total, ok := restored.TotalFrames()
	if !ok || total != 40 {
		t.Fatalf("restored total = %d/%v, want 40", total, ok)
	}
	segments := restored.Segments()
	if len(segments) != 1 || segments[0].Delta != 30 {
		t.Fatalf("restored segments = %+v, want one split with delta 30", segments)
	}
	if err := restored.Resume(170); err != nil {
		t.Fatalf("Resume after restore failed: %v", err)
	}
	split := mustCheckpoint(t, restored, 2, 180)
	if split.Elapsed != 50 || split.Delta != 20 {
		t.Fatalf("split after restore = %+v, want elapsed 50 delta 20", split)
	}
}

func TestRestoreRejectsMalformed(t *testing.T) {
	timer := newTimer(4, 4)
	mustStart(t, timer, 100)
	mustCheckpoint(t, timer, 1, 120)
	before := timer.Stats()
	if err := timer.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := timer.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after := timer.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	total, ok := timer.TotalFrames()
	if !ok || total != 20 {
		t.Fatalf("total after bad restore = %d/%v, want 20", total, ok)
	}
	if len(timer.Segments()) != 1 {
		t.Fatalf("segments after bad restore = %+v, want one split", timer.Segments())
	}
}
