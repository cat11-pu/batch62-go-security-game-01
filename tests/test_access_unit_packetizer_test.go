package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch62-go-game-av-06"
)

func newPacketizer(maxBlock, maxFragments int) *impl.AccessUnitPacketizer {
	return impl.NewAccessUnitPacketizer(impl.PacketizerConfig{
		MaxBlockBytes:       maxBlock,
		MaxFragmentsPerUnit: maxFragments,
	})
}

func mustSubmit(t *testing.T, p *impl.AccessUnitPacketizer, unitID string, timestamp int64, data []byte) []impl.Packet {
	t.Helper()
	packets, err := p.SubmitUnit(unitID, timestamp, data)
	if err != nil {
		t.Fatalf("SubmitUnit(%q) failed: %v", unitID, err)
	}
	return packets
}

func TestSubmitUnitValidatesInput(t *testing.T) {
	p := newPacketizer(4, 8)
	if _, err := p.SubmitUnit(" ", 10, []byte{1, 2, 3, 4, 5}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank unit error = %v, want ErrInvalidRequest", err)
	}
	if _, err := p.SubmitUnit("unit-1", -1, []byte{1, 2, 3, 4, 5}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative timestamp error = %v, want ErrInvalidRequest", err)
	}
	if p.UnitCount() != 0 || p.NextSequence() != 1 {
		t.Fatalf("rejected submissions changed state: units=%d next=%d", p.UnitCount(), p.NextSequence())
	}
	packets := mustSubmit(t, p, "unit-1", 100, []byte{1, 2, 3, 4, 5})
	if len(packets) != 2 || !packets[0].Start || !packets[1].End {
		t.Fatalf("packets = %+v, want two fragments with start and end marks", packets)
	}
}

func TestSubmitUnitRejectsDuplicate(t *testing.T) {
	p := newPacketizer(4, 8)
	first := mustSubmit(t, p, "unit-1", 5, []byte{1, 2, 3, 4, 5, 6})
	if len(first) != 2 || first[1].Sequence != 2 {
		t.Fatalf("first packets = %+v, want sequences 1 and 2", first)
	}
	if _, err := p.SubmitUnit("unit-1", 9, []byte{7, 8, 9, 10, 11}); !errors.Is(err, impl.ErrUnitExists) {
		t.Fatalf("duplicate unit error = %v, want ErrUnitExists", err)
	}
	if p.PacketCount() != 2 || p.NextSequence() != 3 {
		t.Fatalf("state after duplicate: packets=%d next=%d, want 2 and 3", p.PacketCount(), p.NextSequence())
	}
	second := mustSubmit(t, p, "unit-2", 10, []byte{1, 2, 3, 4, 5})
	if second[0].Sequence != 3 {
		t.Fatalf("second unit first sequence = %d, want 3", second[0].Sequence)
	}
}

func TestSplitProducesStartAndEndMarks(t *testing.T) {
	p := newPacketizer(4, 8)
	packets := mustSubmit(t, p, "unit-1", 42, []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9})
	if len(packets) != 3 {
		t.Fatalf("fragment count = %d, want 3", len(packets))
	}
	wantLengths := []int{4, 4, 2}
	for i, packet := range packets {
		if len(packet.Data) != wantLengths[i] {
			t.Fatalf("fragment %d length = %d, want %d", i, len(packet.Data), wantLengths[i])
		}
		if packet.Index != i+1 {
			t.Fatalf("fragment %d index = %d, want %d", i, packet.Index, i+1)
		}
	}
	if !packets[0].Start || packets[0].End {
		t.Fatalf("first fragment marks = start:%v end:%v, want start only", packets[0].Start, packets[0].End)
	}
	if packets[1].Start || packets[1].End {
		t.Fatalf("middle fragment marks = start:%v end:%v, want none", packets[1].Start, packets[1].End)
	}
	if packets[2].Start || !packets[2].End {
		t.Fatalf("last fragment marks = start:%v end:%v, want end only", packets[2].Start, packets[2].End)
	}
}

