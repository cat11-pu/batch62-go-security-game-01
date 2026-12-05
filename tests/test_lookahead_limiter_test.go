package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch62-go-game-av-02"
)

func limiterConfig() impl.LimiterConfig {
	return impl.LimiterConfig{BlockSamples: 4, LookaheadBlocks: 1, Ceiling: 1000, FloorGain: 100, ReleaseStep: 100}
}

func newLimiter(t *testing.T, cfg impl.LimiterConfig) *impl.LookaheadLimiter {
	t.Helper()
	limiter, err := impl.NewLookaheadLimiter(cfg)
	if err != nil {
		t.Fatalf("NewLookaheadLimiter() failed: %v", err)
	}
	return limiter
}

func limiterBlock(values ...int) []int {
	return values
}

func TestLookaheadLimiterValidatesConfig(t *testing.T) {
	bad := []impl.LimiterConfig{
		{BlockSamples: 0, LookaheadBlocks: 1, Ceiling: 1000, FloorGain: 100, ReleaseStep: 100},
		{BlockSamples: 4, LookaheadBlocks: 0, Ceiling: 1000, FloorGain: 100, ReleaseStep: 100},
		{BlockSamples: 4, LookaheadBlocks: 1, Ceiling: 0, FloorGain: 100, ReleaseStep: 100},
		{BlockSamples: 4, LookaheadBlocks: 1, Ceiling: 1000, FloorGain: -1, ReleaseStep: 100},
		{BlockSamples: 4, LookaheadBlocks: 1, Ceiling: 1000, FloorGain: 1001, ReleaseStep: 100},
		{BlockSamples: 4, LookaheadBlocks: 1, Ceiling: 1000, FloorGain: 100, ReleaseStep: 0},
		{BlockSamples: 4, LookaheadBlocks: 1, Ceiling: 1000, FloorGain: 100, ReleaseStep: 1001},
	}
	for _, cfg := range bad {
		if _, err := impl.NewLookaheadLimiter(cfg); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("config %+v error = %v, want ErrInvalidRequest", cfg, err)
		}
	}
	limiter := newLimiter(t, limiterConfig())
	if got := limiter.Config(); got != limiterConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, limiterConfig())
	}
}

func TestProcessBlockRejectsWrongInput(t *testing.T) {
	limiter := newLimiter(t, limiterConfig())
	if _, err := limiter.ProcessBlock(limiterBlock(1, 2, 3)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("short block error = %v, want ErrInvalidRequest", err)
	}
	if _, err := limiter.ProcessBlock(limiterBlock(1, -2, 3, 4)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative sample error = %v, want ErrInvalidRequest", err)
	}
	if got := limiter.BlockCount(); got != 0 {
		t.Fatalf("BlockCount() = %d, want 0 after rejected input", got)
	}
	if _, err := limiter.ProcessBlock(limiterBlock(1, 2, 3, 4)); err != nil {
		t.Fatalf("valid block failed: %v", err)
	}
	if got := limiter.BlockCount(); got != 1 {
		t.Fatalf("BlockCount() = %d, want 1", got)
	}
}

func TestFirstBlockEntersDelayWithoutOutput(t *testing.T) {
	cfg := limiterConfig()
	cfg.LookaheadBlocks = 2
	limiter := newLimiter(t, cfg)
	result, err := limiter.ProcessBlock(limiterBlock(4000, 0, 0, 0))
	if err != nil {
		t.Fatalf("ProcessBlock() failed: %v", err)
	}
	if result.Ready || result.Block != 0 || len(result.Output) != 0 {
		t.Fatalf("first result = %+v, want block 0 without output", result)
	}
	if result.Peak != 4000 || result.AppliedGain != 250 {
		t.Fatalf("first result peak/gain = %d/%d, want 4000/250", result.Peak, result.AppliedGain)
	}
	if got := limiter.PendingDelay(); got != 1 {
		t.Fatalf("PendingDelay() = %d, want 1", got)
	}
}

