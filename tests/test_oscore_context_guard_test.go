package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-net-02"
)

func newOscoreGuard(window, maxContexts, budget int) *impl.OscoreContextGuard {
	return impl.NewOscoreContextGuard(impl.OscoreConfig{
		WindowSize:   window,
		MaxContexts:  maxContexts,
		PacketBudget: budget,
	})
}

func mustOscoreEstablish(t *testing.T, g *impl.OscoreContextGuard, contextID string, epoch int) {
	t.Helper()
	if err := g.Establish(contextID, epoch); err != nil {
		t.Fatalf("Establish(%q, %d) failed: %v", contextID, epoch, err)
	}
}

func mustOscoreReceive(t *testing.T, g *impl.OscoreContextGuard, contextID string, epoch int, sequence uint64) impl.ReceiveResult {
	t.Helper()
	result, err := g.Receive(contextID, epoch, sequence)
	if err != nil {
		t.Fatalf("Receive(%q, %d, %d) failed: %v", contextID, epoch, sequence, err)
	}
	return result
}

func mustOscoreSender(t *testing.T, g *impl.OscoreContextGuard, contextID string) uint64 {
	t.Helper()
	sequence, err := g.NextSenderSequence(contextID)
	if err != nil {
		t.Fatalf("NextSenderSequence(%q) failed: %v", contextID, err)
	}
	return sequence
}

func TestEstablishValidatesAndRejectsDuplicates(t *testing.T) {
	g := newOscoreGuard(8, 4, 0)
	if err := g.Establish("", 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank context error = %v, want ErrInvalidRequest", err)
	}
	if err := g.Establish("ctx", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero epoch error = %v, want ErrInvalidRequest", err)
	}
	mustOscoreEstablish(t, g, "ctx", 1)
	if err := g.Establish("ctx", 1); !errors.Is(err, impl.ErrContextExists) {
		t.Fatalf("duplicate context error = %v, want ErrContextExists", err)
	}
	info, ok := g.Lookup("ctx")
	if !ok || !info.Established || info.Epoch != 1 || info.Closed {
		t.Fatalf("Lookup = %+v/%v, want established epoch 1", info, ok)
	}
}

func TestEstablishBudgetCapsContexts(t *testing.T) {
	g := newOscoreGuard(8, 2, 0)
	mustOscoreEstablish(t, g, "a", 1)
	mustOscoreEstablish(t, g, "b", 1)
	if err := g.Establish("c", 1); !errors.Is(err, impl.ErrContextBudget) {
		t.Fatalf("third context error = %v, want ErrContextBudget", err)
	}
	if err := g.Close("b"); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if err := g.Establish("c", 1); err != nil {
		t.Fatalf("establish after close failed: %v", err)
	}
}

func TestNextSenderSequencePerEpoch(t *testing.T) {
	g := newOscoreGuard(8, 2, 0)
	mustOscoreEstablish(t, g, "ctx", 1)
	if got := mustOscoreSender(t, g, "ctx"); got != 1 {
		t.Fatalf("first sender sequence = %d, want 1", got)
	}
	if got := mustOscoreSender(t, g, "ctx"); got != 2 {
		t.Fatalf("second sender sequence = %d, want 2", got)
	}
	if got := mustOscoreSender(t, g, "ctx"); got != 3 {
		t.Fatalf("third sender sequence = %d, want 3", got)
	}
	epoch, err := g.SwitchEpoch("ctx")
	if err != nil || epoch != 2 {
		t.Fatalf("SwitchEpoch = %d/%v, want epoch 2", epoch, err)
	}
	if got := mustOscoreSender(t, g, "ctx"); got != 1 {
		t.Fatalf("new epoch first sender sequence = %d, want 1", got)
	}
	if got := mustOscoreSender(t, g, "ctx"); got != 2 {
		t.Fatalf("new epoch second sender sequence = %d, want 2", got)
	}
	info, ok := g.Lookup("ctx")
	if !ok || info.Epoch != 2 || info.PreviousEpoch != 1 || info.Switches != 1 {
		t.Fatalf("info after switch = %+v/%v, want epoch 2 with previous epoch 1", info, ok)
	}
}

