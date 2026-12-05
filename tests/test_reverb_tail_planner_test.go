package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch62-go-game-av-07"
)

func newPlanner(sendMax, tailBlocks, maxTails int) *impl.ReverbTailPlanner {
	return impl.NewReverbTailPlanner(impl.TailConfig{
		SendMax:    sendMax,
		TailBlocks: tailBlocks,
		MaxTails:   maxTails,
	})
}

func mustRegister(t *testing.T, p *impl.ReverbTailPlanner, sourceID string, send int) {
	t.Helper()
	if err := p.RegisterSource(sourceID, send); err != nil {
		t.Fatalf("RegisterSource(%q, %d) failed: %v", sourceID, send, err)
	}
}

func mustStartDry(t *testing.T, p *impl.ReverbTailPlanner, sourceID string, block uint64) {
	t.Helper()
	if err := p.StartDry(sourceID, block); err != nil {
		t.Fatalf("StartDry(%q, %d) failed: %v", sourceID, block, err)
	}
}

func mustStopDry(t *testing.T, p *impl.ReverbTailPlanner, sourceID string, block uint64) {
	t.Helper()
	if err := p.StopDry(sourceID, block); err != nil {
		t.Fatalf("StopDry(%q, %d) failed: %v", sourceID, block, err)
	}
}

func TestRegisterSourceValidation(t *testing.T) {
	p := newPlanner(100, 4, 3)
	if err := p.RegisterSource(" ", 10); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank source error = %v, want ErrInvalidRequest", err)
	}
	if err := p.RegisterSource("s1", -1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative send error = %v, want ErrInvalidRequest", err)
	}
	if err := p.RegisterSource("s1", 101); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("send above ceiling error = %v, want ErrInvalidRequest", err)
	}
	broken := newPlanner(100, 0, 3)
	if err := broken.RegisterSource("s1", 10); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero tail blocks error = %v, want ErrInvalidRequest", err)
	}
	broken = newPlanner(100, 4, 0)
	if err := broken.RegisterSource("s1", 10); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero tail cap error = %v, want ErrInvalidRequest", err)
	}
	if err := p.RegisterSource("s1", 50); err != nil {
		t.Fatalf("valid register failed: %v", err)
	}
	if stats := p.Stats(); stats.Sources != 1 {
		t.Fatalf("sources = %d, want 1", stats.Sources)
	}
}

func TestRegisterSourceDuplicateAndUnknown(t *testing.T) {
	p := newPlanner(100, 4, 3)
	mustRegister(t, p, "s1", 20)
	if err := p.RegisterSource("s1", 30); !errors.Is(err, impl.ErrSourceExists) {
		t.Fatalf("duplicate source error = %v, want ErrSourceExists", err)
	}
	if err := p.SetSend("ghost", 10); !errors.Is(err, impl.ErrSourceNotFound) {
		t.Fatalf("unknown SetSend error = %v, want ErrSourceNotFound", err)
	}
	if err := p.StartDry("ghost", 1); !errors.Is(err, impl.ErrSourceNotFound) {
		t.Fatalf("unknown StartDry error = %v, want ErrSourceNotFound", err)
	}
	if err := p.SetSend("s1", 80); err != nil {
		t.Fatalf("SetSend failed: %v", err)
	}
	mustStartDry(t, p, "s1", 1)
	if got := p.DryBusLevel(); got != 80 {
		t.Fatalf("dry bus level = %d, want 80", got)
	}
}

func TestStartStopDryState(t *testing.T) {
	p := newPlanner(100, 4, 3)
	mustRegister(t, p, "s1", 40)
	mustStartDry(t, p, "s1", 1)
	if err := p.StartDry("s1", 1); !errors.Is(err, impl.ErrAlreadyDry) {
		t.Fatalf("second StartDry error = %v, want ErrAlreadyDry", err)
	}
	mustStopDry(t, p, "s1", 2)
	if err := p.StopDry("s1", 2); !errors.Is(err, impl.ErrNotDry) {
		t.Fatalf("second StopDry error = %v, want ErrNotDry", err)
	}
	remaining, ok := p.TailRemaining("s1")
	if !ok || remaining != 4 {
		t.Fatalf("tail remaining = %d/%v, want 4", remaining, ok)
	}
	if p.ActiveTails() != 1 {
		t.Fatalf("active tails = %d, want 1", p.ActiveTails())
	}
}

