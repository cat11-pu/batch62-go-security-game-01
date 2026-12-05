package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch62-go-game-av-01"
)

func tempoConfig() impl.TempoConfig {
	return impl.TempoConfig{BlockSamples: 100, MaxEventsPerBlock: 0}
}

func newTempoScheduler(t *testing.T, cfg impl.TempoConfig) *impl.TempoMapScheduler {
	t.Helper()
	scheduler, err := impl.NewTempoMapScheduler(cfg)
	if err != nil {
		t.Fatalf("NewTempoMapScheduler() failed: %v", err)
	}
	return scheduler
}

func mustTempoSegment(t *testing.T, scheduler *impl.TempoMapScheduler, startTick, samplesPerTick int64) {
	t.Helper()
	if err := scheduler.AddSegment(startTick, samplesPerTick); err != nil {
		t.Fatalf("AddSegment(%d, %d) failed: %v", startTick, samplesPerTick, err)
	}
}

func mustTempoEvent(t *testing.T, scheduler *impl.TempoMapScheduler, ev impl.TempoEvent) {
	t.Helper()
	if err := scheduler.ScheduleEvent(ev); err != nil {
		t.Fatalf("ScheduleEvent(%+v) failed: %v", ev, err)
	}
}

func TestTempoSchedulerValidatesConfig(t *testing.T) {
	if _, err := impl.NewTempoMapScheduler(impl.TempoConfig{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero block samples error = %v, want ErrInvalidRequest", err)
	}
	if _, err := impl.NewTempoMapScheduler(impl.TempoConfig{BlockSamples: 10, LoopEnabled: true, LoopStartTick: 5, LoopEndTick: 5}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty loop range error = %v, want ErrInvalidRequest", err)
	}
	scheduler := newTempoScheduler(t, impl.TempoConfig{BlockSamples: 10, MaxEventsPerBlock: 3})
	if got := scheduler.Config(); got.BlockSamples != 10 || got.MaxEventsPerBlock != 3 {
		t.Fatalf("Config() = %+v, want block 10 and budget 3", got)
	}
}

func TestAddSegmentValidatesAndRejectsDuplicates(t *testing.T) {
	scheduler := newTempoScheduler(t, tempoConfig())
	if err := scheduler.AddSegment(-1, 10); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative start error = %v, want ErrInvalidRequest", err)
	}
	if err := scheduler.AddSegment(0, 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero rate error = %v, want ErrInvalidRequest", err)
	}
	mustTempoSegment(t, scheduler, 0, 4)
	if err := scheduler.AddSegment(0, 8); !errors.Is(err, impl.ErrSegmentExists) {
		t.Fatalf("duplicate start error = %v, want ErrSegmentExists", err)
	}
	seg, err := scheduler.SegmentAt(0)
	if err != nil || seg.SamplesPerTick != 4 {
		t.Fatalf("SegmentAt(0) = %+v/%v, want rate 4", seg, err)
	}
}

func TestSegmentLookupAndPositionAcrossSegments(t *testing.T) {
	scheduler := newTempoScheduler(t, tempoConfig())
	mustTempoSegment(t, scheduler, 0, 4)
	mustTempoSegment(t, scheduler, 100, 8)
	early, err := scheduler.SegmentAt(40)
	if err != nil || early.SamplesPerTick != 4 {
		t.Fatalf("SegmentAt(40) = %+v/%v, want rate 4", early, err)
	}
	late, err := scheduler.SegmentAt(140)
	if err != nil || late.SamplesPerTick != 8 {
		t.Fatalf("SegmentAt(140) = %+v/%v, want rate 8", late, err)
	}
	pos, err := scheduler.SamplePosition(50)
	if err != nil || pos != 200 {
		t.Fatalf("SamplePosition(50) = %d/%v, want 200", pos, err)
	}
	pos, err = scheduler.SamplePosition(150)
	if err != nil || pos != 800 {
		t.Fatalf("SamplePosition(150) = %d/%v, want 800", pos, err)
	}
}

