package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-sys-08"
)

func newSignalGuard(termLimit, normalLimit int) *impl.SignalDeliveryGuard {
	return impl.NewSignalDeliveryGuard(impl.SignalConfig{
		MaxTermPerTarget:   termLimit,
		MaxNormalPerTarget: normalLimit,
	})
}

func registerSignalTarget(t *testing.T, g *impl.SignalDeliveryGuard, targetID, user, session string) impl.TargetRecord {
	t.Helper()
	record, err := g.RegisterTarget(impl.TargetState{TargetID: targetID, User: user, Session: session})
	if err != nil {
		t.Fatalf("RegisterTarget(%q) failed: %v", targetID, err)
	}
	return record
}

func signalSender(user, session string) impl.ProcCredential {
	return impl.ProcCredential{User: user, Session: session}
}

func TestRegisterTargetValidatesInput(t *testing.T) {
	g := newSignalGuard(4, 4)
	if _, err := g.RegisterTarget(impl.TargetState{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty target error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.RegisterTarget(impl.TargetState{TargetID: "proc-1", User: "app"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank session error = %v, want ErrInvalidRequest", err)
	}
	record := registerSignalTarget(t, g, "proc-1", "app", "sess-1")
	if record.Generation != 1 || record.Exited || record.User != "app" {
		t.Fatalf("record = %+v, want generation 1 for app", record)
	}
	if stats := g.Stats(); stats.Targets != 1 || stats.Exited != 0 {
		t.Fatalf("stats = %+v, want one active target", stats)
	}
}

func TestRegisterTargetAdvancesGeneration(t *testing.T) {
	g := newSignalGuard(4, 4)
	first := registerSignalTarget(t, g, "proc-1", "app", "sess-1")
	if _, err := g.RegisterTarget(impl.TargetState{TargetID: "proc-1", User: "app", Session: "sess-1"}); !errors.Is(err, impl.ErrTargetExists) {
		t.Fatalf("duplicate target error = %v, want ErrTargetExists", err)
	}
	if err := g.MarkExited("proc-1"); err != nil {
		t.Fatalf("MarkExited failed: %v", err)
	}
	if err := g.Reap("proc-1"); err != nil {
		t.Fatalf("Reap failed: %v", err)
	}
	second := registerSignalTarget(t, g, "proc-1", "app", "sess-1")
	if second.Generation != first.Generation+1 {
		t.Fatalf("second generation = %d, want %d", second.Generation, first.Generation+1)
	}
}

func TestReapRequiresExitedTarget(t *testing.T) {
	g := newSignalGuard(4, 4)
	registerSignalTarget(t, g, "proc-1", "app", "sess-1")
	if err := g.Reap("proc-1"); !errors.Is(err, impl.ErrTargetRunning) {
		t.Fatalf("reap running target error = %v, want ErrTargetRunning", err)
	}
	if err := g.Reap("proc-missing"); !errors.Is(err, impl.ErrTargetNotFound) {
		t.Fatalf("reap unknown target error = %v, want ErrTargetNotFound", err)
	}
	if err := g.MarkExited("proc-1"); err != nil {
		t.Fatalf("MarkExited failed: %v", err)
	}
	if err := g.MarkExited("proc-1"); !errors.Is(err, impl.ErrTargetAlreadyExited) {
		t.Fatalf("second MarkExited error = %v, want ErrTargetAlreadyExited", err)
	}
	if err := g.Reap("proc-1"); err != nil {
		t.Fatalf("Reap failed: %v", err)
	}
	if err := g.Reap("proc-1"); !errors.Is(err, impl.ErrTargetNotFound) {
		t.Fatalf("second Reap error = %v, want ErrTargetNotFound", err)
	}
}

func TestReapRemovesTarget(t *testing.T) {
	g := newSignalGuard(4, 4)
	registerSignalTarget(t, g, "proc-1", "app", "sess-1")
	if err := g.MarkExited("proc-1"); err != nil {
		t.Fatalf("MarkExited failed: %v", err)
	}
	if err := g.Reap("proc-1"); err != nil {
		t.Fatalf("Reap failed: %v", err)
	}
	if _, ok := g.Target("proc-1"); ok {
		t.Fatal("reaped target is still visible")
	}
	if stats := g.Stats(); stats.Targets != 0 || stats.Exited != 0 {
		t.Fatalf("stats after reap = %+v, want no targets", stats)
	}
	if _, err := g.Deliver(impl.SignalRequest{
		Sender:     signalSender("app", "sess-1"),
		TargetID:   "proc-1",
		Generation: 1,
		Signal:     "TERM",
	}); !errors.Is(err, impl.ErrTargetNotFound) {
		t.Fatalf("deliver after reap error = %v, want ErrTargetNotFound", err)
	}
}

func TestDeliverValidatesInput(t *testing.T) {
	g := newSignalGuard(4, 4)
	registerSignalTarget(t, g, "proc-1", "app", "sess-1")
	cases := []struct {
		name string
		req  impl.SignalRequest
		want error
	}{
		{"unknown target", impl.SignalRequest{Sender: signalSender("app", "sess-1"), TargetID: "proc-missing", Generation: 1, Signal: "TERM"}, impl.ErrTargetNotFound},
		{"unknown signal", impl.SignalRequest{Sender: signalSender("app", "sess-1"), TargetID: "proc-1", Generation: 1, Signal: "STOP"}, impl.ErrInvalidSignal},
		{"zero generation", impl.SignalRequest{Sender: signalSender("app", "sess-1"), TargetID: "proc-1", Signal: "TERM"}, impl.ErrInvalidRequest},
		{"blank sender", impl.SignalRequest{Sender: impl.ProcCredential{}, TargetID: "proc-1", Generation: 1, Signal: "TERM"}, impl.ErrInvalidRequest},
	}
	for _, tc := range cases {
		if _, err := g.Deliver(tc.req); !errors.Is(err, tc.want) {
			t.Fatalf("%s error = %v, want %v", tc.name, err, tc.want)
		}
	}
	if quota, ok := g.Quota("proc-1"); !ok || quota.TermUsed != 0 || quota.NormalUsed != 0 {
		t.Fatalf("quota after rejected requests = %+v/%v, want untouched", quota, ok)
	}
}

func TestDeliverRejectsStaleGeneration(t *testing.T) {
	g := newSignalGuard(4, 4)
	registerSignalTarget(t, g, "proc-1", "app", "sess-1")
	if _, err := g.Deliver(impl.SignalRequest{
		Sender:     signalSender("app", "sess-1"),
		TargetID:   "proc-1",
		Generation: 2,
		Signal:     "TERM",
	}); !errors.Is(err, impl.ErrGenerationMismatch) {
		t.Fatalf("stale generation error = %v, want ErrGenerationMismatch", err)
	}
	quota, ok := g.Quota("proc-1")
	if !ok || quota.TermUsed != 0 {
		t.Fatalf("quota after stale generation = %+v/%v, want zero usage", quota, ok)
	}
	if stats := g.Stats(); stats.Rejected != 1 || stats.TermDeliveries != 0 {
		t.Fatalf("stats after stale generation = %+v, want one rejection", stats)
	}
}

func TestSameSessionTerminateConsumesQuota(t *testing.T) {
	g := newSignalGuard(1, 1)
	registerSignalTarget(t, g, "proc-1", "app", "sess-1")
	receipt, err := g.Deliver(impl.SignalRequest{
		Sender:     signalSender("app", "sess-1"),
		TargetID:   "proc-1",
		Generation: 1,
		Signal:     "TERM",
	})
	if err != nil {
		t.Fatalf("Deliver failed: %v", err)
	}
	if receipt.TermUsed != 1 || receipt.Generation != 1 || receipt.Sequence != 1 {
		t.Fatalf("receipt = %+v, want first terminate delivery", receipt)
	}
	if _, err := g.Deliver(impl.SignalRequest{
		Sender:     signalSender("app", "sess-1"),
		TargetID:   "proc-1",
		Generation: 1,
		Signal:     "TERM",
	}); !errors.Is(err, impl.ErrQuotaExhausted) {
		t.Fatalf("second terminate error = %v, want ErrQuotaExhausted", err)
	}
	quota, ok := g.Quota("proc-1")
	if !ok || quota.TermUsed != 1 || quota.TermLimit != 1 {
		t.Fatalf("quota = %+v/%v, want one used terminate slot", quota, ok)
	}
	if stats := g.Stats(); stats.TermDeliveries != 1 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want one delivery and one rejection", stats)
	}
}

func TestManagerCrossUserTerminate(t *testing.T) {
	g := newSignalGuard(4, 4)
	registerSignalTarget(t, g, "proc-1", "app", "sess-app")
	manager := signalSender("ops", "sess-ops")
	if err := g.GrantManager(manager); err != nil {
		t.Fatalf("GrantManager failed: %v", err)
	}
	if _, err := g.Deliver(impl.SignalRequest{
		Sender:     manager,
		TargetID:   "proc-1",
		Generation: 1,
		Signal:     "TERM",
	}); err != nil {
		t.Fatalf("manager terminate failed: %v", err)
	}
	if err := g.RevokeManager(manager); err != nil {
		t.Fatalf("RevokeManager failed: %v", err)
	}
	if _, err := g.Deliver(impl.SignalRequest{
		Sender:     manager,
		TargetID:   "proc-1",
		Generation: 1,
		Signal:     "TERM",
	}); !errors.Is(err, impl.ErrNotPermitted) {
		t.Fatalf("revoked manager terminate error = %v, want ErrNotPermitted", err)
	}
	if err := g.RevokeManager(manager); !errors.Is(err, impl.ErrManagerUnknown) {
		t.Fatalf("second revoke error = %v, want ErrManagerUnknown", err)
	}
}

func TestNormalSignalPermissions(t *testing.T) {
	g := newSignalGuard(4, 4)
	registerSignalTarget(t, g, "proc-1", "app", "sess-1")
	if _, err := g.Deliver(impl.SignalRequest{
		Sender:     signalSender("app", "sess-1"),
		TargetID:   "proc-1",
		Generation: 1,
		Signal:     "USR1",
	}); err != nil {
		t.Fatalf("same-session ordinary signal failed: %v", err)
	}
	if _, err := g.Deliver(impl.SignalRequest{
		Sender:     signalSender("bob", "sess-2"),
		TargetID:   "proc-1",
		Generation: 1,
		Signal:     "USR1",
	}); !errors.Is(err, impl.ErrNotPermitted) {
		t.Fatalf("foreign ordinary signal error = %v, want ErrNotPermitted", err)
	}
	manager := signalSender("ops", "sess-ops")
	if err := g.GrantManager(manager); err != nil {
		t.Fatalf("GrantManager failed: %v", err)
	}
	if _, err := g.Deliver(impl.SignalRequest{
		Sender:     manager,
		TargetID:   "proc-1",
		Generation: 1,
		Signal:     "USR1",
	}); err != nil {
		t.Fatalf("manager ordinary signal failed: %v", err)
	}
}

func TestQuotaClassesAreSeparate(t *testing.T) {
	g := newSignalGuard(1, 2)
	registerSignalTarget(t, g, "proc-1", "app", "sess-1")
	sender := signalSender("app", "sess-1")
	for _, signal := range []string{"TERM", "USR1", "USR1"} {
		if _, err := g.Deliver(impl.SignalRequest{Sender: sender, TargetID: "proc-1", Generation: 1, Signal: signal}); err != nil {
			t.Fatalf("Deliver(%s) failed: %v", signal, err)
		}
	}
	if _, err := g.Deliver(impl.SignalRequest{Sender: sender, TargetID: "proc-1", Generation: 1, Signal: "USR1"}); !errors.Is(err, impl.ErrQuotaExhausted) {
		t.Fatalf("third ordinary signal error = %v, want ErrQuotaExhausted", err)
	}
	quota, ok := g.Quota("proc-1")
	if !ok || quota.TermUsed != 1 || quota.NormalUsed != 2 || quota.NormalLimit != 2 {
		t.Fatalf("quota = %+v/%v, want independent class counters", quota, ok)
	}
}

func TestDeniedDeliveryDoesNotConsumeQuota(t *testing.T) {
	g := newSignalGuard(4, 1)
	registerSignalTarget(t, g, "proc-1", "app", "sess-1")
	if _, err := g.Deliver(impl.SignalRequest{
		Sender:     signalSender("bob", "sess-2"),
		TargetID:   "proc-1",
		Generation: 1,
		Signal:     "USR1",
	}); !errors.Is(err, impl.ErrNotPermitted) {
		t.Fatalf("denied delivery error = %v, want ErrNotPermitted", err)
	}
	receipt, err := g.Deliver(impl.SignalRequest{
		Sender:     signalSender("app", "sess-1"),
		TargetID:   "proc-1",
		Generation: 1,
		Signal:     "USR1",
	})
	if err != nil {
		t.Fatalf("allowed delivery failed: %v", err)
	}
	if receipt.NormalUsed != 1 {
		t.Fatalf("receipt normal used = %d, want 1", receipt.NormalUsed)
	}
	quota, ok := g.Quota("proc-1")
	if !ok || quota.NormalUsed != 1 {
		t.Fatalf("quota = %+v/%v, want one ordinary slot", quota, ok)
	}
}

func TestExitedTargetRejectsOrdinarySignal(t *testing.T) {
	g := newSignalGuard(4, 4)
	registerSignalTarget(t, g, "proc-1", "app", "sess-1")
	if err := g.MarkExited("proc-1"); err != nil {
		t.Fatalf("MarkExited failed: %v", err)
	}
	if _, err := g.Deliver(impl.SignalRequest{
		Sender:     signalSender("app", "sess-1"),
		TargetID:   "proc-1",
		Generation: 1,
		Signal:     "USR1",
	}); !errors.Is(err, impl.ErrTargetExited) {
		t.Fatalf("ordinary signal to exited target error = %v, want ErrTargetExited", err)
	}
	if stats := g.Stats(); stats.Exited != 1 {
		t.Fatalf("stats with exited target = %+v, want one exited target", stats)
	}
	if err := g.Reap("proc-1"); err != nil {
		t.Fatalf("Reap failed: %v", err)
	}
	if _, err := g.Deliver(impl.SignalRequest{
		Sender:     signalSender("app", "sess-1"),
		TargetID:   "proc-1",
		Generation: 1,
		Signal:     "TERM",
	}); !errors.Is(err, impl.ErrTargetNotFound) {
		t.Fatalf("terminate after reap error = %v, want ErrTargetNotFound", err)
	}
}

func TestConcurrentDeliverRespectsQuota(t *testing.T) {
	g := newSignalGuard(4, 5)
	registerSignalTarget(t, g, "proc-1", "app", "sess-1")
	const workers = 24
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := g.Deliver(impl.SignalRequest{
				Sender:     signalSender("app", "sess-1"),
				TargetID:   "proc-1",
				Generation: 1,
				Signal:     "USR1",
			})
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	success := 0
	exhausted := 0
	for err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrQuotaExhausted):
			exhausted++
		default:
			t.Fatalf("concurrent delivery error = %v, want nil or ErrQuotaExhausted", err)
		}
	}
	if success != 5 || exhausted != workers-5 {
		t.Fatalf("concurrent results = %d success/%d exhausted, want 5/%d", success, exhausted, workers-5)
	}
	quota, ok := g.Quota("proc-1")
	if !ok || quota.NormalUsed != 5 {
		t.Fatalf("quota after concurrent delivery = %+v/%v, want five used", quota, ok)
	}
	if stats := g.Stats(); stats.NormalDeliveries != 5 {
		t.Fatalf("normal deliveries = %d, want 5", stats.NormalDeliveries)
	}
}