func TestAttackAppliesTargetGainImmediately(t *testing.T) {
	limiter := newLimiter(t, limiterConfig())
	if _, err := limiter.ProcessBlock(limiterBlock(4000, 1000, 0, 0)); err != nil {
		t.Fatalf("ProcessBlock() failed: %v", err)
	}
	if got := limiter.Gain(); got != 250 {
		t.Fatalf("Gain() = %d, want the target 250", got)
	}
	if got := limiter.BlockCount(); got != 1 {
		t.Fatalf("BlockCount() = %d, want 1", got)
	}
}

func TestLookaheadEmitsDelayedBlockScaledToCeiling(t *testing.T) {
	limiter := newLimiter(t, limiterConfig())
	if _, err := limiter.ProcessBlock(limiterBlock(4000, 1000, 0, 0)); err != nil {
		t.Fatalf("first ProcessBlock() failed: %v", err)
	}
	result, err := limiter.ProcessBlock(limiterBlock(100, 100, 100, 100))
	if err != nil {
		t.Fatalf("second ProcessBlock() failed: %v", err)
	}
	if !result.Ready || result.Block != 0 {
		t.Fatalf("second result = %+v, want the delayed block 0", result)
	}
	want := []int{1000, 250, 0, 0}
	if !reflect.DeepEqual(result.Output, want) {
		t.Fatalf("delayed output = %v, want %v", result.Output, want)
	}
	if result.Peak != 4000 || result.AppliedGain != 250 {
		t.Fatalf("delayed peak/gain = %d/%d, want 4000/250", result.Peak, result.AppliedGain)
	}
}

func TestOutputNeverExceedsCeiling(t *testing.T) {
	limiter := newLimiter(t, limiterConfig())
	inputs := [][]int{
		limiterBlock(4000, 8000, 2000, 9000),
		limiterBlock(3000, 2500, 2100, 1500),
		limiterBlock(1200, 1300, 1400, 1500),
		limiterBlock(500, 400, 300, 200),
	}
	for i, input := range inputs {
		result, err := limiter.ProcessBlock(input)
		if err != nil {
			t.Fatalf("block %d failed: %v", i, err)
		}
		for _, sample := range result.Output {
			if sample < 0 || sample > limiter.Config().Ceiling {
				t.Fatalf("block %d output sample %d outside ceiling %d", i, sample, limiter.Config().Ceiling)
			}
		}
	}
}

func TestFixedDelayLengthHoldsBlocks(t *testing.T) {
	cfg := limiterConfig()
	cfg.LookaheadBlocks = 2
	limiter := newLimiter(t, cfg)
	blocks := [][]int{
		limiterBlock(4000, 0, 0, 0),
		limiterBlock(4000, 0, 0, 0),
		limiterBlock(4000, 0, 0, 0),
		limiterBlock(4000, 0, 0, 0),
	}
	for i, input := range blocks {
		result, err := limiter.ProcessBlock(input)
		if err != nil {
			t.Fatalf("block %d failed: %v", i, err)
		}
		switch i {
		case 0, 1:
			if result.Ready {
				t.Fatalf("block %d ready before the delay filled: %+v", i, result)
			}
		case 2:
			if !result.Ready || result.Block != 0 {
				t.Fatalf("block 2 = %+v, want delayed block 0", result)
			}
		case 3:
			if !result.Ready || result.Block != 1 {
				t.Fatalf("block 3 = %+v, want delayed block 1", result)
			}
		}
	}
	if got := limiter.PendingDelay(); got != 2 {
		t.Fatalf("PendingDelay() = %d, want 2", got)
	}
}

func TestFlushDrainsDelayInBlockOrder(t *testing.T) {
	cfg := limiterConfig()
	cfg.LookaheadBlocks = 2
	limiter := newLimiter(t, cfg)
	for i := 0; i < 3; i++ {
		if _, err := limiter.ProcessBlock(limiterBlock(4000-i*1000, 0, 0, 0)); err != nil {
			t.Fatalf("block %d failed: %v", i, err)
		}
	}
	if got := limiter.PendingDelay(); got != 2 {
		t.Fatalf("PendingDelay() = %d, want 2", got)
	}
	drained := limiter.Flush()
	if len(drained) != 2 || drained[0].Block != 1 || drained[1].Block != 2 {
		t.Fatalf("Flush() = %+v, want blocks 1 and 2", drained)
	}
	for _, block := range drained {
		if !block.Ready {
			t.Fatalf("flushed block = %+v, want Ready true", block)
		}
	}
	if got := limiter.PendingDelay(); got != 0 {
		t.Fatalf("PendingDelay() after Flush = %d, want 0", got)
	}
	if got := limiter.Flush(); len(got) != 0 {
		t.Fatalf("second Flush() = %+v, want empty", got)
	}
	if got := limiter.BlockCount(); got != 3 {
		t.Fatalf("BlockCount() = %d, want 3", got)
	}
}

