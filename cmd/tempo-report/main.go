// Command tempo-report produces the hand-back evidence for the
// batch62-go-game-av-01 TempoMapScheduler contract: the sample conversion
// table around a segment switch, the two slices of a loop-wrap event, and
// the block cursor / overflow counters after a snapshot restore.
package main

import (
	"fmt"
	"os"
	"text/tabwriter"

	impl "gsb/batch62-go-game-av-01"
)

var failures int

func check(ok bool, format string, args ...any) {
	if ok {
		fmt.Printf("  [OK] "+format+"\n", args...)
	} else {
		failures++
		fmt.Printf("  [FAIL] "+format+"\n", args...)
	}
}

func main() {
	reportSampleTable()
	reportWrapSplit()
	reportSnapshotCursorOverflow()

	if failures > 0 {
		fmt.Printf("\nREPORT CHECKS FAILED: %d\n", failures)
		os.Exit(1)
	}
	fmt.Println("\nAll report checks passed.")
}

func reportSampleTable() {
	fmt.Println("==================================================================")
	fmt.Println("1) 段切换附近的样本换算表 (segments: tick 0 @4 samples/tick, tick 100 @8)")
	fmt.Println("==================================================================")
	scheduler, err := impl.NewTempoMapScheduler(impl.TempoConfig{BlockSamples: 100})
	if err != nil {
		panic(err)
	}
	mustAdd(scheduler, 0, 4)
	mustAdd(scheduler, 100, 8)

	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "tick\tgoverning_rate\tSamplePosition(tick)\tnote")
	ticks := []int64{0, 50, 96, 97, 98, 99, 100, 101, 102, 103, 104, 140, 150}
	for _, tick := range ticks {
		seg, err := scheduler.SegmentAt(tick)
		if err != nil {
			panic(err)
		}
		pos, err := scheduler.SamplePosition(tick)
		if err != nil {
			panic(err)
		}
		note := ""
		switch tick {
		case 100:
			note = "switch point: new segment rate applies"
		case 99:
			note = "last tick of old segment"
		case 150:
			note = "50 ticks into new segment"
		}
		fmt.Fprintf(tw, "%d\t%d\t%d\t%s\n", tick, seg.SamplesPerTick, pos, note)
	}
	tw.Flush()

	pos99, _ := scheduler.SamplePosition(99)
	pos100, _ := scheduler.SamplePosition(100)
	pos101, _ := scheduler.SamplePosition(101)
	check(pos100 == 400, "SamplePosition(100)=%d (accumulated boundary, want 400)", pos100)
	check(pos100-pos99 == 4, "step into boundary tick uses old rate: %d (want 4)", pos100-pos99)
	check(pos101-pos100 == 8, "step out of boundary tick uses new rate: %d (want 8)", pos101-pos100)
	check(pos101 > pos100, "positions are strictly monotonic across the switch")
}

