package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-sys-13"
)

func newFdGuard(maxPerMessage, maxOpen int) *impl.UnixFdPassGuard {
	return impl.NewUnixFdPassGuard(impl.FdPassConfig{
		AllowedUsers:             []string{"alice", "bob"},
		AllowedGroups:            []string{"ops"},
		AllowedSocketPaths:       []string{"/run/guard.sock"},
		AllowedTypes:             []string{"regular", "socket"},
		AllowedOpenFlags:         []string{"read", "write", "cloexec"},
		MaxDescriptorsPerMessage: maxPerMessage,
		MaxOpenDescriptors:       maxOpen,
	})
}

func alicePeer() impl.PeerCred {
	return impl.PeerCred{User: "alice", Groups: []string{"ops"}, ProcessID: 100, Image: "/bin/worker"}
}

func mustConnect(t *testing.T, g *impl.UnixFdPassGuard, peer impl.PeerCred) string {
	t.Helper()
	connID, err := g.Connect("/run/guard.sock", peer)
	if err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	return connID
}

func regularFd(node string) impl.DescriptorSpec {
	return impl.DescriptorSpec{Type: "regular", OpenFlags: []string{"read"}, Node: node}
}

func TestConfigAndConnectPolicy(t *testing.T) {
	g := newFdGuard(3, 4)
	cfg := g.Config()
	if !reflect.DeepEqual(cfg.AllowedUsers, []string{"alice", "bob"}) || !reflect.DeepEqual(cfg.AllowedSocketPaths, []string{"/run/guard.sock"}) {
		t.Fatalf("Config = %+v, want the constructed policy", cfg)
	}
	if _, err := g.Connect("", alicePeer()); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank socket path error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Connect("/run/other.sock", alicePeer()); !errors.Is(err, impl.ErrSocketPathDenied) {
		t.Fatalf("foreign socket path error = %v, want ErrSocketPathDenied", err)
	}
	connID := mustConnect(t, g, alicePeer())
	if connID == "" {
		t.Fatal("Connect returned an empty connection id")
	}
	info, ok := g.LookupConnection(connID)
	if !ok || info.SocketPath != "/run/guard.sock" || info.Peer.User != "alice" || info.Peer.ProcessID != 100 || info.Closed {
		t.Fatalf("LookupConnection = %+v/%v, want an open alice connection", info, ok)
	}
	stats := g.Stats()
	if stats.Connections != 1 || stats.ActiveConnections != 1 {
		t.Fatalf("stats = %+v, want one active connection", stats)
	}
}