func TestScheduleEventRejectsBadInput(t *testing.T) {
	scheduler := newTempoScheduler(t, impl.TempoConfig{BlockSamples: 100, LoopEnabled: true, LoopStartTick: 100, LoopEndTick: 200})
	mustTempoSegment(t, scheduler, 0, 1)
	cases := []impl.TempoEvent{
		{Tick: 150, Kind: impl.KindNote, Sequence: 1},
		{Tick: -1, Kind: impl.KindNote, Sequence: 1, Label: "neg"},
		{Tick: 150, Kind: impl.EventKind(9), Sequence: 1, Label: "kind"},
		{Tick: 150, Kind: impl.KindNote, Sequence: -1, Label: "seq"},
		{Tick: 50, Kind: impl.KindNote, Sequence: 1, Label: "outside"},
	}
	for _, ev := range cases {
		if err := scheduler.ScheduleEvent(ev); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("ScheduleEvent(%+v) error = %v, want ErrInvalidRequest", ev, err)
		}
	}
	mustTempoEvent(t, scheduler, impl.TempoEvent{Tick: 150, Kind: impl.KindNote, Sequence: 1, Label: "ok"})
	if got := scheduler.Pending(); got != 1 {
		t.Fatalf("Pending() = %d, want 1", got)
	}
}

func TestSameTickEventsFollowKindPriorityAndSequence(t *testing.T) {
	scheduler := newTempoScheduler(t, tempoConfig())
	mustTempoSegment(t, scheduler, 0, 1)
	mustTempoEvent(t, scheduler, impl.TempoEvent{Tick: 40, Kind: impl.KindControl, Sequence: 1, Label: "control"})
	mustTempoEvent(t, scheduler, impl.TempoEvent{Tick: 40, Kind: impl.KindNote, Sequence: 5, Label: "note-5"})
	mustTempoEvent(t, scheduler, impl.TempoEvent{Tick: 40, Kind: impl.KindCue, Sequence: 0, Label: "cue"})
	mustTempoEvent(t, scheduler, impl.TempoEvent{Tick: 40, Kind: impl.KindNote, Sequence: 2, Label: "note-2"})
	block, err := scheduler.NextBlock()
	if err != nil {
		t.Fatalf("NextBlock() failed: %v", err)
	}
	if len(block.Events) != 4 {
		t.Fatalf("block events = %d, want 4", len(block.Events))
	}
	want := []struct {
		kind impl.EventKind
		seq  int
	}{
		{impl.KindNote, 2},
		{impl.KindNote, 5},
		{impl.KindControl, 1},
		{impl.KindCue, 0},
	}
	for i, item := range want {
		got := block.Events[i].Event
		if got.Kind != item.kind || got.Sequence != item.seq {
			t.Fatalf("event %d = kind %v sequence %d, want kind %v sequence %d", i, got.Kind, got.Sequence, item.kind, item.seq)
		}
	}
}

func TestBlockEventBudgetDropsTailAndCountsOverflow(t *testing.T) {
	scheduler := newTempoScheduler(t, impl.TempoConfig{BlockSamples: 1000, MaxEventsPerBlock: 2})
	mustTempoSegment(t, scheduler, 0, 1)
	mustTempoEvent(t, scheduler, impl.TempoEvent{Tick: 10, Kind: impl.KindNote, Sequence: 1, Label: "a"})
	mustTempoEvent(t, scheduler, impl.TempoEvent{Tick: 20, Kind: impl.KindNote, Sequence: 2, Label: "b"})
	mustTempoEvent(t, scheduler, impl.TempoEvent{Tick: 30, Kind: impl.KindNote, Sequence: 3, Label: "c"})
	block, err := scheduler.NextBlock()
	if err != nil {
		t.Fatalf("NextBlock() failed: %v", err)
	}
	if len(block.Events) != 2 || block.Overflow != 1 {
		t.Fatalf("block = %d events, overflow %d, want 2 and 1", len(block.Events), block.Overflow)
	}
	if block.Events[0].Event.Label != "a" || block.Events[1].Event.Label != "b" {
		t.Fatalf("kept events = %q/%q, want a/b", block.Events[0].Event.Label, block.Events[1].Event.Label)
	}
	if stats := scheduler.Stats(); stats.Overflow != 1 || stats.DeliveredSlices != 2 {
		t.Fatalf("stats = %+v, want one overflow and two slices", stats)
	}
}