func reportWrapSplit() {
	fmt.Println()
	fmt.Println("==================================================================")
	fmt.Println("2) 循环回绕事件的两段投递记录")
	fmt.Println("   cfg: BlockSamples=250, loop tick [0,100], segment 0 @10 -> loop")
	fmt.Println("   length=1000 samples = 4 blocks/round (all full 250)")
	fmt.Println("   event: Label=cross Tick=90 DurationTicks=20 (200 samples) Note seq=1")
	fmt.Println("==================================================================")
	cfg := impl.TempoConfig{BlockSamples: 250, LoopEnabled: true, LoopStartTick: 0, LoopEndTick: 100}
	scheduler, err := impl.NewTempoMapScheduler(cfg)
	if err != nil {
		panic(err)
	}
	mustAdd(scheduler, 0, 10)
	mustEvent(scheduler, impl.TempoEvent{
		Tick: 90, DurationTicks: 20, Kind: impl.KindNote, Sequence: 1, Label: "cross",
	})

	var tail, head *impl.EventDelivery
	tailBlockNum, headBlockNum := -1, -1
	for blockNumber := 0; blockNumber < 5; blockNumber++ {
		block, err := scheduler.NextBlock()
		if err != nil {
			panic(err)
		}
		fmt.Printf("block %d: SampleCount=%d Wrapped=%v events=%d Overflow=%d\n",
			block.Block, block.SampleCount, block.Wrapped, len(block.Events), block.Overflow)
		for order, delivery := range block.Events {
			fmt.Printf("    order=%d label=%q part=%-4s SamplePosition=%d LengthSamples=%d (event tick=%d kind=%d seq=%d)\n",
				order, delivery.Event.Label, delivery.Part, delivery.SamplePosition,
				delivery.LengthSamples, delivery.Event.Tick, delivery.Event.Kind, delivery.Event.Sequence)
			switch delivery.Part {
			case "tail":
				tail = &delivery
				tailBlockNum = block.Block
			case "head":
				head = &delivery
				headBlockNum = block.Block
			}
		}
	}

	fmt.Println()
	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "slice\tdelivered_block\tpart\tstart_sample\tlength_samples")
	if tail != nil {
		fmt.Fprintf(tw, "tail\t%d\ttail\t%d\t%d\n", tailBlockNum, tail.SamplePosition, tail.LengthSamples)
	}
	if head != nil {
		fmt.Fprintf(tw, "head\t%d\thead\t%d\t%d\n", headBlockNum, head.SamplePosition, head.LengthSamples)
	}
	tw.Flush()

	if tail != nil && head != nil {
		check(tail.SamplePosition == 900 && tail.LengthSamples == 100,
			"tail record pos=%d len=%d (want 900/100)", tail.SamplePosition, tail.LengthSamples)
		check(head.SamplePosition == 0 && head.LengthSamples == 100,
			"head record pos=%d len=%d (want 0/100)", head.SamplePosition, head.LengthSamples)
		check(tail.LengthSamples+head.LengthSamples == 200,
			"two-part total=%d equals original 200 samples", tail.LengthSamples+head.LengthSamples)
		check(tailBlockNum == 3 && headBlockNum == 4,
			"tail in block %d (want 3), head in next-round first block %d (want 4)",
			tailBlockNum, headBlockNum)
	} else {
		check(false, "both tail and head slices were delivered")
	}

	reportWrapWithTempoSwitch()
}

// reportWrapWithTempoSwitch shows sample-accurate splitting when a tempo
// switch sits inside the loop and the wrap crosses it.
func reportWrapWithTempoSwitch() {
	fmt.Println()
	fmt.Println("  -- 附: 循环内含速度切换 segments (0@4, 80@8), loop [0,100]")
	fmt.Println("     loop length=480 -> blocks 250 / short 230 per round; event tick90 D20")
	cfg := impl.TempoConfig{BlockSamples: 250, LoopEnabled: true, LoopStartTick: 0, LoopEndTick: 100}
	scheduler, err := impl.NewTempoMapScheduler(cfg)
	if err != nil {
		panic(err)
	}
	mustAdd(scheduler, 0, 4)
	mustAdd(scheduler, 80, 8)
	mustEvent(scheduler, impl.TempoEvent{Tick: 90, DurationTicks: 20, Kind: impl.KindNote, Sequence: 1, Label: "cross-switch"})
	var tail, head *impl.EventDelivery
	for i := 0; i < 3; i++ {
		block, err := scheduler.NextBlock()
		if err != nil {
			panic(err)
		}
		for j := range block.Events {
			switch block.Events[j].Part {
			case "tail":
				tail = &block.Events[j]
			case "head":
				head = &block.Events[j]
			}
		}
	}
	if tail != nil && head != nil {
		fmt.Printf("     tail: pos=%d len=%d | head: pos=%d len=%d | total=%d (original 160)\n",
			tail.SamplePosition, tail.LengthSamples, head.SamplePosition, head.LengthSamples,
			tail.LengthSamples+head.LengthSamples)
		check(tail.LengthSamples+head.LengthSamples == 160,
			"tempo-switch wrap split total=%d matches sample-derived duration 160",
			tail.LengthSamples+head.LengthSamples)
	} else {
		check(false, "tempo-switch wrap produced both slices")
	}
}