func TestConnectRejectsBadPeer(t *testing.T) {
	g := newFdGuard(3, 4)
	if _, err := g.Connect("/run/guard.sock", impl.PeerCred{User: " ", ProcessID: 100}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank peer user error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Connect("/run/guard.sock", impl.PeerCred{User: "alice", ProcessID: 0}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero process id error = %v, want ErrInvalidRequest", err)
	}
	connID, err := g.Connect("/run/guard.sock", impl.PeerCred{User: "carol", ProcessID: 200, Image: "/bin/other"})
	if err != nil {
		t.Fatalf("connection for an unlisted user failed: %v", err)
	}
	info, ok := g.LookupConnection(connID)
	if !ok || info.Peer.User != "carol" {
		t.Fatalf("unlisted peer connection = %+v/%v, want it recorded for message admission", info, ok)
	}
}

func TestReceiveRejectsUnknownAndClosedConnection(t *testing.T) {
	g := newFdGuard(3, 4)
	if _, err := g.Receive("conn-404", []impl.DescriptorSpec{regularFd("/tmp/a")}); !errors.Is(err, impl.ErrConnectionUnknown) {
		t.Fatalf("unknown connection receive error = %v, want ErrConnectionUnknown", err)
	}
	connID := mustConnect(t, g, alicePeer())
	if err := g.CloseConnection(connID); err != nil {
		t.Fatalf("CloseConnection failed: %v", err)
	}
	if _, err := g.Receive(connID, []impl.DescriptorSpec{regularFd("/tmp/a")}); !errors.Is(err, impl.ErrConnectionClosed) {
		t.Fatalf("closed connection receive error = %v, want ErrConnectionClosed", err)
	}
}

func TestReceiveRejectsUnauthorizedPeer(t *testing.T) {
	g := newFdGuard(3, 4)
	connID := mustConnect(t, g, impl.PeerCred{User: "carol", Groups: []string{"dev"}, ProcessID: 200, Image: "/bin/other"})
	result, err := g.Receive(connID, []impl.DescriptorSpec{regularFd("/tmp/a")})
	if !errors.Is(err, impl.ErrPeerDenied) {
		t.Fatalf("unauthorized peer receive error = %v, want ErrPeerDenied", err)
	}
	if result.Accepted || len(result.Received) != 0 || result.Closed != 1 {
		t.Fatalf("result = %+v, want the whole message rejected with one closed descriptor", result)
	}
	stats := g.Stats()
	if stats.OpenDescriptors != 0 || stats.ClosedDescriptors != 1 || stats.Rejected != 1 || stats.Accepted != 0 {
		t.Fatalf("stats = %+v, want no open descriptor and one rejection", stats)
	}
}

func TestReceiveAcceptsAllowedDescriptor(t *testing.T) {
	g := newFdGuard(3, 4)
	connID := mustConnect(t, g, impl.PeerCred{User: "dave", Groups: []string{"ops"}, ProcessID: 300, Image: "/bin/ops"})
	result, err := g.Receive(connID, []impl.DescriptorSpec{
		{Type: "regular", OpenFlags: []string{"read", "cloexec"}, Node: "/tmp/a"},
		{Type: "socket", OpenFlags: []string{"read"}, Node: "/run/b"},
	})
	if err != nil {
		t.Fatalf("Receive failed: %v", err)
	}
	if !result.Accepted || len(result.Received) != 2 || result.Closed != 0 {
		t.Fatalf("result = %+v, want two accepted descriptors", result)
	}
	if result.Received[0].ID == 0 || result.Received[1].ID == 0 || result.Received[0].ConnectionID != connID {
		t.Fatalf("received = %+v, want identified descriptors bound to %q", result.Received, connID)
	}
	retained, err := g.Received(connID)
	if err != nil || len(retained) != 2 {
		t.Fatalf("Received = %+v/%v, want two descriptors", retained, err)
	}
	stats := g.Stats()
	if stats.OpenDescriptors != 2 || stats.Accepted != 1 || stats.Messages != 1 || stats.ClosedDescriptors != 0 {
		t.Fatalf("stats = %+v, want two open descriptors", stats)
	}
}

func TestReceiveEnforcesPerMessageBudget(t *testing.T) {
	g := newFdGuard(1, 0)
	connID := mustConnect(t, g, alicePeer())
	result, err := g.Receive(connID, []impl.DescriptorSpec{regularFd("/tmp/a"), regularFd("/tmp/b")})
	if !errors.Is(err, impl.ErrDescriptorBudget) {
		t.Fatalf("over-sized message error = %v, want ErrDescriptorBudget", err)
	}
	if result.Accepted || len(result.Received) != 0 || result.Closed != 2 {
		t.Fatalf("result = %+v, want the whole message closed", result)
	}
	if retained, err := g.Received(connID); err != nil || len(retained) != 0 {
		t.Fatalf("Received = %+v/%v, want no retained descriptor", retained, err)
	}
	stats := g.Stats()
	if stats.OpenDescriptors != 0 || stats.ClosedDescriptors != 2 || stats.Rejected != 1 || stats.Accepted != 0 {
		t.Fatalf("stats = %+v, want two closed and no open descriptor", stats)
	}
}

func TestReceiveRejectsForbiddenTypeAndFlag(t *testing.T) {
	g := newFdGuard(3, 4)
	connID := mustConnect(t, g, alicePeer())
	result, err := g.Receive(connID, []impl.DescriptorSpec{{Type: "regular", OpenFlags: []string{"write"}, Node: "/tmp/a"}})
	if !errors.Is(err, impl.ErrDescriptorDenied) {
		t.Fatalf("forbidden flag error = %v, want ErrDescriptorDenied", err)
	}
	if result.Closed != 1 || result.Accepted {
		t.Fatalf("result = %+v, want one closed descriptor", result)
	}
	result, err = g.Receive(connID, []impl.DescriptorSpec{{Type: "device", OpenFlags: []string{"read"}, Node: "/dev/a"}})
	if !errors.Is(err, impl.ErrDescriptorDenied) {
		t.Fatalf("forbidden type error = %v, want ErrDescriptorDenied", err)
	}
	if result.Closed != 1 || result.Accepted {
		t.Fatalf("result = %+v, want one closed descriptor", result)
	}
	stats := g.Stats()
	if stats.OpenDescriptors != 0 || stats.ClosedDescriptors != 2 || stats.Rejected != 2 {
		t.Fatalf("stats = %+v, want two closed descriptors", stats)
	}
}

func TestReceiveEnforcesOpenDescriptorBudget(t *testing.T) {
	g := newFdGuard(3, 2)
	connID := mustConnect(t, g, alicePeer())
	first, err := g.Receive(connID, []impl.DescriptorSpec{regularFd("/tmp/a"), regularFd("/tmp/b")})
	if err != nil || len(first.Received) != 2 {
		t.Fatalf("first receive = %+v/%v, want two descriptors", first, err)
	}
	result, err := g.Receive(connID, []impl.DescriptorSpec{regularFd("/tmp/c")})
	if !errors.Is(err, impl.ErrDescriptorBudget) {
		t.Fatalf("over-budget receive error = %v, want ErrDescriptorBudget", err)
	}
	if result.Closed != 1 || result.Accepted {
		t.Fatalf("over-budget result = %+v, want one closed descriptor", result)
	}
	if retained, err := g.Received(connID); err != nil || len(retained) != 2 {
		t.Fatalf("retained after budget rejection = %+v/%v, want two", retained, err)
	}
	if err := g.CloseDescriptor(first.Received[0].ID); err != nil {
		t.Fatalf("CloseDescriptor failed: %v", err)
	}
	if _, err := g.Receive(connID, []impl.DescriptorSpec{regularFd("/tmp/c")}); err != nil {
		t.Fatalf("receive after freeing budget failed: %v", err)
	}
	stats := g.Stats()
	if stats.OpenDescriptors != 2 || stats.ClosedDescriptors != 2 || stats.Accepted != 2 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want two open, two closed and two accepted", stats)
	}
}