func TestFragmentsShareTimestamp(t *testing.T) {
	p := newPacketizer(3, 8)
	first := mustSubmit(t, p, "unit-a", 700, []byte{1, 2, 3, 4, 5, 6, 7})
	if len(first) != 3 {
		t.Fatalf("first fragment count = %d, want 3", len(first))
	}
	for _, packet := range first {
		if packet.Timestamp != 700 {
			t.Fatalf("fragment timestamp = %d, want 700", packet.Timestamp)
		}
	}
	second := mustSubmit(t, p, "unit-b", 701, []byte{1, 2, 3, 4})
	for _, packet := range second {
		if packet.Timestamp != 701 {
			t.Fatalf("second unit fragment timestamp = %d, want 701", packet.Timestamp)
		}
	}
}

func TestSequenceAllocatedContiguously(t *testing.T) {
	p := newPacketizer(2, 8)
	first := mustSubmit(t, p, "unit-a", 1, []byte{1, 2, 3, 4, 5})
	if len(first) != 3 {
		t.Fatalf("first fragment count = %d, want 3", len(first))
	}
	for i, packet := range first {
		if packet.Sequence != i+1 {
			t.Fatalf("first unit fragment %d sequence = %d, want %d", i, packet.Sequence, i+1)
		}
	}
	second := mustSubmit(t, p, "unit-b", 2, []byte{6, 7, 8})
	if len(second) != 2 || second[0].Sequence != 4 || second[1].Sequence != 5 {
		t.Fatalf("second unit packets = %+v, want sequences 4 and 5", second)
	}
	if p.NextSequence() != 6 {
		t.Fatalf("next sequence = %d, want 6", p.NextSequence())
	}
}

func TestFragmentBudgetRejectsWholeUnit(t *testing.T) {
	p := newPacketizer(4, 2)
	if _, err := p.SubmitUnit("unit-big", 3, []byte{1, 2, 3, 4, 5, 6, 7, 8, 9}); !errors.Is(err, impl.ErrFragmentBudget) {
		t.Fatalf("oversized unit error = %v, want ErrFragmentBudget", err)
	}
	if p.UnitCount() != 0 || p.PacketCount() != 0 || p.CommittedBytes() != 0 {
		t.Fatalf("rejected unit left state: units=%d packets=%d bytes=%d", p.UnitCount(), p.PacketCount(), p.CommittedBytes())
	}
	if p.NextSequence() != 1 {
		t.Fatalf("next sequence after rejection = %d, want 1", p.NextSequence())
	}
	if _, ok := p.PacketAt(0); ok {
		t.Fatal("rejected unit left a packet behind")
	}
	packets := mustSubmit(t, p, "unit-ok", 4, []byte{1, 2, 3, 4, 5, 6, 7})
	if len(packets) != 2 || packets[0].Sequence != 1 {
		t.Fatalf("recovery packets = %+v, want two fragments starting at sequence 1", packets)
	}
}

func TestRejectedUnitDoesNotConsumeSequence(t *testing.T) {
	p := newPacketizer(2, 2)
	if _, err := p.SubmitUnit("unit-big", 1, []byte{1, 2, 3, 4, 5}); !errors.Is(err, impl.ErrFragmentBudget) {
		t.Fatalf("oversized unit error = %v, want ErrFragmentBudget", err)
	}
	if p.NextSequence() != 1 {
		t.Fatalf("next sequence = %d, want 1", p.NextSequence())
	}
	packets := mustSubmit(t, p, "unit-small", 2, []byte{9, 9, 9})
	if len(packets) != 2 || packets[0].Sequence != 1 || !packets[0].Start || packets[1].Sequence != 2 || !packets[1].End {
		t.Fatalf("packets after rejection = %+v, want sequences 1 and 2", packets)
	}
	if p.NextSequence() != 3 {
		t.Fatalf("next sequence after commit = %d, want 3", p.NextSequence())
	}
}

