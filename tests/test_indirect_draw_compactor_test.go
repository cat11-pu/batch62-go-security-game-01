package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch62-go-game-render-09"
)

func newDrawCompactor(instances, segments, perFrame int) *impl.IndirectDrawCompactor {
	return impl.NewIndirectDrawCompactor(impl.DrawConfig{
		MaxInstances:         instances,
		MaxSegments:          segments,
		MaxInstancesPerFrame: perFrame,
	})
}

func markVisible(t *testing.T, c *impl.IndirectDrawCompactor, indexes ...int) {
	t.Helper()
	for _, index := range indexes {
		if err := c.SetVisible(index, true); err != nil {
			t.Fatalf("SetVisible(%d, true) failed: %v", index, err)
		}
	}
}

func compactFrame(t *testing.T, c *impl.IndirectDrawCompactor) impl.DrawFrame {
	t.Helper()
	frame, err := c.Compact()
	if err != nil {
		t.Fatalf("Compact failed: %v", err)
	}
	return frame
}

func TestSetVisibleRejectsOutOfRange(t *testing.T) {
	c := newDrawCompactor(8, 4, 0)
	if err := c.SetVisible(-1, true); !errors.Is(err, impl.ErrInstanceOutOfRange) {
		t.Fatalf("negative index error = %v, want ErrInstanceOutOfRange", err)
	}
	if err := c.SetVisible(8, true); !errors.Is(err, impl.ErrInstanceOutOfRange) {
		t.Fatalf("overflow index error = %v, want ErrInstanceOutOfRange", err)
	}
	if err := c.SetVisible(0, true); err != nil {
		t.Fatalf("valid index error = %v, want nil", err)
	}
	if got := c.VisibleCount(); got != 1 {
		t.Fatalf("visible count = %d, want 1", got)
	}
	if err := c.SetVisible(0, false); err != nil {
		t.Fatalf("clear index error = %v, want nil", err)
	}
	if got := c.VisibleCount(); got != 0 {
		t.Fatalf("visible count after clear = %d, want 0", got)
	}
	broken := newDrawCompactor(0, 4, 0)
	if _, err := broken.Compact(); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero instance config error = %v, want ErrInvalidRequest", err)
	}
}

func TestBeginFrameClearsMarks(t *testing.T) {
	c := newDrawCompactor(8, 4, 0)
	markVisible(t, c, 1, 2, 3)
	c.BeginFrame()
	if c.Frame() != 1 {
		t.Fatalf("frame = %d, want 1", c.Frame())
	}
	if got := c.VisibleCount(); got != 0 {
		t.Fatalf("visible count = %d, want 0 after a new frame", got)
	}
	if len(c.Segments()) != 0 {
		t.Fatalf("segments = %+v, want none before compact", c.Segments())
	}
}

func TestCompactSingleRun(t *testing.T) {
	c := newDrawCompactor(8, 4, 0)
	markVisible(t, c, 1, 2, 3, 4)
	frame := compactFrame(t, c)
	if len(frame.Segments) != 1 {
		t.Fatalf("segments = %+v, want one", frame.Segments)
	}
	if frame.Segments[0] != (impl.DrawSegment{First: 1, Count: 4}) {
		t.Fatalf("segment = %+v, want first 1 count 4", frame.Segments[0])
	}
	if frame.Instances != 4 || frame.DroppedInstances != 0 || !frame.Sealed || frame.Frame != 1 {
		t.Fatalf("frame = %+v, want four instances sealed in frame 1", frame)
	}
}

func TestCompactTwoRuns(t *testing.T) {
	c := newDrawCompactor(8, 4, 0)
	markVisible(t, c, 0, 1, 4, 5, 6)
	frame := compactFrame(t, c)
	if len(frame.Segments) != 2 {
		t.Fatalf("segments = %+v, want two", frame.Segments)
	}
	if frame.Segments[0] != (impl.DrawSegment{First: 0, Count: 2}) {
		t.Fatalf("first segment = %+v, want first 0 count 2", frame.Segments[0])
	}
	if frame.Segments[1] != (impl.DrawSegment{First: 4, Count: 3}) {
		t.Fatalf("second segment = %+v, want first 4 count 3", frame.Segments[1])
	}
	if frame.Instances != 5 {
		t.Fatalf("instances = %d, want 5", frame.Instances)
	}
}

func TestCompactPreservesAscendingOrder(t *testing.T) {
	c := newDrawCompactor(8, 4, 0)
	markVisible(t, c, 7, 6, 5, 2, 1)
	frame := compactFrame(t, c)
	if len(frame.Segments) != 2 {
		t.Fatalf("segments = %+v, want two", frame.Segments)
	}
	if frame.Segments[0].First != 1 || frame.Segments[0].Count != 2 {
		t.Fatalf("first segment = %+v, want first 1 count 2", frame.Segments[0])
	}
	if frame.Segments[1].First != 5 || frame.Segments[1].Count != 3 {
		t.Fatalf("second segment = %+v, want first 5 count 3", frame.Segments[1])
	}
}

func TestCompactGapNotMerged(t *testing.T) {
	c := newDrawCompactor(8, 4, 0)
	markVisible(t, c, 0, 1, 3, 4)
	frame := compactFrame(t, c)
	if len(frame.Segments) != 2 {
		t.Fatalf("segments = %+v, want two segments across a visible gap", frame.Segments)
	}
	if frame.Segments[0] != (impl.DrawSegment{First: 0, Count: 2}) || frame.Segments[1] != (impl.DrawSegment{First: 3, Count: 2}) {
		t.Fatalf("segments = %+v, want {0,2} and {3,2}", frame.Segments)
	}
}

