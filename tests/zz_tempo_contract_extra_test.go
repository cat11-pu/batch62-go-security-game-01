package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch62-go-game-av-01"
)

func extraScheduler(t *testing.T, cfg impl.TempoConfig) *impl.TempoMapScheduler {
	t.Helper()
	scheduler, err := impl.NewTempoMapScheduler(cfg)
	if err != nil {
		t.Fatalf("NewTempoMapScheduler() failed: %v", err)
	}
	return scheduler
}

func TestExtraDuplicateEventKeepsFirstContent(t *testing.T) {
	scheduler := extraScheduler(t, impl.TempoConfig{BlockSamples: 100})
	mustTempoSegment(t, scheduler, 0, 1)
	first := impl.TempoEvent{Tick: 10, DurationTicks: 3, Kind: impl.KindNote, Sequence: 1, Label: "first"}
	second := impl.TempoEvent{Tick: 10, DurationTicks: 9, Kind: impl.KindNote, Sequence: 1, Label: "second"}
	mustTempoEvent(t, scheduler, first)
	mustTempoEvent(t, scheduler, second)
	if got := scheduler.Pending(); got != 1 {
		t.Fatalf("Pending() = %d, want 1 distinct event", got)
	}
	block, err := scheduler.NextBlock()
	if err != nil {
		t.Fatalf("NextBlock() failed: %v", err)
	}
	if len(block.Events) != 1 {
		t.Fatalf("block events = %d, want 1", len(block.Events))
	}
	got := block.Events[0]
	if got.Event.Label != "first" || got.Event.DurationTicks != 3 {
		t.Fatalf("duplicate retained %+v, want first content (label first, duration 3)", got.Event)
	}
	if got.LengthSamples != 3 {
		t.Fatalf("LengthSamples = %d, want 3", got.LengthSamples)
	}
}

func TestExtraSegmentBoundaryUsesNewRateAndStaysContinuous(t *testing.T) {
	scheduler := extraScheduler(t, impl.TempoConfig{BlockSamples: 100})
	mustTempoSegment(t, scheduler, 0, 4)
	mustTempoSegment(t, scheduler, 100, 8)
	boundary, err := scheduler.SegmentAt(100)
	if err != nil || boundary.SamplesPerTick != 8 {
		t.Fatalf("SegmentAt(100) = %+v/%v, want new segment rate 8", boundary, err)
	}
	want := map[int64]int64{0: 0, 99: 396, 100: 400, 101: 408, 150: 800}
	for tick, wantPos := range want {
		got, err := scheduler.SamplePosition(tick)
		if err != nil || got != wantPos {
			t.Fatalf("SamplePosition(%d) = %d/%v, want %d", tick, got, err, wantPos)
		}
	}
	if _, err := scheduler.SamplePosition(0); err != nil {
		t.Fatalf("SamplePosition(0) failed: %v", err)
	}
	missing := extraScheduler(t, impl.TempoConfig{BlockSamples: 10})
	mustTempoSegment(t, missing, 10, 1)
	if _, err := missing.SamplePosition(0); !errors.Is(err, impl.ErrSegmentMissing) {
		t.Fatalf("SamplePosition(0) without tick-0 segment error = %v, want ErrSegmentMissing", err)
	}
	if _, err := missing.SegmentAt(5); !errors.Is(err, impl.ErrSegmentMissing) {
		t.Fatalf("SegmentAt(5) before first segment error = %v, want ErrSegmentMissing", err)
	}
}

