package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-sys-11"
)

func newTtyGuard(maxBytes, maxRequests int, windowTicks int64) *impl.TtyInjectGuard {
	return impl.NewTtyInjectGuard(impl.TtyConfig{
		MaxBytesPerWindow:    maxBytes,
		MaxRequestsPerWindow: maxRequests,
		WindowTicks:          windowTicks,
	})
}

func defaultTerminal() impl.TerminalInfo {
	return impl.TerminalInfo{
		TerminalID:     "tty-1",
		Owner:          "alice",
		SessionID:      "sess-1",
		ForegroundPgrp: "pg-1",
	}
}

func defaultProcess() impl.ProcessInfo {
	return impl.ProcessInfo{
		ProcessID:         "proc-1",
		User:              "alice",
		SessionID:         "sess-1",
		Pgrp:              "pg-1",
		HasControllingTTY: true,
	}
}

func registerTerminal(t *testing.T, g *impl.TtyInjectGuard, info impl.TerminalInfo) {
	t.Helper()
	if err := g.RegisterTerminal(info); err != nil {
		t.Fatalf("RegisterTerminal(%q) failed: %v", info.TerminalID, err)
	}
}

func injectData(t *testing.T, g *impl.TtyInjectGuard, terminalID string, process impl.ProcessInfo, data []byte) impl.InjectReceipt {
	t.Helper()
	receipt, err := g.Inject(impl.InjectRequest{TerminalID: terminalID, Process: process, Data: data})
	if err != nil {
		t.Fatalf("Inject(%q) failed: %v", terminalID, err)
	}
	return receipt
}

func TestRegisterTerminalValidatesAndRejectsDuplicates(t *testing.T) {
	g := newTtyGuard(8, 8, 5)
	cases := []impl.TerminalInfo{
		{Owner: "alice", SessionID: "sess-1", ForegroundPgrp: "pg-1"},
		{TerminalID: "tty-1", SessionID: "sess-1", ForegroundPgrp: "pg-1"},
		{TerminalID: "tty-1", Owner: "alice", ForegroundPgrp: "pg-1"},
		{TerminalID: "tty-1", Owner: "alice", SessionID: "sess-1"},
	}
	for _, info := range cases {
		if err := g.RegisterTerminal(info); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("invalid terminal %+v error = %v, want ErrInvalidRequest", info, err)
		}
	}
	registerTerminal(t, g, defaultTerminal())
	if err := g.RegisterTerminal(defaultTerminal()); !errors.Is(err, impl.ErrTerminalExists) {
		t.Fatalf("duplicate terminal error = %v, want ErrTerminalExists", err)
	}
	if stats := g.Stats(); stats.Terminals != 1 {
		t.Fatalf("terminal count = %d, want 1", stats.Terminals)
	}
}

func TestTerminalMutationsRequireOpenTerminal(t *testing.T) {
	g := newTtyGuard(8, 8, 5)
	if err := g.SetForeground("tty-missing", "pg-1"); !errors.Is(err, impl.ErrTerminalUnknown) {
		t.Fatalf("unknown foreground error = %v, want ErrTerminalUnknown", err)
	}
	registerTerminal(t, g, defaultTerminal())
	if err := g.SetForeground("tty-1", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank foreground group error = %v, want ErrInvalidRequest", err)
	}
	if err := g.ChangeOwner("tty-missing", "bob", "sess-2"); !errors.Is(err, impl.ErrTerminalUnknown) {
		t.Fatalf("unknown owner change error = %v, want ErrTerminalUnknown", err)
	}
	if err := g.ChangeOwner("tty-1", "", "sess-1"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank owner error = %v, want ErrInvalidRequest", err)
	}
	if err := g.CloseTerminal("tty-1"); err != nil {
		t.Fatalf("CloseTerminal failed: %v", err)
	}
	if err := g.SetForeground("tty-1", "pg-2"); !errors.Is(err, impl.ErrTerminalClosed) {
		t.Fatalf("closed foreground error = %v, want ErrTerminalClosed", err)
	}
	if err := g.ChangeOwner("tty-1", "bob", "sess-2"); !errors.Is(err, impl.ErrTerminalClosed) {
		t.Fatalf("closed owner change error = %v, want ErrTerminalClosed", err)
	}
	if err := g.CloseTerminal("tty-1"); !errors.Is(err, impl.ErrTerminalClosed) {
		t.Fatalf("second close error = %v, want ErrTerminalClosed", err)
	}
}