func TestSegmentBudgetDropsTail(t *testing.T) {
	c := newDrawCompactor(8, 2, 0)
	markVisible(t, c, 0, 1, 3, 4, 6, 7)
	frame := compactFrame(t, c)
	if len(frame.Segments) != 2 {
		t.Fatalf("segments = %+v, want two after the segment budget", frame.Segments)
	}
	if frame.Segments[0].First != 0 || frame.Segments[1].First != 3 {
		t.Fatalf("segments = %+v, want the first two runs", frame.Segments)
	}
	if frame.Instances != 4 || frame.DroppedInstances != 2 {
		t.Fatalf("frame = %+v, want four committed and two dropped", frame)
	}
}

func TestInstanceBudgetExactFit(t *testing.T) {
	c := newDrawCompactor(8, 0, 5)
	markVisible(t, c, 0, 1, 3, 4, 5)
	frame := compactFrame(t, c)
	if len(frame.Segments) != 2 {
		t.Fatalf("segments = %+v, want two", frame.Segments)
	}
	if frame.Instances != 5 || frame.DroppedInstances != 0 {
		t.Fatalf("frame = %+v, want five committed and none dropped", frame)
	}
}

func TestCompactIdempotent(t *testing.T) {
	c := newDrawCompactor(8, 4, 0)
	markVisible(t, c, 0, 1, 4, 5)
	first := compactFrame(t, c)
	second := compactFrame(t, c)
	if len(first.Segments) != len(second.Segments) {
		t.Fatalf("segment counts = %d/%d, want the same", len(first.Segments), len(second.Segments))
	}
	for i := range first.Segments {
		if first.Segments[i] != second.Segments[i] {
			t.Fatalf("segment %d = %+v, want %+v", i, second.Segments[i], first.Segments[i])
		}
	}
	if stats := c.Stats(); stats.Frames != 1 {
		t.Fatalf("compacted frames = %d, want 1", stats.Frames)
	}
}

func TestSetVisibleFalseSplitsRun(t *testing.T) {
	c := newDrawCompactor(8, 4, 0)
	markVisible(t, c, 0, 1, 2, 3, 4)
	if err := c.SetVisible(2, false); err != nil {
		t.Fatalf("SetVisible(2, false) failed: %v", err)
	}
	frame := compactFrame(t, c)
	if len(frame.Segments) != 2 {
		t.Fatalf("segments = %+v, want two", frame.Segments)
	}
	if frame.Segments[0] != (impl.DrawSegment{First: 0, Count: 2}) {
		t.Fatalf("first segment = %+v, want first 0 count 2", frame.Segments[0])
	}
	if frame.Segments[1] != (impl.DrawSegment{First: 3, Count: 2}) {
		t.Fatalf("second segment = %+v, want first 3 count 2", frame.Segments[1])
	}
}

func TestStatsTrackCompactedFrames(t *testing.T) {
	c := newDrawCompactor(8, 4, 0)
	markVisible(t, c, 0, 1, 2)
	compactFrame(t, c)
	c.BeginFrame()
	markVisible(t, c, 0, 1, 3, 4)
	compactFrame(t, c)
	stats := c.Stats()
	if stats.Frames != 2 || stats.LastSegments != 2 || stats.LastInstances != 4 || stats.Dropped != 0 {
		t.Fatalf("stats = %+v, want two frames with two segments and four instances", stats)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	c := newDrawCompactor(8, 4, 0)
	c.BeginFrame()
	markVisible(t, c, 0, 1, 3, 4)
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newDrawCompactor(8, 4, 0)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Frame() != c.Frame() {
		t.Fatalf("restored frame = %d, want %d", restored.Frame(), c.Frame())
	}
	frame := compactFrame(t, restored)
	if len(frame.Segments) != 2 || frame.Segments[0] != (impl.DrawSegment{First: 0, Count: 2}) || frame.Segments[1] != (impl.DrawSegment{First: 3, Count: 2}) {
		t.Fatalf("restored compact = %+v, want {0,2} and {3,2}", frame)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	c := newDrawCompactor(8, 4, 0)
	markVisible(t, c, 0, 1, 2)
	if err := c.Restore([]byte("not-a-draw-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if got := c.VisibleCount(); got != 3 {
		t.Fatalf("visible count after bad restore = %d, want 3", got)
	}
}

func TestConcurrentSetVisible(t *testing.T) {
	c := newDrawCompactor(8, 4, 0)
	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			errs <- c.SetVisible(index, true)
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent SetVisible error = %v, want nil", err)
		}
	}
	if got := c.VisibleCount(); got != workers {
		t.Fatalf("visible count = %d, want %d", got, workers)
	}
	frame := compactFrame(t, c)
	if len(frame.Segments) != 1 || frame.Segments[0] != (impl.DrawSegment{First: 0, Count: workers}) {
		t.Fatalf("frame = %+v, want one segment covering every instance", frame)
	}
}

func TestNewFrameAfterCompactResets(t *testing.T) {
	c := newDrawCompactor(8, 4, 0)
	markVisible(t, c, 0, 1)
	compactFrame(t, c)
	c.BeginFrame()
	markVisible(t, c, 3, 4, 5)
	frame := compactFrame(t, c)
	if frame.Frame != 2 {
		t.Fatalf("frame = %d, want 2", frame.Frame)
	}
	if len(frame.Segments) != 1 || frame.Segments[0] != (impl.DrawSegment{First: 3, Count: 3}) {
		t.Fatalf("frame = %+v, want only the segment from the new frame", frame)
	}
	if stats := c.Stats(); stats.Frames != 2 || stats.LastInstances != 3 {
		t.Fatalf("stats = %+v, want two compacted frames and three instances", stats)
	}
}