func TestReceivedAndCloseDescriptor(t *testing.T) {
	g := newFdGuard(3, 4)
	connID := mustConnect(t, g, alicePeer())
	if _, err := g.Receive(connID, []impl.DescriptorSpec{regularFd("/tmp/a")}); err != nil {
		t.Fatalf("first receive failed: %v", err)
	}
	second, err := g.Receive(connID, []impl.DescriptorSpec{regularFd("/tmp/b")})
	if err != nil || len(second.Received) != 1 {
		t.Fatalf("second receive = %+v/%v", second, err)
	}
	retained, err := g.Received(connID)
	if err != nil || len(retained) != 2 || retained[0].ID == retained[1].ID {
		t.Fatalf("Received = %+v/%v, want two distinct descriptors", retained, err)
	}
	if err := g.CloseDescriptor(retained[0].ID); err != nil {
		t.Fatalf("CloseDescriptor failed: %v", err)
	}
	retained, err = g.Received(connID)
	if err != nil || len(retained) != 1 || retained[0].ID != second.Received[0].ID {
		t.Fatalf("Received after close = %+v/%v, want only the second descriptor", retained, err)
	}
	if err := g.CloseDescriptor(retained[0].ID); err != nil {
		t.Fatalf("second CloseDescriptor failed: %v", err)
	}
	if err := g.CloseDescriptor(retained[0].ID); !errors.Is(err, impl.ErrDescriptorUnknown) {
		t.Fatalf("double close error = %v, want ErrDescriptorUnknown", err)
	}
	stats := g.Stats()
	if stats.OpenDescriptors != 0 || stats.ClosedDescriptors != 2 {
		t.Fatalf("stats = %+v, want no open descriptor and two closed", stats)
	}
}

