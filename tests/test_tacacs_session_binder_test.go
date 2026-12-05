package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-net-05"
)

func newTacacsBinder(maxSessions, maxPackets int) *impl.TacacsSessionBinder {
	return impl.NewTacacsSessionBinder(impl.TacacsConfig{
		SharedKey:   "shared-secret",
		MaxSessions: maxSessions,
		MaxPackets:  maxPackets,
	})
}

func mustOpenConnection(t *testing.T, b *impl.TacacsSessionBinder, connectionID string) {
	t.Helper()
	if err := b.OpenConnection(connectionID); err != nil {
		t.Fatalf("OpenConnection(%q) failed: %v", connectionID, err)
	}
}

func mustOpenTacacsSession(t *testing.T, b *impl.TacacsSessionBinder, connectionID string, sessionID uint32, kind impl.SessionKind) impl.SessionInfo {
	t.Helper()
	info, err := b.OpenSession(connectionID, sessionID, kind)
	if err != nil {
		t.Fatalf("OpenSession(%q, %d, %v) failed: %v", connectionID, sessionID, kind, err)
	}
	return info
}

func mustNextOutbound(t *testing.T, b *impl.TacacsSessionBinder, connectionID string, sessionID uint32, body []byte) impl.TacacsPacket {
	t.Helper()
	packet, err := b.NextOutbound(connectionID, sessionID, body)
	if err != nil {
		t.Fatalf("NextOutbound(%q, %d) failed: %v", connectionID, sessionID, err)
	}
	return packet
}

func TestOpenConnectionValidatesAndRejectsDuplicates(t *testing.T) {
	b := newTacacsBinder(4, 100)
	if err := b.OpenConnection(""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank connection error = %v, want ErrInvalidRequest", err)
	}
	mustOpenConnection(t, b, "conn-1")
	if err := b.OpenConnection("conn-1"); !errors.Is(err, impl.ErrConnectionExists) {
		t.Fatalf("duplicate connection error = %v, want ErrConnectionExists", err)
	}
	info, ok := b.Connection("conn-1")
	if !ok || info.Closed || info.Terminated || info.ID != "conn-1" {
		t.Fatalf("Connection = %+v/%v, want an open connection", info, ok)
	}
	if err := b.CloseConnection("missing"); !errors.Is(err, impl.ErrConnectionNotFound) {
		t.Fatalf("close unknown connection error = %v, want ErrConnectionNotFound", err)
	}
}

func TestCloseConnectionIsIdempotentAndBlocksPackets(t *testing.T) {
	b := newTacacsBinder(4, 100)
	mustOpenConnection(t, b, "conn-1")
	mustOpenTacacsSession(t, b, "conn-1", 7, impl.KindAuthentication)
	if err := b.CloseConnection("conn-1"); err != nil {
		t.Fatalf("first CloseConnection failed: %v", err)
	}
	if err := b.CloseConnection("conn-1"); err != nil {
		t.Fatalf("second CloseConnection failed: %v", err)
	}
	if _, err := b.NextOutbound("conn-1", 7, []byte("payload")); !errors.Is(err, impl.ErrConnectionClosed) {
		t.Fatalf("outbound on closed connection error = %v, want ErrConnectionClosed", err)
	}
	info, ok := b.Connection("conn-1")
	if !ok || !info.Closed {
		t.Fatalf("Connection = %+v/%v, want closed connection", info, ok)
	}
}

func TestOpenSessionValidatesInput(t *testing.T) {
	b := newTacacsBinder(4, 100)
	if _, err := b.OpenSession("missing", 1, impl.KindAuthentication); !errors.Is(err, impl.ErrConnectionNotFound) {
		t.Fatalf("session on unknown connection error = %v, want ErrConnectionNotFound", err)
	}
	mustOpenConnection(t, b, "conn-1")
	if _, err := b.OpenSession("conn-1", 0, impl.KindAuthentication); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero session identifier error = %v, want ErrInvalidRequest", err)
	}
	if _, err := b.OpenSession("conn-1", 1, impl.SessionKind(0)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("invalid session kind error = %v, want ErrInvalidRequest", err)
	}
	if _, err := b.OpenSession("conn-1", 1, impl.SessionKind(99)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("unknown session kind error = %v, want ErrInvalidRequest", err)
	}
	info := mustOpenTacacsSession(t, b, "conn-1", 1, impl.KindAuthentication)
	if info.SessionID != 1 || info.Kind != impl.KindAuthentication || info.NextSequence != 1 || info.Closed {
		t.Fatalf("session info = %+v, want a fresh authentication session expecting sequence 1", info)
	}
}