func TestDeliverBlockRequiresSequentialBlocks(t *testing.T) {
	scheduler := newTempoScheduler(t, tempoConfig())
	mustTempoSegment(t, scheduler, 0, 1)
	if _, err := scheduler.DeliverBlock(1); !errors.Is(err, impl.ErrBlockOutOfOrder) {
		t.Fatalf("skipping to block 1 error = %v, want ErrBlockOutOfOrder", err)
	}
	if _, err := scheduler.DeliverBlock(-1); !errors.Is(err, impl.ErrBlockOutOfOrder) {
		t.Fatalf("negative block error = %v, want ErrBlockOutOfOrder", err)
	}
	if _, err := scheduler.DeliverBlock(0); err != nil {
		t.Fatalf("DeliverBlock(0) failed: %v", err)
	}
	if _, err := scheduler.DeliverBlock(2); !errors.Is(err, impl.ErrBlockOutOfOrder) {
		t.Fatalf("skipping to block 2 error = %v, want ErrBlockOutOfOrder", err)
	}
}

func TestRepeatedBlockDeliveryIsIdempotent(t *testing.T) {
	scheduler := newTempoScheduler(t, tempoConfig())
	mustTempoSegment(t, scheduler, 0, 1)
	mustTempoEvent(t, scheduler, impl.TempoEvent{Tick: 10, Kind: impl.KindNote, Sequence: 1, Label: "a"})
	mustTempoEvent(t, scheduler, impl.TempoEvent{Tick: 20, Kind: impl.KindNote, Sequence: 2, Label: "b"})
	first, err := scheduler.DeliverBlock(0)
	if err != nil {
		t.Fatalf("first DeliverBlock(0) failed: %v", err)
	}
	second, err := scheduler.DeliverBlock(0)
	if err != nil {
		t.Fatalf("repeated DeliverBlock(0) failed: %v", err)
	}
	if len(first.Events) != len(second.Events) || second.Block != 0 || second.SampleCount != 100 {
		t.Fatalf("repeated delivery = %+v, want the original block", second)
	}
	stats := scheduler.Stats()
	if stats.DeliveredBlocks != 1 || stats.DeliveredSlices != 2 {
		t.Fatalf("stats after repeated delivery = %+v, want one block and two slices", stats)
	}
}

func TestNonLoopBlocksCarryEventsInOrder(t *testing.T) {
	scheduler := newTempoScheduler(t, tempoConfig())
	mustTempoSegment(t, scheduler, 0, 1)
	mustTempoEvent(t, scheduler, impl.TempoEvent{Tick: 20, Kind: impl.KindNote, Sequence: 1, Label: "early"})
	mustTempoEvent(t, scheduler, impl.TempoEvent{Tick: 120, Kind: impl.KindNote, Sequence: 2, Label: "late"})
	first, err := scheduler.NextBlock()
	if err != nil {
		t.Fatalf("first NextBlock() failed: %v", err)
	}
	if first.Block != 0 || len(first.Events) != 1 || first.Events[0].SamplePosition != 20 {
		t.Fatalf("first block = %+v, want block 0 with position 20", first)
	}
	second, err := scheduler.NextBlock()
	if err != nil {
		t.Fatalf("second NextBlock() failed: %v", err)
	}
	if second.Block != 1 || len(second.Events) != 1 || second.Events[0].SamplePosition != 120 {
		t.Fatalf("second block = %+v, want block 1 with position 120", second)
	}
	if stats := scheduler.Stats(); stats.DeliveredBlocks != 2 || stats.DeliveredSlices != 2 {
		t.Fatalf("stats = %+v, want two blocks and two slices", stats)
	}
}