func TestCloseConnectionReleasesDescriptors(t *testing.T) {
	g := newFdGuard(3, 4)
	connID := mustConnect(t, g, alicePeer())
	if _, err := g.Receive(connID, []impl.DescriptorSpec{regularFd("/tmp/a"), regularFd("/tmp/b")}); err != nil {
		t.Fatalf("receive failed: %v", err)
	}
	if err := g.CloseConnection(connID); err != nil {
		t.Fatalf("CloseConnection failed: %v", err)
	}
	info, ok := g.LookupConnection(connID)
	if !ok || !info.Closed || info.Received != 0 {
		t.Fatalf("connection after close = %+v/%v, want closed with no descriptors", info, ok)
	}
	retained, err := g.Received(connID)
	if err != nil || len(retained) != 0 {
		t.Fatalf("Received after close = %+v/%v, want empty", retained, err)
	}
	if err := g.CloseConnection(connID); !errors.Is(err, impl.ErrConnectionClosed) {
		t.Fatalf("second close error = %v, want ErrConnectionClosed", err)
	}
	stats := g.Stats()
	if stats.ActiveConnections != 0 || stats.OpenDescriptors != 0 || stats.ClosedDescriptors != 2 {
		t.Fatalf("stats = %+v, want no active connection and two closed descriptors", stats)
	}
}

func TestRefreshPeerCredentials(t *testing.T) {
	g := newFdGuard(3, 4)
	connID := mustConnect(t, g, alicePeer())
	refreshed := impl.PeerCred{User: "alice", Groups: []string{"ops"}, ProcessID: 100, Image: "/bin/worker-v2"}
	if err := g.Refresh(connID, refreshed); err != nil {
		t.Fatalf("Refresh failed: %v", err)
	}
	info, ok := g.LookupConnection(connID)
	if !ok || info.Peer.Image != "/bin/worker-v2" || info.Peer.ProcessID != 100 {
		t.Fatalf("connection after refresh = %+v/%v, want the new image", info, ok)
	}
	if err := g.Refresh(connID, impl.PeerCred{User: "alice", ProcessID: 101, Image: "/bin/other"}); !errors.Is(err, impl.ErrPeerMismatch) {
		t.Fatalf("process mismatch refresh error = %v, want ErrPeerMismatch", err)
	}
	if err := g.Refresh("conn-404", alicePeer()); !errors.Is(err, impl.ErrConnectionUnknown) {
		t.Fatalf("unknown connection refresh error = %v, want ErrConnectionUnknown", err)
	}
	if err := g.Refresh(connID, impl.PeerCred{User: " ", ProcessID: 100}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank user refresh error = %v, want ErrInvalidRequest", err)
	}
}

func TestConcurrentReceiveRespectsOpenBudget(t *testing.T) {
	g := newFdGuard(2, 3)
	connID := mustConnect(t, g, alicePeer())
	const workers = 12
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := g.Receive(connID, []impl.DescriptorSpec{regularFd("/tmp/a")})
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	accepted := 0
	budget := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrDescriptorBudget):
			budget++
		default:
			t.Fatalf("concurrent receive error = %v, want nil or ErrDescriptorBudget", err)
		}
	}
	if accepted != 3 || budget != workers-3 {
		t.Fatalf("accepted/budget = %d/%d, want 3/%d", accepted, budget, workers-3)
	}
	stats := g.Stats()
	if stats.OpenDescriptors != 3 || stats.ClosedDescriptors != workers-3 || stats.Accepted != 3 || stats.Rejected != workers-3 {
		t.Fatalf("stats = %+v, want three open and nine closed descriptors", stats)
	}
}