func TestReceiveInOrderAdvancesWindow(t *testing.T) {
	g := newOscoreGuard(8, 2, 0)
	mustOscoreEstablish(t, g, "ctx", 1)
	for _, sequence := range []uint64{1, 3, 2} {
		result := mustOscoreReceive(t, g, "ctx", 1, sequence)
		if !result.Accepted || result.Replay {
			t.Fatalf("receive %d result = %+v, want accepted", sequence, result)
		}
	}
	window, ok := g.Window("ctx")
	if !ok || window.Highest != 3 || window.Count != 3 || window.Bits != 7 {
		t.Fatalf("window = %+v/%v, want highest 3 count 3 bits 7", window, ok)
	}
	if stats := g.Stats(); stats.Accepted != 3 || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want three accepted", stats)
	}
}

func TestReceiveReorderedWithinWindowOnce(t *testing.T) {
	g := newOscoreGuard(8, 2, 0)
	mustOscoreEstablish(t, g, "ctx", 1)
	mustOscoreReceive(t, g, "ctx", 1, 5)
	mustOscoreReceive(t, g, "ctx", 1, 3)
	if _, err := g.Receive("ctx", 1, 3); !errors.Is(err, impl.ErrReplay) {
		t.Fatalf("reordered duplicate error = %v, want ErrReplay", err)
	}
	window, ok := g.Window("ctx")
	if !ok || window.Highest != 5 || window.Count != 2 || window.Bits != 5 {
		t.Fatalf("window = %+v/%v, want highest 5 count 2 bits 5", window, ok)
	}
}

func TestReceiveDuplicateDoesNotAdvanceWindow(t *testing.T) {
	g := newOscoreGuard(8, 2, 0)
	mustOscoreEstablish(t, g, "ctx", 1)
	mustOscoreReceive(t, g, "ctx", 1, 5)
	before, ok := g.Window("ctx")
	if !ok {
		t.Fatal("Window missed the established context")
	}
	if _, err := g.Receive("ctx", 1, 5); !errors.Is(err, impl.ErrReplay) {
		t.Fatalf("duplicate error = %v, want ErrReplay", err)
	}
	after, ok := g.Window("ctx")
	if !ok || after != before {
		t.Fatalf("window after duplicate = %+v/%v, want unchanged %+v", after, ok, before)
	}
	if stats := g.Stats(); stats.Accepted != 1 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want one accepted and one rejected", stats)
	}
}

func TestReceiveRejectsJumpBeyondWindow(t *testing.T) {
	g := newOscoreGuard(4, 2, 0)
	mustOscoreEstablish(t, g, "ctx", 1)
	mustOscoreReceive(t, g, "ctx", 1, 1)
	if _, err := g.Receive("ctx", 1, 6); !errors.Is(err, impl.ErrWindowJump) {
		t.Fatalf("jump error = %v, want ErrWindowJump", err)
	}
	window, ok := g.Window("ctx")
	if !ok || window.Highest != 1 || window.Count != 1 {
		t.Fatalf("window after jump = %+v/%v, want highest 1 count 1", window, ok)
	}
	mustOscoreReceive(t, g, "ctx", 1, 5)
	window, ok = g.Window("ctx")
	if !ok || window.Highest != 5 || window.Count != 2 {
		t.Fatalf("window at exact edge = %+v/%v, want highest 5 count 2", window, ok)
	}
}