func TestLoopBlocksWrapAndKeepBlockNumbersIncreasing(t *testing.T) {
	scheduler := newTempoScheduler(t, impl.TempoConfig{BlockSamples: 250, LoopEnabled: true, LoopStartTick: 0, LoopEndTick: 100})
	mustTempoSegment(t, scheduler, 0, 10)
	for block := 0; block < 4; block++ {
		delivered, err := scheduler.NextBlock()
		if err != nil {
			t.Fatalf("block %d failed: %v", block, err)
		}
		if delivered.Block != block || delivered.Wrapped || delivered.SampleCount != 250 {
			t.Fatalf("block %d = %+v, want a full non-wrapped block", block, delivered)
		}
	}
	wrapped, err := scheduler.NextBlock()
	if err != nil {
		t.Fatalf("wrapped block failed: %v", err)
	}
	if wrapped.Block != 4 || !wrapped.Wrapped || wrapped.SampleCount != 250 {
		t.Fatalf("wrapped block = %+v, want block 4 with Wrapped true", wrapped)
	}
}

func TestLoopWrapSplitsCrossingEventIntoTailAndHead(t *testing.T) {
	scheduler := newTempoScheduler(t, impl.TempoConfig{BlockSamples: 250, LoopEnabled: true, LoopStartTick: 0, LoopEndTick: 100})
	mustTempoSegment(t, scheduler, 0, 10)
	mustTempoEvent(t, scheduler, impl.TempoEvent{Tick: 90, DurationTicks: 20, Kind: impl.KindNote, Sequence: 1, Label: "cross"})
	var tail, head impl.EventDelivery
	foundTail := false
	foundHead := false
	for block := 0; block < 5; block++ {
		delivered, err := scheduler.NextBlock()
		if err != nil {
			t.Fatalf("block %d failed: %v", block, err)
		}
		for _, ev := range delivered.Events {
			switch ev.Part {
			case "tail":
				tail = ev
				foundTail = true
			case "head":
				head = ev
				foundHead = true
			}
		}
	}
	if !foundTail || !foundHead {
		t.Fatalf("tail delivered %v, head delivered %v, want both", foundTail, foundHead)
	}
	if tail.SamplePosition != 900 || tail.LengthSamples != 100 {
		t.Fatalf("tail = %+v, want position 900 and length 100", tail)
	}
	if head.SamplePosition != 0 || head.LengthSamples != 100 {
		t.Fatalf("head = %+v, want position 0 and length 100", head)
	}
	if tail.LengthSamples+head.LengthSamples != 200 {
		t.Fatalf("split length = %d, want 200", tail.LengthSamples+head.LengthSamples)
	}
}

func TestStatsAndResetKeepSegments(t *testing.T) {
	scheduler := newTempoScheduler(t, tempoConfig())
	mustTempoSegment(t, scheduler, 0, 1)
	mustTempoEvent(t, scheduler, impl.TempoEvent{Tick: 10, Kind: impl.KindNote, Sequence: 1, Label: "a"})
	mustTempoEvent(t, scheduler, impl.TempoEvent{Tick: 20, Kind: impl.KindControl, Sequence: 2, Label: "b"})
	if _, err := scheduler.NextBlock(); err != nil {
		t.Fatalf("NextBlock() failed: %v", err)
	}
	stats := scheduler.Stats()
	if stats.Events != 2 || stats.DeliveredBlocks != 1 || stats.DeliveredSlices != 2 {
		t.Fatalf("stats = %+v, want two events, one block and two slices", stats)
	}
	scheduler.Reset()
	if got := scheduler.Pending(); got != 0 {
		t.Fatalf("Pending() after Reset = %d, want 0", got)
	}
	if got := scheduler.Stats(); got.Events != 0 || got.DeliveredBlocks != 0 || got.DeliveredSlices != 0 {
		t.Fatalf("stats after Reset = %+v, want zeroed counters", got)
	}
	if seg, err := scheduler.SegmentAt(10); err != nil || seg.SamplesPerTick != 1 {
		t.Fatalf("SegmentAt after Reset = %+v/%v, want the kept segment", seg, err)
	}
	block, err := scheduler.NextBlock()
	if err != nil || block.Block != 0 || len(block.Events) != 0 {
		t.Fatalf("block after Reset = %+v/%v, want empty block 0", block, err)
	}
}