func TestReleaseStepsBackTowardsUnity(t *testing.T) {
	limiter := newLimiter(t, limiterConfig())
	if _, err := limiter.ProcessBlock(limiterBlock(4000, 0, 0, 0)); err != nil {
		t.Fatalf("first block failed: %v", err)
	}
	if got := limiter.Gain(); got != 250 {
		t.Fatalf("Gain() after attack = %d, want 250", got)
	}
	if _, err := limiter.ProcessBlock(limiterBlock(500, 0, 0, 0)); err != nil {
		t.Fatalf("second block failed: %v", err)
	}
	if got := limiter.Gain(); got != 350 {
		t.Fatalf("Gain() after release = %d, want 350", got)
	}
	if _, err := limiter.ProcessBlock(limiterBlock(400, 0, 0, 0)); err != nil {
		t.Fatalf("third block failed: %v", err)
	}
	if got := limiter.Gain(); got != 450 {
		t.Fatalf("Gain() after second release = %d, want 450", got)
	}
	if got := limiter.Stats().Releases; got != 2 {
		t.Fatalf("Stats().Releases = %d, want 2", got)
	}
}

func TestStatsTrackLimitedBlocksAndDeepestGain(t *testing.T) {
	limiter := newLimiter(t, limiterConfig())
	for i := 0; i < 3; i++ {
		if _, err := limiter.ProcessBlock(limiterBlock(4000, 1000, 0, 0)); err != nil {
			t.Fatalf("block %d failed: %v", i, err)
		}
	}
	stats := limiter.Stats()
	if stats.Blocks != 3 || stats.Limited != 3 {
		t.Fatalf("stats = %+v, want three processed and limited blocks", stats)
	}
	if stats.DeepestGain != 250 {
		t.Fatalf("DeepestGain = %d, want 250", stats.DeepestGain)
	}
}

func TestSnapshotRestoreMidDelay(t *testing.T) {
	cfg := limiterConfig()
	cfg.LookaheadBlocks = 2
	limiter := newLimiter(t, cfg)
	if _, err := limiter.ProcessBlock(limiterBlock(4000, 0, 0, 0)); err != nil {
		t.Fatalf("block 0 failed: %v", err)
	}
	if _, err := limiter.ProcessBlock(limiterBlock(2000, 0, 0, 0)); err != nil {
		t.Fatalf("block 1 failed: %v", err)
	}
	data, err := limiter.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	restored := newLimiter(t, cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() failed: %v", err)
	}
	if restored.Gain() != limiter.Gain() || restored.PendingDelay() != limiter.PendingDelay() || restored.BlockCount() != limiter.BlockCount() {
		t.Fatalf("restored state = gain %d pending %d blocks %d, want %d/%d/%d", restored.Gain(), restored.PendingDelay(), restored.BlockCount(), limiter.Gain(), limiter.PendingDelay(), limiter.BlockCount())
	}
	if restored.Stats() != limiter.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), limiter.Stats())
	}
	originalResult, err := limiter.ProcessBlock(limiterBlock(1000, 0, 0, 0))
	if err != nil {
		t.Fatalf("original next block failed: %v", err)
	}
	restoredResult, err := restored.ProcessBlock(limiterBlock(1000, 0, 0, 0))
	if err != nil {
		t.Fatalf("restored next block failed: %v", err)
	}
	if originalResult.Block != restoredResult.Block || !reflect.DeepEqual(originalResult.Output, restoredResult.Output) {
		t.Fatalf("restored output = %+v, want %+v", restoredResult, originalResult)
	}
}