func TestStopDryCreatesFullTail(t *testing.T) {
	p := newPlanner(100, 4, 4)
	mustRegister(t, p, "s1", 60)
	mustStartDry(t, p, "s1", 7)
	if got := p.DryBusLevel(); got != 60 {
		t.Fatalf("dry bus level while dry = %d, want 60", got)
	}
	mustStopDry(t, p, "s1", 7)
	if got := p.DryBusLevel(); got != 0 {
		t.Fatalf("dry bus level after stop = %d, want 0", got)
	}
	remaining, ok := p.TailRemaining("s1")
	if !ok || remaining != 4 {
		t.Fatalf("tail remaining = %d/%v, want 4", remaining, ok)
	}
	stats := p.Stats()
	if stats.ActiveTails != 1 || stats.DrySources != 0 || stats.LastBlock != 7 {
		t.Fatalf("stats = %+v, want one tail, no dry source and block 7", stats)
	}
}

func TestAdvanceBlockDecrementsTail(t *testing.T) {
	p := newPlanner(100, 4, 4)
	mustRegister(t, p, "s1", 50)
	mustStartDry(t, p, "s1", 1)
	mustStopDry(t, p, "s1", 1)
	want := []int{3, 2, 1, 0}
	for i, block := range []uint64{2, 3, 4, 5} {
		if err := p.AdvanceBlock(block); err != nil {
			t.Fatalf("AdvanceBlock(%d) failed: %v", block, err)
		}
		remaining, ok := p.TailRemaining("s1")
		if want[i] == 0 {
			if ok {
				t.Fatalf("tail still live after block %d with remaining %d", block, remaining)
			}
			continue
		}
		if !ok || remaining != want[i] {
			t.Fatalf("remaining after block %d = %d/%v, want %d", block, remaining, ok, want[i])
		}
	}
	stats := p.Stats()
	if stats.ActiveTails != 0 || stats.EndedTails != 1 || stats.LastBlock != 5 {
		t.Fatalf("stats = %+v, want ended tails 1 and block 5", stats)
	}
}

func TestAdvanceBlockRejectsOutOfOrder(t *testing.T) {
	p := newPlanner(100, 4, 4)
	mustRegister(t, p, "s1", 50)
	mustStartDry(t, p, "s1", 1)
	mustStopDry(t, p, "s1", 1)
	if err := p.AdvanceBlock(3); !errors.Is(err, impl.ErrBlockOrder) {
		t.Fatalf("skipped block error = %v, want ErrBlockOrder", err)
	}
	remaining, ok := p.TailRemaining("s1")
	if !ok || remaining != 4 {
		t.Fatalf("tail after rejected advance = %d/%v, want 4", remaining, ok)
	}
	if stats := p.Stats(); stats.LastBlock != 1 {
		t.Fatalf("last block after rejected advance = %d, want 1", stats.LastBlock)
	}
	if err := p.AdvanceBlock(2); err != nil {
		t.Fatalf("contiguous advance failed: %v", err)
	}
	if remaining, ok := p.TailRemaining("s1"); !ok || remaining != 3 {
		t.Fatalf("remaining after advance = %d/%v, want 3", remaining, ok)
	}
}