func TestClosedTerminalRejectsInjection(t *testing.T) {
	g := newTtyGuard(8, 8, 5)
	registerTerminal(t, g, defaultTerminal())
	if err := g.CloseTerminal("tty-1"); err != nil {
		t.Fatalf("CloseTerminal failed: %v", err)
	}
	if _, err := g.Inject(impl.InjectRequest{TerminalID: "tty-1", Process: defaultProcess(), Data: []byte("x")}); !errors.Is(err, impl.ErrTerminalClosed) {
		t.Fatalf("closed terminal injection error = %v, want ErrTerminalClosed", err)
	}
	if stats := g.Stats(); stats.Rejected != 1 {
		t.Fatalf("rejected count = %d, want 1", stats.Rejected)
	}
}

func TestInjectValidatesRequest(t *testing.T) {
	g := newTtyGuard(8, 8, 5)
	if _, err := g.Inject(impl.InjectRequest{TerminalID: "tty-missing", Process: defaultProcess(), Data: []byte("x")}); !errors.Is(err, impl.ErrTerminalUnknown) {
		t.Fatalf("unknown terminal injection error = %v, want ErrTerminalUnknown", err)
	}
	registerTerminal(t, g, defaultTerminal())
	process := defaultProcess()
	process.ProcessID = ""
	if _, err := g.Inject(impl.InjectRequest{TerminalID: "tty-1", Process: process, Data: []byte("x")}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank process id error = %v, want ErrInvalidRequest", err)
	}
	process = defaultProcess()
	process.SessionID = ""
	if _, err := g.Inject(impl.InjectRequest{TerminalID: "tty-1", Process: process, Data: []byte("x")}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank process session error = %v, want ErrInvalidRequest", err)
	}
}

func TestInjectRequiresControllingTTY(t *testing.T) {
	g := newTtyGuard(8, 8, 5)
	registerTerminal(t, g, defaultTerminal())
	process := defaultProcess()
	process.HasControllingTTY = false
	if _, err := g.Inject(impl.InjectRequest{TerminalID: "tty-1", Process: process, Data: []byte("x")}); !errors.Is(err, impl.ErrNoControllingTTY) {
		t.Fatalf("no controlling terminal error = %v, want ErrNoControllingTTY", err)
	}
	input, err := g.Input("tty-1")
	if err != nil || len(input) != 0 {
		t.Fatalf("input after rejected injection = %q/%v, want empty", input, err)
	}
}

func TestInjectRequiresMatchingSession(t *testing.T) {
	g := newTtyGuard(8, 8, 5)
	registerTerminal(t, g, defaultTerminal())
	process := defaultProcess()
	process.SessionID = "sess-other"
	if _, err := g.Inject(impl.InjectRequest{TerminalID: "tty-1", Process: process, Data: []byte("x")}); !errors.Is(err, impl.ErrSessionMismatch) {
		t.Fatalf("session mismatch error = %v, want ErrSessionMismatch", err)
	}
	if input, err := g.Input("tty-1"); err != nil || len(input) != 0 {
		t.Fatalf("input after session mismatch = %q/%v, want empty", input, err)
	}
}