func reportSnapshotCursorOverflow() {
	fmt.Println()
	fmt.Println("==================================================================")
	fmt.Println("3) 快照恢复后的块游标与溢出计数")
	fmt.Println("   cfg: BlockSamples=1000 MaxEventsPerBlock=2; segment 0@1")
	fmt.Println("   events a@10 seq1, b@20 seq2, c@30 seq3 (same block, budget 2)")
	fmt.Println("==================================================================")
	cfg := impl.TempoConfig{BlockSamples: 1000, MaxEventsPerBlock: 2}
	scheduler, err := impl.NewTempoMapScheduler(cfg)
	if err != nil {
		panic(err)
	}
	mustAdd(scheduler, 0, 1)
	mustEvent(scheduler, impl.TempoEvent{Tick: 10, Kind: impl.KindNote, Sequence: 1, Label: "a"})
	mustEvent(scheduler, impl.TempoEvent{Tick: 20, Kind: impl.KindNote, Sequence: 2, Label: "b"})
	mustEvent(scheduler, impl.TempoEvent{Tick: 30, Kind: impl.KindNote, Sequence: 3, Label: "c"})

	block0, err := scheduler.NextBlock()
	if err != nil {
		panic(err)
	}
	fmt.Printf("NextBlock -> block %d: kept=%d overflow=%d labels=",
		block0.Block, len(block0.Events), block0.Overflow)
	for i, ev := range block0.Events {
		if i > 0 {
			fmt.Print(",")
		}
		fmt.Print(ev.Event.Label)
	}
	fmt.Println(" (c dropped into Overflow)")
	block1, err := scheduler.NextBlock()
	if err != nil {
		panic(err)
	}
	fmt.Printf("NextBlock -> block %d: events=%d (cursor now at %d)\n", block1.Block, len(block1.Events), 2)

	before := scheduler.Stats()
	fmt.Printf("Stats before snapshot: %+v\n", before)

	data, err := scheduler.Snapshot()
	if err != nil {
		panic(err)
	}
	fmt.Printf("Snapshot payload: %d bytes (magic versioned JSON)\n", len(data))

	restored, err := impl.NewTempoMapScheduler(cfg)
	if err != nil {
		panic(err)
	}
	if err := restored.Restore(data); err != nil {
		panic(err)
	}
	after := restored.Stats()
	fmt.Printf("Stats after restore : %+v\n", after)
	check(after == before, "restored Stats equal pre-snapshot Stats (cursor=%d overflow=%d)",
		after.DeliveredBlocks, after.Overflow)

	cached, err := restored.DeliverBlock(0)
	if err != nil {
		panic(err)
	}
	fmt.Printf("DeliverBlock(0) after restore -> cached block %d: kept=%d overflow=%d labels=",
		cached.Block, len(cached.Events), cached.Overflow)
	for i, ev := range cached.Events {
		if i > 0 {
			fmt.Print(",")
		}
		fmt.Print(ev.Event.Label)
	}
	fmt.Println()
	replayStats := restored.Stats()
	check(replayStats.DeliveredBlocks == 2 && replayStats.Overflow == 1,
		"cached replay does not move cursor/overflow: blocks=%d overflow=%d",
		replayStats.DeliveredBlocks, replayStats.Overflow)

	next, err := restored.NextBlock()
	if err != nil {
		panic(err)
	}
	final := restored.Stats()
	fmt.Printf("NextBlock after restore -> block %d events=%d; Stats=%+v\n",
		next.Block, len(next.Events), final)
	check(next.Block == 2, "cursor continues at snapshot value: next block = %d (want 2)", next.Block)
	check(final.DeliveredBlocks == 3 && final.Overflow == 1,
		"cursor advanced to 3 blocks; overflow stays %d (want 1)", final.Overflow)

	if err := restored.Restore(nil); err == impl.ErrBadSnapshot {
		fmt.Println("Restore(nil) -> ErrBadSnapshot (state unchanged)")
	} else {
		check(false, "Restore(nil) error = %v, want ErrBadSnapshot", err)
	}
	fmt.Printf("Stats after rejected restore: %+v\n", restored.Stats())
}

func mustAdd(scheduler *impl.TempoMapScheduler, start, rate int64) {
	if err := scheduler.AddSegment(start, rate); err != nil {
		panic(err)
	}
}

func mustEvent(scheduler *impl.TempoMapScheduler, ev impl.TempoEvent) {
	if err := scheduler.ScheduleEvent(ev); err != nil {
		panic(err)
	}
}