func TestReceiveRejectsInvalidSequenceAndUnknownEpoch(t *testing.T) {
	g := newOscoreGuard(8, 2, 0)
	if _, err := g.Receive("missing", 1, 1); !errors.Is(err, impl.ErrNotEstablished) {
		t.Fatalf("unknown context error = %v, want ErrNotEstablished", err)
	}
	mustOscoreEstablish(t, g, "ctx", 1)
	if _, err := g.Receive("ctx", 1, 0); !errors.Is(err, impl.ErrInvalidSequence) {
		t.Fatalf("zero sequence error = %v, want ErrInvalidSequence", err)
	}
	if _, err := g.Receive("ctx", 2, 1); !errors.Is(err, impl.ErrEpochUnknown) {
		t.Fatalf("future epoch error = %v, want ErrEpochUnknown", err)
	}
	if stats := g.Stats(); stats.Accepted != 0 || stats.Rejected != 2 {
		t.Fatalf("stats = %+v, want no accepted packets and two rejections", stats)
	}
}

func TestSwitchEpochFreezesPreviousWindow(t *testing.T) {
	g := newOscoreGuard(4, 2, 0)
	mustOscoreEstablish(t, g, "ctx", 1)
	mustOscoreReceive(t, g, "ctx", 1, 1)
	mustOscoreReceive(t, g, "ctx", 1, 3)
	if _, err := g.SwitchEpoch("ctx"); err != nil {
		t.Fatalf("SwitchEpoch failed: %v", err)
	}
	result := mustOscoreReceive(t, g, "ctx", 1, 2)
	if !result.Accepted || !result.Previous {
		t.Fatalf("old epoch receive = %+v, want accepted previous packet", result)
	}
	if _, err := g.Receive("ctx", 1, 2); !errors.Is(err, impl.ErrEpochRetired) {
		t.Fatalf("old epoch duplicate error = %v, want ErrEpochRetired", err)
	}
	if _, err := g.Receive("ctx", 1, 4); !errors.Is(err, impl.ErrEpochRetired) {
		t.Fatalf("old epoch packet above frozen window error = %v, want ErrEpochRetired", err)
	}
	window, ok := g.Window("ctx")
	if !ok || window.Highest != 0 || window.Count != 0 {
		t.Fatalf("current window after old epoch traffic = %+v/%v, want empty", window, ok)
	}
	if stats := g.Stats(); stats.RetiredAccepted != 1 {
		t.Fatalf("stats = %+v, want one retired epoch acceptance", stats)
	}
}

func TestOldEpochDroppedAfterSecondSwitch(t *testing.T) {
	g := newOscoreGuard(4, 2, 0)
	mustOscoreEstablish(t, g, "ctx", 1)
	mustOscoreReceive(t, g, "ctx", 1, 1)
	mustOscoreReceive(t, g, "ctx", 1, 3)
	if _, err := g.SwitchEpoch("ctx"); err != nil {
		t.Fatalf("first switch failed: %v", err)
	}
	mustOscoreReceive(t, g, "ctx", 1, 2)
	epoch, err := g.SwitchEpoch("ctx")
	if err != nil || epoch != 3 {
		t.Fatalf("second SwitchEpoch = %d/%v, want epoch 3", epoch, err)
	}
	if _, err := g.Receive("ctx", 1, 2); !errors.Is(err, impl.ErrEpochRetired) {
		t.Fatalf("two epochs old packet error = %v, want ErrEpochRetired", err)
	}
	info, ok := g.Lookup("ctx")
	if !ok || info.PreviousEpoch != 2 || info.Epoch != 3 {
		t.Fatalf("info after second switch = %+v/%v, want epoch 3 and previous 2", info, ok)
	}
}