func TestSnapshotRestorePreservesGuard(t *testing.T) {
	g := newFdGuard(3, 4)
	first := mustConnect(t, g, alicePeer())
	if _, err := g.Receive(first, []impl.DescriptorSpec{regularFd("/tmp/a")}); err != nil {
		t.Fatalf("receive failed: %v", err)
	}
	second, err := g.Connect("/run/guard.sock", impl.PeerCred{User: "bob", ProcessID: 400, Image: "/bin/bob"})
	if err != nil {
		t.Fatalf("second Connect failed: %v", err)
	}
	if err := g.CloseConnection(second); err != nil {
		t.Fatalf("CloseConnection failed: %v", err)
	}
	before := g.Stats()
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newFdGuard(1, 1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config().MaxOpenDescriptors != g.Config().MaxOpenDescriptors || restored.Config().MaxDescriptorsPerMessage != 3 {
		t.Fatalf("restored Config = %+v, want the snapshot policy", restored.Config())
	}
	if restored.Stats() != before {
		t.Fatalf("restored Stats = %+v, want %+v", restored.Stats(), before)
	}
	info, ok := restored.LookupConnection(first)
	if !ok || info.Peer.User != "alice" || info.Received != 1 {
		t.Fatalf("restored connection = %+v/%v, want alice with one descriptor", info, ok)
	}
	retained, err := restored.Received(first)
	if err != nil || len(retained) != 1 || retained[0].Node != "/tmp/a" {
		t.Fatalf("restored received = %+v/%v, want /tmp/a", retained, err)
	}
	if err := restored.CloseDescriptor(retained[0].ID); err != nil {
		t.Fatalf("restored CloseDescriptor failed: %v", err)
	}
	third, err := restored.Connect("/run/guard.sock", alicePeer())
	if err != nil {
		t.Fatalf("Connect after restore failed: %v", err)
	}
	if third == first || third == second {
		t.Fatalf("connection id %q reused after restore", third)
	}
	if _, err := restored.Connect("/run/other.sock", alicePeer()); !errors.Is(err, impl.ErrSocketPathDenied) {
		t.Fatalf("path policy after restore error = %v, want ErrSocketPathDenied", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	g := newFdGuard(3, 4)
	connID := mustConnect(t, g, alicePeer())
	if _, err := g.Receive(connID, []impl.DescriptorSpec{regularFd("/tmp/a")}); err != nil {
		t.Fatalf("receive failed: %v", err)
	}
	before := g.Stats()
	for _, payload := range [][]byte{nil, []byte("not-a-snapshot"), []byte("{}")} {
		if err := g.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", payload, err)
		}
	}
	if g.Stats() != before {
		t.Fatalf("stats after malformed restore = %+v, want %+v", g.Stats(), before)
	}
	retained, err := g.Received(connID)
	if err != nil || len(retained) != 1 {
		t.Fatalf("received after malformed restore = %+v/%v, want one descriptor", retained, err)
	}
	if err := g.CloseDescriptor(retained[0].ID); err != nil {
		t.Fatalf("CloseDescriptor after malformed restore failed: %v", err)
	}
}

func TestReceiveRejectsEmptyMessage(t *testing.T) {
	g := newFdGuard(3, 4)
	connID := mustConnect(t, g, alicePeer())
	result, err := g.Receive(connID, nil)
	if !errors.Is(err, impl.ErrEmptyMessage) {
		t.Fatalf("empty message error = %v, want ErrEmptyMessage", err)
	}
	if result.Accepted || result.Closed != 0 || len(result.Received) != 0 {
		t.Fatalf("result = %+v, want a rejected empty message", result)
	}
	stats := g.Stats()
	if stats.Messages != 1 || stats.Rejected != 1 || stats.Accepted != 0 || stats.ClosedDescriptors != 0 {
		t.Fatalf("stats = %+v, want one rejected message", stats)
	}
	if _, err := g.Receive(connID, []impl.DescriptorSpec{regularFd("/tmp/a")}); err != nil {
		t.Fatalf("receive after empty message failed: %v", err)
	}
}