func TestOpenSessionBudgetCapsConnection(t *testing.T) {
	b := newTacacsBinder(2, 100)
	mustOpenConnection(t, b, "conn-1")
	mustOpenTacacsSession(t, b, "conn-1", 1, impl.KindAuthentication)
	mustOpenTacacsSession(t, b, "conn-1", 2, impl.KindAuthorization)
	if _, err := b.OpenSession("conn-1", 3, impl.KindAccounting); !errors.Is(err, impl.ErrSessionBudget) {
		t.Fatalf("third session error = %v, want ErrSessionBudget", err)
	}
	if err := b.CloseSession("conn-1", 1); err != nil {
		t.Fatalf("CloseSession failed: %v", err)
	}
	mustOpenTacacsSession(t, b, "conn-1", 3, impl.KindAccounting)
	info, ok := b.Connection("conn-1")
	if !ok || info.Sessions != 2 {
		t.Fatalf("Connection = %+v/%v, want two active sessions", info, ok)
	}
}

func TestSameKindSessionIdentifierIsRejected(t *testing.T) {
	b := newTacacsBinder(4, 100)
	mustOpenConnection(t, b, "conn-1")
	mustOpenTacacsSession(t, b, "conn-1", 7, impl.KindAuthentication)
	if _, err := b.OpenSession("conn-1", 7, impl.KindAuthentication); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("duplicate session error = %v, want ErrSessionExists", err)
	}
}

func TestNextOutboundSealsAndAdvancesSequence(t *testing.T) {
	b := newTacacsBinder(4, 100)
	mustOpenConnection(t, b, "conn-1")
	mustOpenTacacsSession(t, b, "conn-1", 7, impl.KindAuthentication)
	body := []byte("payload")
	packet := mustNextOutbound(t, b, "conn-1", 7, body)
	if packet.SessionID != 7 || packet.Kind != impl.KindAuthentication || packet.Sequence != 1 {
		t.Fatalf("packet header = %+v, want session 7 authentication sequence 1", packet)
	}
	if packet.Flags&impl.FlagObfuscated == 0 {
		t.Fatalf("flags = %#x, want the obfuscation flag", packet.Flags)
	}
	if len(packet.Body) != len(body) || string(packet.Body) == string(body) {
		t.Fatalf("body = %q, want an obfuscated copy of %q", packet.Body, body)
	}
	info, ok := b.LookupSession("conn-1", 7)
	if !ok || info.NextSequence != 2 || info.Packets != 1 {
		t.Fatalf("session after outbound = %+v/%v, want next sequence 2 and one packet", info, ok)
	}
	if stats := b.Stats(); stats.Packets != 1 {
		t.Fatalf("stats = %+v, want one packet", stats)
	}
}

func TestAcceptInboundUnsealsAndAdvancesSequence(t *testing.T) {
	b := newTacacsBinder(4, 100)
	mustOpenConnection(t, b, "conn-1")
	mustOpenTacacsSession(t, b, "conn-1", 7, impl.KindAuthentication)
	mustNextOutbound(t, b, "conn-1", 7, []byte("outbound"))
	sealed, err := b.Seal("conn-1", 7, impl.KindAuthentication, 2, []byte("hello"))
	if err != nil {
		t.Fatalf("Seal failed: %v", err)
	}
	body, err := b.AcceptInbound("conn-1", impl.TacacsPacket{
		SessionID: 7,
		Kind:      impl.KindAuthentication,
		Sequence:  2,
		Flags:     impl.FlagObfuscated,
		Body:      sealed,
	})
	if err != nil {
		t.Fatalf("AcceptInbound failed: %v", err)
	}
	if string(body) != "hello" {
		t.Fatalf("clear body = %q, want hello", body)
	}
	info, ok := b.LookupSession("conn-1", 7)
	if !ok || info.NextSequence != 3 || info.Packets != 2 {
		t.Fatalf("session after inbound = %+v/%v, want next sequence 3 and two packets", info, ok)
	}
}

func TestSequenceGapTerminatesConnection(t *testing.T) {
	b := newTacacsBinder(4, 100)
	mustOpenConnection(t, b, "conn-1")
	mustOpenTacacsSession(t, b, "conn-1", 7, impl.KindAuthentication)
	mustNextOutbound(t, b, "conn-1", 7, []byte("first"))
	sealed, err := b.Seal("conn-1", 7, impl.KindAuthentication, 3, []byte("third"))
	if err != nil {
		t.Fatalf("Seal failed: %v", err)
	}
	if _, err := b.AcceptInbound("conn-1", impl.TacacsPacket{
		SessionID: 7,
		Kind:      impl.KindAuthentication,
		Sequence:  3,
		Flags:     impl.FlagObfuscated,
		Body:      sealed,
	}); !errors.Is(err, impl.ErrSequenceGap) {
		t.Fatalf("sequence gap error = %v, want ErrSequenceGap", err)
	}
	info, ok := b.Connection("conn-1")
	if !ok || !info.Terminated {
		t.Fatalf("Connection = %+v/%v, want terminated connection", info, ok)
	}
	if _, err := b.NextOutbound("conn-1", 7, []byte("later")); !errors.Is(err, impl.ErrConnectionTerminated) {
		t.Fatalf("outbound after termination error = %v, want ErrConnectionTerminated", err)
	}
	if stats := b.Stats(); stats.Terminated != 1 {
		t.Fatalf("stats = %+v, want one terminated connection", stats)
	}
}