func TestExtraLoopShortBlockIsRemainderOnly(t *testing.T) {
	scheduler := extraScheduler(t, impl.TempoConfig{
		BlockSamples: 30, LoopEnabled: true, LoopStartTick: 0, LoopEndTick: 100,
	})
	mustTempoSegment(t, scheduler, 0, 1)
	wantCounts := []int{30, 30, 30, 10}
	for i, wantCount := range wantCounts {
		block, err := scheduler.NextBlock()
		if err != nil {
			t.Fatalf("block %d failed: %v", i, err)
		}
		if block.Block != i || block.SampleCount != wantCount || block.Wrapped {
			t.Fatalf("round-one block %d = %+v, want block %d count %d wrapped=false", i, block, i, wantCount)
		}
	}
	next, err := scheduler.NextBlock()
	if err != nil {
		t.Fatalf("round-two first block failed: %v", err)
	}
	if next.Block != 4 || next.SampleCount != 30 || !next.Wrapped {
		t.Fatalf("block after short round = %+v, want block 4 full wrapped block", next)
	}

	alt := extraScheduler(t, impl.TempoConfig{
		BlockSamples: 250, LoopEnabled: true, LoopStartTick: 0, LoopEndTick: 100,
	})
	mustTempoSegment(t, alt, 0, 7) // loop length 700 samples -> 250/250/200
	for i, wantCount := range []int{250, 250, 200} {
		block, err := alt.NextBlock()
		if err != nil {
			t.Fatalf("alt block %d failed: %v", i, err)
		}
		if block.Block != i || block.SampleCount != wantCount {
			t.Fatalf("alt block %d count = %d, want %d", i, block.SampleCount, wantCount)
		}
	}
}

func TestExtraLoopRejectsDurationAtOrAboveLoopLength(t *testing.T) {
	scheduler := extraScheduler(t, impl.TempoConfig{
		BlockSamples: 100, LoopEnabled: true, LoopStartTick: 0, LoopEndTick: 100,
	})
	mustTempoSegment(t, scheduler, 0, 10) // loop length = 1000 samples
	bad := []impl.TempoEvent{
		{Tick: 0, DurationTicks: 100, Kind: impl.KindNote, Sequence: 1, Label: "equal"},
		{Tick: 0, DurationTicks: 101, Kind: impl.KindNote, Sequence: 2, Label: "longer"},
		{Tick: 50, DurationTicks: 100, Kind: impl.KindNote, Sequence: 3, Label: "half-start-equal"},
	}
	for _, ev := range bad {
		if err := scheduler.ScheduleEvent(ev); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("ScheduleEvent(%s) error = %v, want ErrInvalidRequest", ev.Label, err)
		}
	}
	mustTempoEvent(t, scheduler, impl.TempoEvent{
		Tick: 0, DurationTicks: 99, Kind: impl.KindNote, Sequence: 4, Label: "fits",
	})
}

func TestExtraLoopSplitAcrossTempoSwitchKeepsTotalLength(t *testing.T) {
	scheduler := extraScheduler(t, impl.TempoConfig{
		BlockSamples: 250, LoopEnabled: true, LoopStartTick: 0, LoopEndTick: 100,
	})
	mustTempoSegment(t, scheduler, 0, 4)
	mustTempoSegment(t, scheduler, 80, 8) // loop length 480 -> blocks 250 + short 230
	mustTempoEvent(t, scheduler, impl.TempoEvent{
		Tick: 90, DurationTicks: 20, Kind: impl.KindNote, Sequence: 1, Label: "cross-switch",
	})
	var tail, head *impl.EventDelivery
	for block := 0; block < 3; block++ {
		delivery, err := scheduler.NextBlock()
		if err != nil {
			t.Fatalf("block %d failed: %v", block, err)
		}
		for i := range delivery.Events {
			switch delivery.Events[i].Part {
			case "tail":
				tail = &delivery.Events[i]
			case "head":
				head = &delivery.Events[i]
			}
		}
	}
	if tail == nil || head == nil {
		t.Fatalf("tail=%v head=%v, want both slices", tail, head)
	}
	if tail.SamplePosition != 400 || tail.LengthSamples != 80 {
		t.Fatalf("tail = %+v, want position 400 length 80", tail)
	}
	if head.SamplePosition != 0 || head.LengthSamples != 80 {
		t.Fatalf("head = %+v, want position 0 length 80", head)
	}
	if tail.LengthSamples+head.LengthSamples != 160 {
		t.Fatalf("split total = %d, want original 160 samples", tail.LengthSamples+head.LengthSamples)
	}
}