func TestSnapshotRestorePreservesQuotaAndGeneration(t *testing.T) {
	g := newSignalGuard(2, 2)
	registerSignalTarget(t, g, "proc-1", "app", "sess-1")
	sender := signalSender("app", "sess-1")
	if _, err := g.Deliver(impl.SignalRequest{Sender: sender, TargetID: "proc-1", Generation: 1, Signal: "TERM"}); err != nil {
		t.Fatalf("Deliver failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSignalGuard(2, 2)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	quota, ok := restored.Quota("proc-1")
	if !ok || quota.TermUsed != 1 || quota.TermLimit != 2 {
		t.Fatalf("restored quota = %+v/%v, want one used of two", quota, ok)
	}
	if _, err := restored.Deliver(impl.SignalRequest{Sender: sender, TargetID: "proc-1", Generation: 1, Signal: "TERM"}); err != nil {
		t.Fatalf("deliver after restore failed: %v", err)
	}
	if err := restored.MarkExited("proc-1"); err != nil {
		t.Fatalf("MarkExited failed: %v", err)
	}
	if err := restored.Reap("proc-1"); err != nil {
		t.Fatalf("Reap failed: %v", err)
	}
	again := registerSignalTarget(t, restored, "proc-1", "app", "sess-1")
	if again.Generation != 2 {
		t.Fatalf("generation after restore = %d, want 2", again.Generation)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	g := newSignalGuard(4, 4)
	registerSignalTarget(t, g, "proc-1", "app", "sess-1")
	if err := g.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := g.Target("proc-1"); !ok {
		t.Fatal("bad restore removed the target")
	}
}