func TestDuplicateSequenceTerminatesConnection(t *testing.T) {
	b := newTacacsBinder(4, 100)
	mustOpenConnection(t, b, "conn-1")
	mustOpenTacacsSession(t, b, "conn-1", 7, impl.KindAuthentication)
	mustNextOutbound(t, b, "conn-1", 7, []byte("first"))
	sealed, err := b.Seal("conn-1", 7, impl.KindAuthentication, 2, []byte("second"))
	if err != nil {
		t.Fatalf("Seal failed: %v", err)
	}
	packet := impl.TacacsPacket{
		SessionID: 7,
		Kind:      impl.KindAuthentication,
		Sequence:  2,
		Flags:     impl.FlagObfuscated,
		Body:      sealed,
	}
	if _, err := b.AcceptInbound("conn-1", packet); err != nil {
		t.Fatalf("first inbound failed: %v", err)
	}
	if _, err := b.AcceptInbound("conn-1", packet); !errors.Is(err, impl.ErrSequenceGap) {
		t.Fatalf("duplicate sequence error = %v, want ErrSequenceGap", err)
	}
	info, ok := b.Connection("conn-1")
	if !ok || !info.Terminated {
		t.Fatalf("Connection = %+v/%v, want terminated connection", info, ok)
	}
}

func TestBadObfuscationTerminatesConnection(t *testing.T) {
	b := newTacacsBinder(4, 100)
	mustOpenConnection(t, b, "conn-1")
	mustOpenTacacsSession(t, b, "conn-1", 7, impl.KindAuthentication)
	mustNextOutbound(t, b, "conn-1", 7, []byte("first"))
	if _, err := b.AcceptInbound("conn-1", impl.TacacsPacket{
		SessionID: 7,
		Kind:      impl.KindAuthentication,
		Sequence:  2,
		Flags:     0,
		Body:      []byte("clear-text"),
	}); !errors.Is(err, impl.ErrBadObfuscation) {
		t.Fatalf("clear packet error = %v, want ErrBadObfuscation", err)
	}
	info, ok := b.Connection("conn-1")
	if !ok || !info.Terminated {
		t.Fatalf("Connection = %+v/%v, want terminated connection", info, ok)
	}
}

func TestUnknownAndClosedSessionsRejected(t *testing.T) {
	b := newTacacsBinder(4, 100)
	mustOpenConnection(t, b, "conn-1")
	if _, err := b.AcceptInbound("conn-1", impl.TacacsPacket{
		SessionID: 99,
		Kind:      impl.KindAuthentication,
		Sequence:  1,
		Flags:     impl.FlagObfuscated,
		Body:      []byte("body"),
	}); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("unknown session error = %v, want ErrSessionNotFound", err)
	}
	mustOpenTacacsSession(t, b, "conn-1", 5, impl.KindAuthentication)
	if err := b.CloseSession("conn-1", 5); err != nil {
		t.Fatalf("CloseSession failed: %v", err)
	}
	if err := b.CloseSession("conn-1", 5); err != nil {
		t.Fatalf("second CloseSession failed: %v", err)
	}
	if _, err := b.NextOutbound("conn-1", 5, []byte("payload")); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("outbound on closed session error = %v, want ErrSessionClosed", err)
	}
	info, ok := b.Connection("conn-1")
	if !ok || info.Terminated {
		t.Fatalf("Connection = %+v/%v, want open connection", info, ok)
	}
	mustOpenTacacsSession(t, b, "conn-1", 6, impl.KindAuthentication)
}