func TestCloseBlocksFurtherUse(t *testing.T) {
	g := newOscoreGuard(8, 2, 0)
	mustOscoreEstablish(t, g, "ctx", 1)
	if err := g.Close("ctx"); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if err := g.Close("ctx"); err != nil {
		t.Fatalf("second Close failed: %v", err)
	}
	if _, err := g.Receive("ctx", 1, 1); !errors.Is(err, impl.ErrContextClosed) {
		t.Fatalf("receive on closed context error = %v, want ErrContextClosed", err)
	}
	if _, err := g.NextSenderSequence("ctx"); !errors.Is(err, impl.ErrContextClosed) {
		t.Fatalf("sender on closed context error = %v, want ErrContextClosed", err)
	}
	info, ok := g.Lookup("ctx")
	if !ok || !info.Closed {
		t.Fatalf("Lookup = %+v/%v, want closed context", info, ok)
	}
}

func TestPacketBudgetCapsAcceptedMessages(t *testing.T) {
	g := newOscoreGuard(8, 2, 2)
	if g.Config().PacketBudget != 2 {
		t.Fatalf("Config = %+v, want packet budget 2", g.Config())
	}
	mustOscoreEstablish(t, g, "ctx", 1)
	mustOscoreReceive(t, g, "ctx", 1, 1)
	mustOscoreReceive(t, g, "ctx", 1, 2)
	if _, err := g.Receive("ctx", 1, 3); !errors.Is(err, impl.ErrPacketBudget) {
		t.Fatalf("over budget error = %v, want ErrPacketBudget", err)
	}
	window, ok := g.Window("ctx")
	if !ok || window.Highest != 2 || window.Count != 2 {
		t.Fatalf("window at budget = %+v/%v, want highest 2 count 2", window, ok)
	}
}

func TestConcurrentReceiveKeepsWindowConsistent(t *testing.T) {
	g := newOscoreGuard(64, 2, 0)
	mustOscoreEstablish(t, g, "ctx", 1)
	const workers = 64
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, err := g.Receive("ctx", 1, uint64(n+1))
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent receive error = %v, want nil", err)
		}
	}
	window, ok := g.Window("ctx")
	if !ok || window.Highest != workers || window.Count != workers {
		t.Fatalf("window after concurrent receive = %+v/%v, want highest and count %d", window, ok, workers)
	}
	if stats := g.Stats(); stats.Accepted != workers || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want %d accepted", stats, workers)
	}
}

func TestSnapshotRestorePreservesWindows(t *testing.T) {
	g := newOscoreGuard(4, 2, 0)
	mustOscoreEstablish(t, g, "ctx", 1)
	mustOscoreReceive(t, g, "ctx", 1, 1)
	mustOscoreReceive(t, g, "ctx", 1, 3)
	if _, err := g.SwitchEpoch("ctx"); err != nil {
		t.Fatalf("SwitchEpoch failed: %v", err)
	}
	mustOscoreReceive(t, g, "ctx", 1, 2)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newOscoreGuard(4, 2, 0)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), g.Config())
	}
	info, ok := restored.Lookup("ctx")
	if !ok || info.Epoch != 2 || info.PreviousEpoch != 1 {
		t.Fatalf("restored info = %+v/%v, want epoch 2 with previous 1", info, ok)
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	if _, err := restored.Receive("ctx", 1, 2); !errors.Is(err, impl.ErrEpochRetired) {
		t.Fatalf("restored old epoch duplicate error = %v, want ErrEpochRetired", err)
	}
	mustOscoreReceive(t, restored, "ctx", 2, 1)
}

func TestRestoreRejectsMalformed(t *testing.T) {
	g := newOscoreGuard(8, 2, 0)
	mustOscoreEstablish(t, g, "ctx", 1)
	mustOscoreReceive(t, g, "ctx", 1, 1)
	before := g.Stats()
	if err := g.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after := g.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	if _, err := g.Receive("ctx", 1, 1); !errors.Is(err, impl.ErrReplay) {
		t.Fatalf("state after bad restore error = %v, want ErrReplay", err)
	}
	if after := g.Stats(); after.Rejected != before.Rejected+1 {
		t.Fatalf("stats after rejected receive = %+v, want one more rejection than %+v", after, before)
	}
}