func TestInjectRequiresTerminalOwner(t *testing.T) {
	g := newTtyGuard(8, 8, 5)
	registerTerminal(t, g, defaultTerminal())
	process := defaultProcess()
	process.User = "bob"
	if _, err := g.Inject(impl.InjectRequest{TerminalID: "tty-1", Process: process, Data: []byte("x")}); !errors.Is(err, impl.ErrNotOwner) {
		t.Fatalf("foreign user injection error = %v, want ErrNotOwner", err)
	}
	if input, err := g.Input("tty-1"); err != nil || len(input) != 0 {
		t.Fatalf("input after owner mismatch = %q/%v, want empty", input, err)
	}
}

func TestInjectRequiresForegroundProcessGroup(t *testing.T) {
	g := newTtyGuard(8, 8, 5)
	registerTerminal(t, g, defaultTerminal())
	process := defaultProcess()
	process.Pgrp = "pg-2"
	if _, err := g.Inject(impl.InjectRequest{TerminalID: "tty-1", Process: process, Data: []byte("x")}); !errors.Is(err, impl.ErrNotForeground) {
		t.Fatalf("background injection error = %v, want ErrNotForeground", err)
	}
	if input, err := g.Input("tty-1"); err != nil || len(input) != 0 {
		t.Fatalf("input after background injection = %q/%v, want empty", input, err)
	}
	if err := g.SetForeground("tty-1", "pg-2"); err != nil {
		t.Fatalf("SetForeground failed: %v", err)
	}
	receipt := injectData(t, g, "tty-1", process, []byte("abc"))
	if receipt.Bytes != 3 || receipt.Window != 0 {
		t.Fatalf("receipt = %+v, want three bytes in window 0", receipt)
	}
	input, err := g.Input("tty-1")
	if err != nil || string(input) != "abc" {
		t.Fatalf("input = %q/%v, want abc", input, err)
	}
}

func TestInjectByteBudget(t *testing.T) {
	g := newTtyGuard(5, 0, 5)
	registerTerminal(t, g, defaultTerminal())
	injectData(t, g, "tty-1", defaultProcess(), []byte("abcd"))
	if _, err := g.Inject(impl.InjectRequest{TerminalID: "tty-1", Process: defaultProcess(), Data: []byte("efg")}); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("over-budget injection error = %v, want ErrBudgetExhausted", err)
	}
	input, err := g.Input("tty-1")
	if err != nil || string(input) != "abcd" {
		t.Fatalf("input after budget rejection = %q/%v, want abcd with no partial write", input, err)
	}
	if stats := g.Stats(); stats.Bytes != 4 || stats.Injections != 1 {
		t.Fatalf("stats = %+v, want one four-byte injection", stats)
	}
}

func TestInjectRequestBudget(t *testing.T) {
	g := newTtyGuard(0, 2, 5)
	registerTerminal(t, g, defaultTerminal())
	injectData(t, g, "tty-1", defaultProcess(), []byte("a"))
	injectData(t, g, "tty-1", defaultProcess(), []byte("b"))
	if _, err := g.Inject(impl.InjectRequest{TerminalID: "tty-1", Process: defaultProcess(), Data: []byte("c")}); !errors.Is(err, impl.ErrRequestBudget) {
		t.Fatalf("request budget error = %v, want ErrRequestBudget", err)
	}
	input, err := g.Input("tty-1")
	if err != nil || string(input) != "ab" {
		t.Fatalf("input after request budget = %q/%v, want ab", input, err)
	}
}

func TestRejectedInjectionDoesNotConsumeBudget(t *testing.T) {
	g := newTtyGuard(1, 0, 5)
	registerTerminal(t, g, defaultTerminal())
	process := defaultProcess()
	process.Pgrp = "pg-2"
	if _, err := g.Inject(impl.InjectRequest{TerminalID: "tty-1", Process: process, Data: []byte("x")}); !errors.Is(err, impl.ErrNotForeground) {
		t.Fatalf("foreground rejection error = %v, want ErrNotForeground", err)
	}
	if err := g.SetForeground("tty-1", "pg-2"); err != nil {
		t.Fatalf("SetForeground failed: %v", err)
	}
	receipt := injectData(t, g, "tty-1", process, []byte("y"))
	if receipt.Remaining != 0 {
		t.Fatalf("remaining after allowed injection = %d, want 0", receipt.Remaining)
	}
	if _, err := g.Inject(impl.InjectRequest{TerminalID: "tty-1", Process: process, Data: []byte("z")}); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("budget after allowed injection error = %v, want ErrBudgetExhausted", err)
	}
}