func TestMultipleSourcesIndependentTails(t *testing.T) {
	p := newPlanner(100, 3, 4)
	mustRegister(t, p, "a", 10)
	mustRegister(t, p, "b", 20)
	mustStartDry(t, p, "a", 1)
	mustStartDry(t, p, "b", 1)
	mustStopDry(t, p, "a", 1)
	mustStopDry(t, p, "b", 1)
	if p.ActiveTails() != 2 {
		t.Fatalf("active tails = %d, want 2", p.ActiveTails())
	}
	if err := p.AdvanceBlock(2); err != nil {
		t.Fatalf("AdvanceBlock failed: %v", err)
	}
	for _, id := range []string{"a", "b"} {
		if remaining, ok := p.TailRemaining(id); !ok || remaining != 2 {
			t.Fatalf("tail %s remaining = %d/%v, want 2", id, remaining, ok)
		}
	}
	for _, block := range []uint64{3, 4} {
		if err := p.AdvanceBlock(block); err != nil {
			t.Fatalf("AdvanceBlock(%d) failed: %v", block, err)
		}
	}
	stats := p.Stats()
	if stats.ActiveTails != 0 || stats.EndedTails != 2 {
		t.Fatalf("stats after expiry = %+v, want both tails ended", stats)
	}
}

func TestDryBusLevel(t *testing.T) {
	p := newPlanner(100, 4, 4)
	mustRegister(t, p, "a", 10)
	mustRegister(t, p, "b", 20)
	mustRegister(t, p, "c", 5)
	mustStartDry(t, p, "a", 1)
	mustStartDry(t, p, "b", 1)
	if got := p.DryBusLevel(); got != 30 {
		t.Fatalf("dry bus level = %d, want 30", got)
	}
	mustStartDry(t, p, "c", 1)
	if got := p.DryBusLevel(); got != 35 {
		t.Fatalf("dry bus level with three sources = %d, want 35", got)
	}
	mustStopDry(t, p, "a", 2)
	if got := p.DryBusLevel(); got != 25 {
		t.Fatalf("dry bus level after stop = %d, want 25", got)
	}
	if stats := p.Stats(); stats.DrySources != 2 {
		t.Fatalf("dry sources = %d, want 2", stats.DrySources)
	}
}

func TestTailRemainingUnknownAndInactive(t *testing.T) {
	p := newPlanner(100, 4, 4)
	mustRegister(t, p, "s1", 50)
	mustRegister(t, p, "s2", 50)
	mustStartDry(t, p, "s1", 1)
	mustStopDry(t, p, "s1", 1)
	if remaining, ok := p.TailRemaining("s1"); !ok || remaining != 4 {
		t.Fatalf("live tail = %d/%v, want 4", remaining, ok)
	}
	if remaining, ok := p.TailRemaining("s2"); ok {
		t.Fatalf("inactive source reported tail %d", remaining)
	}
	if remaining, ok := p.TailRemaining("ghost"); ok {
		t.Fatalf("unknown source reported tail %d", remaining)
	}
}

func TestZeroSendDuringTailEndsTail(t *testing.T) {
	p := newPlanner(100, 4, 4)
	mustRegister(t, p, "s1", 50)
	mustStartDry(t, p, "s1", 1)
	mustStopDry(t, p, "s1", 1)
	if remaining, ok := p.TailRemaining("s1"); !ok || remaining != 4 {
		t.Fatalf("tail before send change = %d/%v, want 4", remaining, ok)
	}
	if err := p.SetSend("s1", 0); err != nil {
		t.Fatalf("SetSend zero failed: %v", err)
	}
	if remaining, ok := p.TailRemaining("s1"); ok {
		t.Fatalf("tail still live with remaining %d", remaining)
	}
	if p.ActiveTails() != 0 {
		t.Fatalf("active tails = %d, want 0", p.ActiveTails())
	}
	stats := p.Stats()
	if stats.EndedTails != 1 || stats.DrySources != 0 {
		t.Fatalf("stats = %+v, want one ended tail", stats)
	}
}

func TestStatsAndBlockWaterMark(t *testing.T) {
	p := newPlanner(100, 4, 4)
	mustRegister(t, p, "s1", 30)
	mustStartDry(t, p, "s1", 3)
	mustStopDry(t, p, "s1", 3)
	for _, block := range []uint64{4, 5, 6, 7} {
		if err := p.AdvanceBlock(block); err != nil {
			t.Fatalf("AdvanceBlock(%d) failed: %v", block, err)
		}
	}
	stats := p.Stats()
	if stats.Sources != 1 || stats.DrySources != 0 || stats.ActiveTails != 0 || stats.EndedTails != 1 || stats.LastBlock != 7 {
		t.Fatalf("stats = %+v, want sources 1, ended 1 and block 7", stats)
	}
	if p.ActiveTails() != 0 {
		t.Fatalf("active tails = %d, want 0", p.ActiveTails())
	}
}