func TestExtraSnapshotRestoresCursorCacheAndOverflow(t *testing.T) {
	cfg := impl.TempoConfig{BlockSamples: 1000, MaxEventsPerBlock: 2}
	scheduler := extraScheduler(t, cfg)
	mustTempoSegment(t, scheduler, 0, 1)
	mustTempoEvent(t, scheduler, impl.TempoEvent{Tick: 10, Kind: impl.KindNote, Sequence: 1, Label: "a"})
	mustTempoEvent(t, scheduler, impl.TempoEvent{Tick: 20, Kind: impl.KindNote, Sequence: 2, Label: "b"})
	mustTempoEvent(t, scheduler, impl.TempoEvent{Tick: 30, Kind: impl.KindNote, Sequence: 3, Label: "c"})
	first, err := scheduler.NextBlock()
	if err != nil || first.Block != 0 || len(first.Events) != 2 || first.Overflow != 1 {
		t.Fatalf("first block = %+v/%v, want block0 with 2 events and overflow 1", first, err)
	}
	if _, err := scheduler.NextBlock(); err != nil { // empty block 1 advances cursor to 2
		t.Fatalf("empty block failed: %v", err)
	}
	before := scheduler.Stats()
	if before.DeliveredBlocks != 2 || before.DeliveredSlices != 2 || before.Overflow != 1 {
		t.Fatalf("before snapshot stats = %+v, want blocks2 slices2 overflow1", before)
	}
	data, err := scheduler.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}

	restored := extraScheduler(t, cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() failed: %v", err)
	}
	if restored.Stats() != before {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), before)
	}
	cached, err := restored.DeliverBlock(0)
	if err != nil {
		t.Fatalf("DeliverBlock(0) after restore failed: %v", err)
	}
	if len(cached.Events) != 2 || cached.Overflow != 1 || cached.Events[0].Event.Label != "a" || cached.Events[1].Event.Label != "b" {
		t.Fatalf("cached block0 = %+v, want the original overflow-limited first result", cached)
	}
	if stats := restored.Stats(); stats.DeliveredBlocks != 2 || stats.Overflow != 1 {
		t.Fatalf("stats after cached replay = %+v, cursor/overflow must not move", stats)
	}
	next, err := restored.NextBlock()
	if err != nil {
		t.Fatalf("NextBlock after restore failed: %v", err)
	}
	if next.Block != 2 || len(next.Events) != 0 || next.Overflow != 0 {
		t.Fatalf("next block after restore = %+v, want block 2 empty", next)
	}
	if stats := restored.Stats(); stats.DeliveredBlocks != 3 || stats.Overflow != 1 {
		t.Fatalf("stats after advance = %+v, want blocks3 overflow1", stats)
	}
}

func TestExtraRestoreRejectsUnrecognizedPayloadAndKeepsState(t *testing.T) {
	scheduler := extraScheduler(t, impl.TempoConfig{BlockSamples: 100})
	mustTempoSegment(t, scheduler, 0, 1)
	mustTempoEvent(t, scheduler, impl.TempoEvent{Tick: 10, Kind: impl.KindNote, Sequence: 1, Label: "a"})
	if _, err := scheduler.NextBlock(); err != nil {
		t.Fatalf("NextBlock failed: %v", err)
	}
	before := scheduler.Stats()
	payloads := [][]byte{
		nil,
		{},
		[]byte("not-a-snapshot"),
		[]byte("{}"),
		[]byte(`{"magic":"unknown","version":1}`),
		[]byte(`{"magic":"gsb/batch62-go-game-av-01:tempo-map-scheduler","version":99}`),
		[]byte(`{"magic":"gsb/batch62-go-game-av-01:tempo-map-scheduler","version":1,`),
	}
	for _, payload := range payloads {
		if err := scheduler.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", payload, err)
		}
	}
	if scheduler.Stats() != before || scheduler.Pending() != 1 {
		t.Fatalf("state changed after bad restores: stats=%+v pending=%d, want %+v/1", scheduler.Stats(), scheduler.Pending(), before)
	}
	block, err := scheduler.NextBlock()
	if err != nil || block.Block != 1 {
		t.Fatalf("advance after bad restore = %+v/%v, want block 1", block, err)
	}
}