func TestWindowAdvanceResetsBudgets(t *testing.T) {
	g := newTtyGuard(2, 0, 5)
	registerTerminal(t, g, defaultTerminal())
	g.SetTick(0)
	injectData(t, g, "tty-1", defaultProcess(), []byte("ab"))
	g.SetTick(4)
	if _, err := g.Inject(impl.InjectRequest{TerminalID: "tty-1", Process: defaultProcess(), Data: []byte("c")}); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("same-window injection error = %v, want ErrBudgetExhausted", err)
	}
	g.SetTick(5)
	receipt := injectData(t, g, "tty-1", defaultProcess(), []byte("cd"))
	if receipt.Window != 1 || receipt.Bytes != 2 {
		t.Fatalf("new-window receipt = %+v, want two bytes in window 1", receipt)
	}
	input, err := g.Input("tty-1")
	if err != nil || string(input) != "abcd" {
		t.Fatalf("input after window advance = %q/%v, want abcd", input, err)
	}
}

func TestConcurrentInjectRespectsByteBudget(t *testing.T) {
	g := newTtyGuard(8, 0, 5)
	registerTerminal(t, g, defaultTerminal())
	g.SetTick(3)
	const workers = 24
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := g.Inject(impl.InjectRequest{TerminalID: "tty-1", Process: defaultProcess(), Data: []byte("x")})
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
		case errors.Is(err, impl.ErrBudgetExhausted):
			exhausted++
		default:
			t.Fatalf("concurrent injection error = %v, want nil or ErrBudgetExhausted", err)
		}
	}
	if success != 8 || exhausted != workers-8 {
		t.Fatalf("concurrent results = %d success/%d exhausted, want 8/%d", success, exhausted, workers-8)
	}
	input, err := g.Input("tty-1")
	if err != nil || len(input) != 8 {
		t.Fatalf("input after concurrent injection = %q/%v, want eight bytes", input, err)
	}
	if stats := g.Stats(); stats.Bytes != 8 || stats.Injections != 8 {
		t.Fatalf("stats = %+v, want eight injections and eight bytes", stats)
	}
}

func TestSnapshotRestorePreservesTerminalAndBudget(t *testing.T) {
	g := newTtyGuard(3, 0, 5)
	registerTerminal(t, g, defaultTerminal())
	g.SetTick(0)
	injectData(t, g, "tty-1", defaultProcess(), []byte("ab"))
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newTtyGuard(3, 0, 5)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	input, err := restored.Input("tty-1")
	if err != nil || string(input) != "ab" {
		t.Fatalf("restored input = %q/%v, want ab", input, err)
	}
	receipt := injectData(t, restored, "tty-1", defaultProcess(), []byte("c"))
	if receipt.Remaining != 0 {
		t.Fatalf("restored remaining = %d, want 0", receipt.Remaining)
	}
	if _, err := restored.Inject(impl.InjectRequest{TerminalID: "tty-1", Process: defaultProcess(), Data: []byte("d")}); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("restored budget error = %v, want ErrBudgetExhausted", err)
	}
	restored.SetTick(5)
	injectData(t, restored, "tty-1", defaultProcess(), []byte("ef"))
	if stats := restored.Stats(); stats.Bytes != 5 || stats.Terminals != 1 {
		t.Fatalf("restored stats = %+v, want five bytes and one terminal", stats)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	g := newTtyGuard(8, 8, 5)
	registerTerminal(t, g, defaultTerminal())
	if err := g.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if _, err := g.Input("tty-1"); err != nil {
		t.Fatalf("bad restore removed the terminal: %v", err)
	}
}