func TestSnapshotRestorePlanner(t *testing.T) {
	p := newPlanner(100, 4, 4)
	mustRegister(t, p, "s1", 40)
	mustRegister(t, p, "s2", 20)
	mustStartDry(t, p, "s1", 5)
	mustStopDry(t, p, "s1", 5)
	mustStartDry(t, p, "s2", 5)
	if err := p.AdvanceBlock(6); err != nil {
		t.Fatalf("AdvanceBlock failed: %v", err)
	}
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPlanner(100, 4, 4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if remaining, ok := restored.TailRemaining("s1"); !ok || remaining != 3 {
		t.Fatalf("restored tail = %d/%v, want 3", remaining, ok)
	}
	if got := restored.DryBusLevel(); got != 20 {
		t.Fatalf("restored dry bus level = %d, want 20", got)
	}
	if p.ActiveTails() != 1 || restored.ActiveTails() != 1 {
		t.Fatalf("active tails = %d/%d, want 1", p.ActiveTails(), restored.ActiveTails())
	}
	if err := restored.AdvanceBlock(7); err != nil {
		t.Fatalf("AdvanceBlock after restore failed: %v", err)
	}
	if remaining, ok := restored.TailRemaining("s1"); !ok || remaining != 2 {
		t.Fatalf("restored tail after advance = %d/%v, want 2", remaining, ok)
	}
}

func TestRestoreRejectsMalformed(t *testing.T) {
	p := newPlanner(100, 4, 4)
	mustRegister(t, p, "s1", 40)
	mustStartDry(t, p, "s1", 1)
	mustStopDry(t, p, "s1", 1)
	before := p.Stats()
	if err := p.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := p.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after := p.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	if remaining, ok := p.TailRemaining("s1"); !ok || remaining != 4 {
		t.Fatalf("tail after bad restore = %d/%v, want 4", remaining, ok)
	}
}

func TestConcurrentSetSend(t *testing.T) {
	p := newPlanner(100, 4, 4)
	const sources = 8
	for i := 0; i < sources; i++ {
		mustRegister(t, p, "s"+string(rune('a'+i)), 10)
	}
	var wg sync.WaitGroup
	errs := make(chan error, sources)
	for i := 0; i < sources; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			errs <- p.SetSend("s"+string(rune('a'+n)), (n+1)*10)
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent SetSend error = %v, want nil", err)
		}
	}
	for i := 0; i < sources; i++ {
		mustStartDry(t, p, "s"+string(rune('a'+i)), 1)
	}
	if got := p.DryBusLevel(); got != 360 {
		t.Fatalf("dry bus level = %d, want 360", got)
	}
}

func TestConcurrentAdvanceBlockOnlyOneWins(t *testing.T) {
	p := newPlanner(100, 4, 4)
	mustRegister(t, p, "s1", 50)
	mustStartDry(t, p, "s1", 1)
	mustStopDry(t, p, "s1", 1)
	const workers = 10
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- p.AdvanceBlock(2)
		}()
	}
	wg.Wait()
	close(errs)
	okCount := 0
	for err := range errs {
		switch {
		case err == nil:
			okCount++
		case errors.Is(err, impl.ErrBlockOrder):
		default:
			t.Fatalf("concurrent advance error = %v, want nil or ErrBlockOrder", err)
		}
	}
	if okCount != 1 {
		t.Fatalf("successful advances = %d, want 1", okCount)
	}
	if remaining, ok := p.TailRemaining("s1"); !ok || remaining != 3 {
		t.Fatalf("remaining after concurrent advance = %d/%v, want 3", remaining, ok)
	}
	if stats := p.Stats(); stats.LastBlock != 2 {
		t.Fatalf("last block = %d, want 2", stats.LastBlock)
	}
}