func TestExtraConcurrentNextBlockEachCallerGetsDistinctBlock(t *testing.T) {
	scheduler := extraScheduler(t, impl.TempoConfig{BlockSamples: 10000})
	const workers = 64
	var wg sync.WaitGroup
	results := make(chan int, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			block, err := scheduler.NextBlock()
			if err != nil {
				errs <- err
				return
			}
			results <- block.Block
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent NextBlock error: %v", err)
	}
	seen := make(map[int]bool, workers)
	for block := range results {
		if seen[block] {
			t.Fatalf("block number %d delivered twice", block)
		}
		seen[block] = true
	}
	for i := 0; i < workers; i++ {
		if !seen[i] {
			t.Fatalf("block %d missing from concurrent advances", i)
		}
	}
	if stats := scheduler.Stats(); stats.DeliveredBlocks != workers {
		t.Fatalf("DeliveredBlocks = %d, want %d", stats.DeliveredBlocks, workers)
	}

	shared := extraScheduler(t, impl.TempoConfig{BlockSamples: 100})
	var wg2 sync.WaitGroup
	firsts := make(chan int, 32)
	for i := 0; i < 32; i++ {
		wg2.Add(1)
		go func() {
			defer wg2.Done()
			block, err := shared.DeliverBlock(0)
			if err != nil {
				t.Errorf("concurrent DeliverBlock(0) error: %v", err)
				return
			}
			firsts <- len(block.Events)
		}()
	}
	wg2.Wait()
	close(firsts)
	for count := range firsts {
		if count != 0 {
			t.Fatalf("empty scheduler block0 events = %d, want 0", count)
		}
	}
	if stats := shared.Stats(); stats.DeliveredBlocks != 1 {
		t.Fatalf("concurrent same-block delivery produced %d blocks, want 1", stats.DeliveredBlocks)
	}
}

func TestExtraRegistrationOrderProducesIdenticalStream(t *testing.T) {
	cfg := impl.TempoConfig{BlockSamples: 250, MaxEventsPerBlock: 3, LoopEnabled: true, LoopStartTick: 0, LoopEndTick: 100}
	segments := []impl.TempoSegment{{StartTick: 0, SamplesPerTick: 10}, {StartTick: 60, SamplesPerTick: 4}}
	events := []impl.TempoEvent{
		{Tick: 90, DurationTicks: 20, Kind: impl.KindNote, Sequence: 1, Label: "cross"},
		{Tick: 40, Kind: impl.KindControl, Sequence: 1, Label: "ctrl"},
		{Tick: 40, Kind: impl.KindNote, Sequence: 2, Label: "note2"},
		{Tick: 40, Kind: impl.KindNote, Sequence: 1, Label: "note1"},
		{Tick: 70, Kind: impl.KindCue, Sequence: 0, Label: "cue"},
		{Tick: 10, Kind: impl.KindNote, Sequence: 9, Label: "early"},
	}
	build := func(segOrder, evOrder []int) *impl.TempoMapScheduler {
		scheduler := extraScheduler(t, cfg)
		for _, idx := range segOrder {
			seg := segments[idx]
			if err := scheduler.AddSegment(seg.StartTick, seg.SamplesPerTick); err != nil {
				t.Fatalf("AddSegment: %v", err)
			}
		}
		for _, idx := range evOrder {
			if err := scheduler.ScheduleEvent(events[idx]); err != nil {
				t.Fatalf("ScheduleEvent(%d): %v", idx, err)
			}
		}
		return scheduler
	}

	base := build([]int{0, 1}, []int{0, 1, 2, 3, 4, 5})
	other := build([]int{1, 0}, []int{5, 4, 3, 2, 1, 0})
	var baseBlocks, otherBlocks []impl.BlockDelivery
	for i := 0; i < 8; i++ {
		b1, err := base.NextBlock()
		if err != nil {
			t.Fatalf("base block %d: %v", i, err)
		}
		b2, err := other.NextBlock()
		if err != nil {
			t.Fatalf("other block %d: %v", i, err)
		}
		baseBlocks = append(baseBlocks, b1)
		otherBlocks = append(otherBlocks, b2)
	}
	if !reflect.DeepEqual(baseBlocks, otherBlocks) {
		t.Fatalf("block streams differ under registration order\nbase=%+v\nother=%+v", baseBlocks, otherBlocks)
	}
	if !reflect.DeepEqual(base.Stats(), other.Stats()) {
		t.Fatalf("stats differ: %+v vs %+v", base.Stats(), other.Stats())
	}
}