func TestPacketAtAndUnknownUnit(t *testing.T) {
	p := newPacketizer(4, 8)
	mustSubmit(t, p, "unit-1", 10, []byte{1, 2, 3, 4, 5, 6})
	first, ok := p.PacketAt(0)
	if !ok || first.Sequence != 1 || first.UnitID != "unit-1" {
		t.Fatalf("PacketAt(0) = %+v/%v, want unit-1 sequence 1", first, ok)
	}
	second, ok := p.PacketAt(1)
	if !ok || second.Sequence != 2 {
		t.Fatalf("PacketAt(1) = %+v/%v, want sequence 2", second, ok)
	}
	if _, ok := p.PacketAt(2); ok {
		t.Fatal("PacketAt(2) reported a packet past the end")
	}
	if _, ok := p.PacketAt(-1); ok {
		t.Fatal("PacketAt(-1) reported a packet")
	}
	if got := p.UnitPackets("unit-missing"); len(got) != 0 {
		t.Fatalf("UnitPackets of unknown unit = %+v, want empty", got)
	}
}

func TestCountersAndStats(t *testing.T) {
	p := newPacketizer(2, 8)
	mustSubmit(t, p, "unit-a", 1, []byte{1, 2, 3})
	mustSubmit(t, p, "unit-b", 2, []byte{1, 2, 3, 4, 5})
	mustSubmit(t, p, "unit-c", 3, []byte{1, 2, 3, 4, 5, 6, 7})
	stats := p.Stats()
	if stats.Units != 3 || stats.Packets != 9 || stats.CommittedBytes != 15 || stats.NextSequence != 10 {
		t.Fatalf("stats = %+v, want units=3 packets=9 bytes=15 next=10", stats)
	}
	if p.UnitCount() != 3 || p.PacketCount() != 9 || p.CommittedBytes() != 15 {
		t.Fatalf("counters = %d/%d/%d, want 3/9/15", p.UnitCount(), p.PacketCount(), p.CommittedBytes())
	}
}

func TestUnitPacketsPreserveOrder(t *testing.T) {
	p := newPacketizer(3, 8)
	data := []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}
	packets := mustSubmit(t, p, "unit-1", 5, data)
	if len(packets) != 4 {
		t.Fatalf("fragment count = %d, want 4", len(packets))
	}
	got := p.UnitPackets("unit-1")
	if len(got) != 4 {
		t.Fatalf("UnitPackets length = %d, want 4", len(got))
	}
	offset := 0
	for i, packet := range got {
		if packet.Index != i+1 || packet.Sequence != i+1 {
			t.Fatalf("fragment %d = index %d sequence %d", i, packet.Index, packet.Sequence)
		}
		if len(packet.Data) == 0 {
			t.Fatalf("fragment %d has no data", i)
		}
		for j, b := range packet.Data {
			if b != data[offset+j] {
				t.Fatalf("fragment %d byte %d = %d, want %d", i, j, b, data[offset+j])
			}
		}
		offset += len(packet.Data)
	}
	if offset != len(data) {
		t.Fatalf("reassembled bytes = %d, want %d", offset, len(data))
	}
}

func TestSnapshotRestore(t *testing.T) {
	p := newPacketizer(4, 8)
	mustSubmit(t, p, "unit-a", 11, []byte{1, 2, 3, 4, 5})
	mustSubmit(t, p, "unit-b", 12, []byte{1, 2, 3, 4, 5, 6})
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPacketizer(4, 8)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.NextSequence() != p.NextSequence() || restored.PacketCount() != 4 || restored.UnitCount() != 2 {
		t.Fatalf("restored counters = %d/%d/%d, want 5/4/2", restored.NextSequence(), restored.PacketCount(), restored.UnitCount())
	}
	packets := restored.UnitPackets("unit-a")
	if len(packets) != 2 || !packets[0].Start || !packets[1].End || packets[1].Timestamp != 11 {
		t.Fatalf("restored unit-a packets = %+v", packets)
	}
	next := mustSubmit(t, restored, "unit-c", 13, []byte{7, 7, 7, 7, 7})
	if next[0].Sequence != 5 {
		t.Fatalf("first sequence after restore = %d, want 5", next[0].Sequence)
	}
}