func TestRestoreRejectsMalformedSnapshotAndKeepsState(t *testing.T) {
	limiter := newLimiter(t, limiterConfig())
	if _, err := limiter.ProcessBlock(limiterBlock(4000, 0, 0, 0)); err != nil {
		t.Fatalf("ProcessBlock() failed: %v", err)
	}
	if err := limiter.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := limiter.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if got := limiter.Gain(); got != 250 {
		t.Fatalf("Gain() after bad restore = %d, want 250", got)
	}
	if got := limiter.PendingDelay(); got != 1 {
		t.Fatalf("PendingDelay() after bad restore = %d, want 1", got)
	}
	if got := limiter.BlockCount(); got != 1 {
		t.Fatalf("BlockCount() after bad restore = %d, want 1", got)
	}
}

func TestResetClearsEnvelopeAndDelay(t *testing.T) {
	cfg := limiterConfig()
	cfg.LookaheadBlocks = 2
	limiter := newLimiter(t, cfg)
	for i := 0; i < 2; i++ {
		if _, err := limiter.ProcessBlock(limiterBlock(4000, 0, 0, 0)); err != nil {
			t.Fatalf("block %d failed: %v", i, err)
		}
	}
	limiter.Reset()
	if got := limiter.Gain(); got != 1000 {
		t.Fatalf("Gain() after Reset = %d, want 1000", got)
	}
	if got := limiter.PendingDelay(); got != 0 {
		t.Fatalf("PendingDelay() after Reset = %d, want 0", got)
	}
	if got := limiter.BlockCount(); got != 0 {
		t.Fatalf("BlockCount() after Reset = %d, want 0", got)
	}
	if got := limiter.Stats(); got.Blocks != 0 || got.Limited != 0 {
		t.Fatalf("Stats() after Reset = %+v, want zeroed counters", got)
	}
	if got := limiter.Config(); got != cfg {
		t.Fatalf("Config() after Reset = %+v, want %+v", got, cfg)
	}
	result, err := limiter.ProcessBlock(limiterBlock(500, 500, 500, 500))
	if err != nil || result.Ready || result.Block != 0 {
		t.Fatalf("first block after Reset = %+v/%v, want delayed block 0", result, err)
	}
}

func TestDeterministicOutputForSameInput(t *testing.T) {
	cfg := limiterConfig()
	cfg.LookaheadBlocks = 2
	first := newLimiter(t, cfg)
	second := newLimiter(t, cfg)
	inputs := [][]int{
		limiterBlock(4000, 0, 0, 0),
		limiterBlock(2000, 3000, 0, 0),
		limiterBlock(900, 800, 700, 600),
		limiterBlock(5000, 100, 200, 300),
		limiterBlock(100, 200, 300, 400),
	}
	for i, input := range inputs {
		left, err := first.ProcessBlock(input)
		if err != nil {
			t.Fatalf("first limiter block %d failed: %v", i, err)
		}
		right, err := second.ProcessBlock(input)
		if err != nil {
			t.Fatalf("second limiter block %d failed: %v", i, err)
		}
		if left.Ready != right.Ready || left.Block != right.Block || left.AppliedGain != right.AppliedGain || !reflect.DeepEqual(left.Output, right.Output) {
			t.Fatalf("block %d diverged: %+v vs %+v", i, left, right)
		}
	}
	if first.Gain() != second.Gain() || first.PendingDelay() != second.PendingDelay() {
		t.Fatalf("envelopes diverged: gain %d/%d pending %d/%d", first.Gain(), second.Gain(), first.PendingDelay(), second.PendingDelay())
	}
}

func TestBlockOrderFromDelayAndFlush(t *testing.T) {
	cfg := limiterConfig()
	cfg.LookaheadBlocks = 2
	limiter := newLimiter(t, cfg)
	var emitted []int
	for i := 0; i < 4; i++ {
		result, err := limiter.ProcessBlock(limiterBlock(4000, 0, 0, 0))
		if err != nil {
			t.Fatalf("block %d failed: %v", i, err)
		}
		if result.Ready {
			emitted = append(emitted, result.Block)
		}
	}
	for _, block := range limiter.Flush() {
		emitted = append(emitted, block.Block)
	}
	want := []int{0, 1, 2, 3}
	if !reflect.DeepEqual(emitted, want) {
		t.Fatalf("emitted blocks = %v, want %v", emitted, want)
	}
}