func TestPacketBudgetTerminatesConnection(t *testing.T) {
	b := newTacacsBinder(4, 2)
	if b.Config().MaxPackets != 2 {
		t.Fatalf("Config = %+v, want packet budget 2", b.Config())
	}
	mustOpenConnection(t, b, "conn-1")
	mustOpenTacacsSession(t, b, "conn-1", 7, impl.KindAuthentication)
	mustNextOutbound(t, b, "conn-1", 7, []byte("first"))
	sealed, err := b.Seal("conn-1", 7, impl.KindAuthentication, 2, []byte("second"))
	if err != nil {
		t.Fatalf("Seal failed: %v", err)
	}
	if _, err := b.AcceptInbound("conn-1", impl.TacacsPacket{
		SessionID: 7,
		Kind:      impl.KindAuthentication,
		Sequence:  2,
		Flags:     impl.FlagObfuscated,
		Body:      sealed,
	}); err != nil {
		t.Fatalf("second packet failed: %v", err)
	}
	third, err := b.Seal("conn-1", 7, impl.KindAuthentication, 3, []byte("third"))
	if err != nil {
		t.Fatalf("Seal failed: %v", err)
	}
	if _, err := b.AcceptInbound("conn-1", impl.TacacsPacket{
		SessionID: 7,
		Kind:      impl.KindAuthentication,
		Sequence:  3,
		Flags:     impl.FlagObfuscated,
		Body:      third,
	}); !errors.Is(err, impl.ErrPacketBudget) {
		t.Fatalf("over budget error = %v, want ErrPacketBudget", err)
	}
	info, ok := b.Connection("conn-1")
	if !ok || !info.Terminated {
		t.Fatalf("Connection = %+v/%v, want terminated connection", info, ok)
	}
}

func TestConcurrentNextOutboundUniqueSequences(t *testing.T) {
	b := newTacacsBinder(4, 100)
	mustOpenConnection(t, b, "conn-1")
	mustOpenTacacsSession(t, b, "conn-1", 7, impl.KindAuthentication)
	const workers = 32
	var wg sync.WaitGroup
	packets := make(chan impl.TacacsPacket, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			packet, err := b.NextOutbound("conn-1", 7, []byte("payload"))
			packets <- packet
			errs <- err
		}()
	}
	wg.Wait()
	close(packets)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent outbound error = %v, want nil", err)
		}
	}
	seen := make(map[uint8]bool, workers)
	for packet := range packets {
		if packet.Sequence == 0 || seen[packet.Sequence] {
			t.Fatalf("duplicate or zero sequence %d in concurrent outbound", packet.Sequence)
		}
		seen[packet.Sequence] = true
	}
	if len(seen) != workers {
		t.Fatalf("unique sequences = %d, want %d", len(seen), workers)
	}
	info, ok := b.LookupSession("conn-1", 7)
	if !ok || info.NextSequence != workers+1 || info.Packets != workers {
		t.Fatalf("session after concurrent outbound = %+v/%v, want next sequence %d", info, ok, workers+1)
	}
	if stats := b.Stats(); stats.Packets != workers {
		t.Fatalf("stats = %+v, want %d packets", stats, workers)
	}
}

func TestSnapshotRestorePreservesConnectionState(t *testing.T) {
	b := newTacacsBinder(4, 100)
	mustOpenConnection(t, b, "conn-1")
	mustOpenTacacsSession(t, b, "conn-1", 7, impl.KindAuthentication)
	mustOpenTacacsSession(t, b, "conn-1", 9, impl.KindAccounting)
	mustNextOutbound(t, b, "conn-1", 7, []byte("first"))
	if err := b.CloseSession("conn-1", 9); err != nil {
		t.Fatalf("CloseSession failed: %v", err)
	}
	before := b.Stats()
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newTacacsBinder(4, 100)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != b.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), b.Config())
	}
	info, ok := restored.LookupSession("conn-1", 7)
	if !ok || info.NextSequence != 2 || info.Packets != 1 || info.Closed {
		t.Fatalf("restored session = %+v/%v, want next sequence 2", info, ok)
	}
	if _, ok := restored.LookupSession("conn-1", 9); !ok {
		t.Fatal("restored snapshot lost the closed session tombstone")
	}
	if restored.Stats() != before {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), before)
	}
	sealed, err := restored.Seal("conn-1", 7, impl.KindAuthentication, 2, []byte("second"))
	if err != nil {
		t.Fatalf("Seal after restore failed: %v", err)
	}
	body, err := restored.AcceptInbound("conn-1", impl.TacacsPacket{
		SessionID: 7,
		Kind:      impl.KindAuthentication,
		Sequence:  2,
		Flags:     impl.FlagObfuscated,
		Body:      sealed,
	})
	if err != nil || string(body) != "second" {
		t.Fatalf("AcceptInbound after restore = %q/%v, want second", body, err)
	}
}

func TestRestoreRejectsMalformed(t *testing.T) {
	b := newTacacsBinder(4, 100)
	mustOpenConnection(t, b, "conn-1")
	mustOpenTacacsSession(t, b, "conn-1", 7, impl.KindAuthentication)
	mustNextOutbound(t, b, "conn-1", 7, []byte("first"))
	before := b.Stats()
	if err := b.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := b.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	info, ok := b.Connection("conn-1")
	if !ok || info.Terminated || info.Closed {
		t.Fatalf("Connection after bad restore = %+v/%v, want unchanged", info, ok)
	}
	if session, ok := b.LookupSession("conn-1", 7); !ok || session.NextSequence != 2 {
		t.Fatalf("session after bad restore = %+v/%v, want next sequence 2", session, ok)
	}
	if after := b.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
}