func TestRestoreRejectsMalformed(t *testing.T) {
	p := newPacketizer(4, 8)
	mustSubmit(t, p, "unit-a", 20, []byte{1, 2, 3, 4, 5})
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
	packets := p.UnitPackets("unit-a")
	if len(packets) != 2 || !packets[0].Start {
		t.Fatalf("unit-a after bad restore = %+v", packets)
	}
}

func TestConcurrentSameUnitOnlyOneCommit(t *testing.T) {
	p := newPacketizer(2, 8)
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := p.SubmitUnit("unit-shared", 1, []byte{1, 2, 3, 4, 5})
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	okCount := 0
	for err := range errs {
		switch {
		case err == nil:
			okCount++
		case errors.Is(err, impl.ErrUnitExists):
		default:
			t.Fatalf("concurrent submit error = %v, want nil or ErrUnitExists", err)
		}
	}
	if okCount != 1 {
		t.Fatalf("successful submits = %d, want 1", okCount)
	}
	if p.PacketCount() != 3 || p.UnitCount() != 1 || p.NextSequence() != 4 {
		t.Fatalf("state after concurrent submit = %d/%d/%d, want 3/1/4", p.PacketCount(), p.UnitCount(), p.NextSequence())
	}
}

func TestConcurrentDistinctUnitsUniqueSequences(t *testing.T) {
	p := newPacketizer(2, 8)
	const workers = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			unitID := "unit-" + string(rune('a'+n))
			_, err := p.SubmitUnit(unitID, int64(n), []byte{1, 2, 3})
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent distinct submit error = %v, want nil", err)
		}
	}
	if p.PacketCount() != workers*2 || p.UnitCount() != workers {
		t.Fatalf("counters = %d/%d, want %d/%d", p.PacketCount(), p.UnitCount(), workers*2, workers)
	}
	seen := make(map[int]bool, workers*2)
	for i := 0; i < workers*2; i++ {
		packet, ok := p.PacketAt(i)
		if !ok {
			t.Fatalf("PacketAt(%d) missing", i)
		}
		if seen[packet.Sequence] {
			t.Fatalf("duplicate sequence %d", packet.Sequence)
		}
		seen[packet.Sequence] = true
	}
	if p.NextSequence() != workers*2+1 {
		t.Fatalf("next sequence = %d, want %d", p.NextSequence(), workers*2+1)
	}
}

func TestSnapshotAfterRejection(t *testing.T) {
	p := newPacketizer(4, 2)
	if _, err := p.SubmitUnit("unit-big", 1, []byte{1, 2, 3, 4, 5, 6, 7, 8, 9}); !errors.Is(err, impl.ErrFragmentBudget) {
		t.Fatalf("oversized unit error = %v, want ErrFragmentBudget", err)
	}
	mustSubmit(t, p, "unit-a", 2, []byte{1, 2, 3, 4, 5, 6})
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPacketizer(4, 2)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.UnitPackets("unit-big"); len(got) != 0 {
		t.Fatalf("rejected unit came back with %d fragments", len(got))
	}
	if restored.NextSequence() != 3 || restored.PacketCount() != 2 {
		t.Fatalf("restored state = next %d packets %d, want 3 and 2", restored.NextSequence(), restored.PacketCount())
	}
	next := mustSubmit(t, restored, "unit-b", 3, []byte{9, 9, 9, 9, 9, 9, 9})
	if next[0].Sequence != 3 || !next[0].Start || next[0].End {
		t.Fatalf("packet after restore = %+v, want sequence 3 with start only", next[0])
	}
}