func TestSnapshotRestorePreservesCursorAndPendingEvents(t *testing.T) {
	scheduler := newTempoScheduler(t, tempoConfig())
	mustTempoSegment(t, scheduler, 0, 1)
	mustTempoEvent(t, scheduler, impl.TempoEvent{Tick: 10, Kind: impl.KindNote, Sequence: 1, Label: "a"})
	mustTempoEvent(t, scheduler, impl.TempoEvent{Tick: 150, Kind: impl.KindNote, Sequence: 2, Label: "b"})
	if _, err := scheduler.NextBlock(); err != nil {
		t.Fatalf("NextBlock() failed: %v", err)
	}
	data, err := scheduler.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	restored := newTempoScheduler(t, tempoConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() failed: %v", err)
	}
	if restored.Stats() != scheduler.Stats() || restored.Pending() != 2 {
		t.Fatalf("restored stats = %+v pending %d, want %+v and 2", restored.Stats(), restored.Pending(), scheduler.Stats())
	}
	originalBlock, err := scheduler.NextBlock()
	if err != nil {
		t.Fatalf("original NextBlock() failed: %v", err)
	}
	restoredBlock, err := restored.NextBlock()
	if err != nil {
		t.Fatalf("restored NextBlock() failed: %v", err)
	}
	if originalBlock.Block != restoredBlock.Block || len(originalBlock.Events) != len(restoredBlock.Events) {
		t.Fatalf("restored block = %+v, want %+v", restoredBlock, originalBlock)
	}
	if len(restoredBlock.Events) != 1 || restoredBlock.Events[0].SamplePosition != 150 {
		t.Fatalf("restored block events = %+v, want the pending event at 150", restoredBlock.Events)
	}
}

func TestRestoreRejectsMalformedSnapshotAndKeepsState(t *testing.T) {
	scheduler := newTempoScheduler(t, tempoConfig())
	mustTempoSegment(t, scheduler, 0, 1)
	mustTempoEvent(t, scheduler, impl.TempoEvent{Tick: 10, Kind: impl.KindNote, Sequence: 1, Label: "a"})
	mustTempoEvent(t, scheduler, impl.TempoEvent{Tick: 150, Kind: impl.KindNote, Sequence: 2, Label: "b"})
	if _, err := scheduler.NextBlock(); err != nil {
		t.Fatalf("NextBlock() failed: %v", err)
	}
	before := scheduler.Stats()
	if err := scheduler.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := scheduler.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if scheduler.Stats() != before || scheduler.Pending() != 2 {
		t.Fatalf("state after bad restore = %+v pending %d, want %+v and 2", scheduler.Stats(), scheduler.Pending(), before)
	}
	block, err := scheduler.NextBlock()
	if err != nil || block.Block != 1 || len(block.Events) != 1 {
		t.Fatalf("block after bad restore = %+v/%v, want pending event in block 1", block, err)
	}
}

func TestConcurrentEventRegistrationIsDeterministic(t *testing.T) {
	scheduler := newTempoScheduler(t, impl.TempoConfig{BlockSamples: 10000})
	mustTempoSegment(t, scheduler, 0, 1)
	const workers = 40
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			_ = scheduler.ScheduleEvent(impl.TempoEvent{Tick: int64(index * 10), Kind: impl.KindNote, Sequence: index, Label: "event"})
		}(i)
	}
	wg.Wait()
	if got := scheduler.Pending(); got != workers {
		t.Fatalf("Pending() = %d, want %d", got, workers)
	}
	block, err := scheduler.NextBlock()
	if err != nil {
		t.Fatalf("NextBlock() failed: %v", err)
	}
	if len(block.Events) != workers {
		t.Fatalf("block events = %d, want %d", len(block.Events), workers)
	}
	for i, ev := range block.Events {
		if ev.Event.Tick != int64(i*10) || ev.Event.Sequence != i {
			t.Fatalf("event %d = tick %d sequence %d, want tick %d sequence %d", i, ev.Event.Tick, ev.Event.Sequence, i*10, i)
		}
	}
}
