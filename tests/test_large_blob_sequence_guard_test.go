package task

import (
	"bytes"
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-auth-16"
)

func newBlobGuard(max int) *impl.LargeBlobSequenceGuard {
	return impl.NewLargeBlobSequenceGuard(impl.BlobConfig{MaxBlobBytes: max})
}

func mustRegisterBlob(t *testing.T, g *impl.LargeBlobSequenceGuard, credentialID, deviceID string) {
	t.Helper()
	if err := g.RegisterCredential(credentialID, deviceID); err != nil {
		t.Fatalf("RegisterCredential(%q, %q) failed: %v", credentialID, deviceID, err)
	}
}

func mustBlobWrite(t *testing.T, g *impl.LargeBlobSequenceGuard, credentialID, deviceID string, sequence uint64, payload string) impl.WriteVerdict {
	t.Helper()
	verdict, err := g.WriteBlob(credentialID, deviceID, sequence, []byte(payload))
	if err != nil {
		t.Fatalf("WriteBlob(%q, %q, %d) failed: %v", credentialID, deviceID, sequence, err)
	}
	return verdict
}

func TestRegisterCredentialValidatesAndBindsDevice(t *testing.T) {
	g := newBlobGuard(0)
	if err := g.RegisterCredential(" ", "device-1"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank credential error = %v, want ErrInvalidRequest", err)
	}
	if err := g.RegisterCredential("cred-1", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank device error = %v, want ErrInvalidRequest", err)
	}
	mustRegisterBlob(t, g, "cred-1", "device-1")
	if err := g.RegisterCredential("cred-1", "device-1"); err != nil {
		t.Fatalf("idempotent registration failed: %v", err)
	}
	if err := g.RegisterCredential("cred-1", "device-2"); !errors.Is(err, impl.ErrDeviceMismatch) {
		t.Fatalf("rebind error = %v, want ErrDeviceMismatch", err)
	}
	record, ok := g.Record("cred-1")
	if !ok {
		t.Fatal("Record missed the registered credential")
	}
	if record.DeviceID != "device-1" || record.State != impl.BlobUnwritten || record.Sequence != 0 || record.StoredBytes != 0 {
		t.Fatalf("record = %+v, want an unwritten device-1 record", record)
	}
	device, ok := g.DeviceOf("cred-1")
	if !ok || device != "device-1" {
		t.Fatalf("DeviceOf = %q/%v, want device-1", device, ok)
	}
	if _, ok := g.DeviceOf("cred-ghost"); ok {
		t.Fatal("DeviceOf reported an unknown credential")
	}
}

func TestWriteRequiresRegisteredCredentialAndDevice(t *testing.T) {
	g := newBlobGuard(0)
	if _, err := g.WriteBlob("cred-ghost", "device-1", 1, []byte("a")); !errors.Is(err, impl.ErrCredentialUnknown) {
		t.Fatalf("unknown credential error = %v, want ErrCredentialUnknown", err)
	}
	mustRegisterBlob(t, g, "cred-1", "device-1")
	if _, err := g.WriteBlob("cred-1", "device-2", 1, []byte("a")); !errors.Is(err, impl.ErrDeviceMismatch) {
		t.Fatalf("foreign device error = %v, want ErrDeviceMismatch", err)
	}
	record, ok := g.Record("cred-1")
	if !ok || record.State != impl.BlobUnwritten || record.Sequence != 0 {
		t.Fatalf("record after rejected writes = %+v, want an unwritten record", record)
	}
}

func TestFirstWriteMustStartAtSequenceOne(t *testing.T) {
	g := newBlobGuard(0)
	mustRegisterBlob(t, g, "cred-1", "device-1")
	if _, err := g.WriteBlob("cred-1", "device-1", 0, []byte("a")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero sequence error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.WriteBlob("cred-1", "device-1", 2, []byte("a")); !errors.Is(err, impl.ErrSequenceGap) {
		t.Fatalf("first write at sequence 2 error = %v, want ErrSequenceGap", err)
	}
	record, ok := g.Record("cred-1")
	if !ok || record.Sequence != 0 || record.StoredBytes != 0 {
		t.Fatalf("record after first-write rejections = %+v, want sequence 0", record)
	}
}

func TestWriteAdvancesSequenceAndStoresPayload(t *testing.T) {
	g := newBlobGuard(0)
	mustRegisterBlob(t, g, "cred-1", "device-1")
	verdict := mustBlobWrite(t, g, "cred-1", "device-1", 1, "alpha")
	if !verdict.Accepted || verdict.Duplicate || verdict.Sequence != 1 || verdict.State != impl.BlobWritten {
		t.Fatalf("verdict = %+v, want an accepted sequence 1 write", verdict)
	}
	if verdict.StoredBytes != 5 || verdict.CredentialID != "cred-1" || verdict.DeviceID != "device-1" {
		t.Fatalf("verdict identity = %+v, want five stored bytes for cred-1/device-1", verdict)
	}
	record, ok := g.Record("cred-1")
	if !ok || record.Sequence != 1 || record.StoredBytes != 5 || record.State != impl.BlobWritten {
		t.Fatalf("record = %+v, want sequence 1 with five bytes", record)
	}
	stats := g.Stats()
	if stats.Accepted != 1 || stats.Rejected != 0 || stats.Credentials != 1 || stats.Written != 1 {
		t.Fatalf("stats = %+v, want one accepted write", stats)
	}
}

func TestWriteRejectsStaleSequence(t *testing.T) {
	g := newBlobGuard(0)
	mustRegisterBlob(t, g, "cred-1", "device-1")
	mustBlobWrite(t, g, "cred-1", "device-1", 1, "a")
	mustBlobWrite(t, g, "cred-1", "device-1", 2, "bb")
	if _, err := g.WriteBlob("cred-1", "device-1", 1, []byte("stale")); !errors.Is(err, impl.ErrSequenceStale) {
		t.Fatalf("stale sequence error = %v, want ErrSequenceStale", err)
	}
	record, ok := g.Record("cred-1")
	if !ok || record.Sequence != 2 || record.StoredBytes != 3 {
		t.Fatalf("record after stale write = %+v, want sequence 2 with three bytes", record)
	}
}

func TestWriteRejectsSequenceGap(t *testing.T) {
	g := newBlobGuard(0)
	mustRegisterBlob(t, g, "cred-1", "device-1")
	mustBlobWrite(t, g, "cred-1", "device-1", 1, "a")
	if _, err := g.WriteBlob("cred-1", "device-1", 3, []byte("gap")); !errors.Is(err, impl.ErrSequenceGap) {
		t.Fatalf("gap sequence error = %v, want ErrSequenceGap", err)
	}
	record, _ := g.Record("cred-1")
	if record.Sequence != 1 || record.StoredBytes != 1 {
		t.Fatalf("record after gap = %+v, want sequence 1 with one byte", record)
	}
	mustBlobWrite(t, g, "cred-1", "device-1", 2, "bb")
	record, _ = g.Record("cred-1")
	if record.Sequence != 2 || record.StoredBytes != 3 {
		t.Fatalf("record after filling the gap = %+v, want sequence 2 with three bytes", record)
	}
}

func TestReplayReturnsEntriesInSequenceOrder(t *testing.T) {
	g := newBlobGuard(0)
	mustRegisterBlob(t, g, "cred-1", "device-1")
	mustBlobWrite(t, g, "cred-1", "device-1", 1, "a")
	mustBlobWrite(t, g, "cred-1", "device-1", 2, "bb")
	mustBlobWrite(t, g, "cred-1", "device-1", 3, "ccc")
	entries, err := g.Replay("cred-1", "device-1", 1)
	if err != nil {
		t.Fatalf("Replay failed: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("replayed entries = %d, want 2", len(entries))
	}
	if entries[0].Sequence != 2 || entries[1].Sequence != 3 {
		t.Fatalf("replay sequences = %d/%d, want 2/3", entries[0].Sequence, entries[1].Sequence)
	}
	if !bytes.Equal(entries[0].Payload, []byte("bb")) || !bytes.Equal(entries[1].Payload, []byte("ccc")) {
		t.Fatalf("replay payloads = %q/%q, want bb/ccc", entries[0].Payload, entries[1].Payload)
	}
	all, err := g.Replay("cred-1", "device-1", 0)
	if err != nil || len(all) != 3 {
		t.Fatalf("replay from zero = %d/%v, want three entries", len(all), err)
	}
	tail, err := g.Replay("cred-1", "device-1", 3)
	if err != nil || len(tail) != 0 {
		t.Fatalf("replay from the head = %d/%v, want no entries", len(tail), err)
	}
}

func TestReplayRejectsUnknownCredentialOrDevice(t *testing.T) {
	g := newBlobGuard(0)
	if _, err := g.Replay("cred-ghost", "device-1", 0); !errors.Is(err, impl.ErrCredentialUnknown) {
		t.Fatalf("unknown credential replay error = %v, want ErrCredentialUnknown", err)
	}
	mustRegisterBlob(t, g, "cred-1", "device-1")
	if _, err := g.Replay("cred-1", "device-2", 0); !errors.Is(err, impl.ErrDeviceMismatch) {
		t.Fatalf("foreign device replay error = %v, want ErrDeviceMismatch", err)
	}
}

func TestCompactSealsCredential(t *testing.T) {
	g := newBlobGuard(0)
	mustRegisterBlob(t, g, "cred-1", "device-1")
	mustBlobWrite(t, g, "cred-1", "device-1", 1, "a")
	mustBlobWrite(t, g, "cred-1", "device-1", 2, "bb")
	record, err := g.Compact("cred-1", "device-1", 2)
	if err != nil {
		t.Fatalf("Compact failed: %v", err)
	}
	if record.State != impl.BlobCompacted || record.Sequence != 2 || record.StoredBytes != 0 || record.CompactedThrough != 2 {
		t.Fatalf("compacted record = %+v, want a sealed sequence 2 record with no bytes", record)
	}
	if _, err := g.WriteBlob("cred-1", "device-1", 3, []byte("ccc")); !errors.Is(err, impl.ErrCompacted) {
		t.Fatalf("write after compaction error = %v, want ErrCompacted", err)
	}
	if _, err := g.Compact("cred-1", "device-1", 2); !errors.Is(err, impl.ErrCompacted) {
		t.Fatalf("second compaction error = %v, want ErrCompacted", err)
	}
	if _, err := g.Replay("cred-1", "device-1", 0); !errors.Is(err, impl.ErrCompacted) {
		t.Fatalf("replay after compaction error = %v, want ErrCompacted", err)
	}
}

func TestCompactValidatesSequenceAndDevice(t *testing.T) {
	g := newBlobGuard(0)
	mustRegisterBlob(t, g, "cred-1", "device-1")
	if _, err := g.Compact("cred-1", "device-1", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero compaction error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Compact("cred-1", "device-1", 1); !errors.Is(err, impl.ErrSequenceGap) {
		t.Fatalf("future compaction error = %v, want ErrSequenceGap", err)
	}
	mustBlobWrite(t, g, "cred-1", "device-1", 1, "a")
	if _, err := g.Compact("cred-1", "device-1", 2); !errors.Is(err, impl.ErrSequenceGap) {
		t.Fatalf("compaction beyond head error = %v, want ErrSequenceGap", err)
	}
	if _, err := g.Compact("cred-1", "device-2", 1); !errors.Is(err, impl.ErrDeviceMismatch) {
		t.Fatalf("foreign device compaction error = %v, want ErrDeviceMismatch", err)
	}
	if _, err := g.Compact("cred-ghost", "device-1", 1); !errors.Is(err, impl.ErrCredentialUnknown) {
		t.Fatalf("unknown credential compaction error = %v, want ErrCredentialUnknown", err)
	}
}

func TestConcurrentConflictingWritesAcceptExactlyOne(t *testing.T) {
	g := newBlobGuard(0)
	mustRegisterBlob(t, g, "cred-1", "device-1")

	const workers = 16
	var wg sync.WaitGroup
	verdicts := make(chan impl.WriteVerdict, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			verdict, err := g.WriteBlob("cred-1", "device-1", 1, []byte(fmt.Sprintf("%02d", i)))
			verdicts <- verdict
			errs <- err
		}(i)
	}
	wg.Wait()
	close(verdicts)
	close(errs)
	accepted := 0
	conflicts := 0
	for err := range errs {
		if err == nil {
			continue
		}
		if !errors.Is(err, impl.ErrSequenceConflict) {
			t.Fatalf("concurrent write error = %v, want nil or ErrSequenceConflict", err)
		}
		conflicts++
	}
	for verdict := range verdicts {
		if verdict.Accepted {
			accepted++
		}
	}
	if accepted != 1 || conflicts != workers-1 {
		t.Fatalf("accepted/conflicts = %d/%d, want 1/%d", accepted, conflicts, workers-1)
	}
	record, ok := g.Record("cred-1")
	if !ok || record.Sequence != 1 || record.StoredBytes != 2 {
		t.Fatalf("record after concurrent writes = %+v, want sequence 1 with two bytes", record)
	}
	stats := g.Stats()
	if stats.Accepted != 1 || stats.Rejected != workers-1 {
		t.Fatalf("stats after concurrent writes = %+v, want one accept and %d rejects", stats, workers-1)
	}
}

func TestRejectedWritesKeepStateAndCounters(t *testing.T) {
	g := newBlobGuard(0)
	mustRegisterBlob(t, g, "cred-1", "device-1")
	mustBlobWrite(t, g, "cred-1", "device-1", 1, "alpha")
	if _, err := g.WriteBlob("cred-1", "device-1", 3, []byte("x")); !errors.Is(err, impl.ErrSequenceGap) {
		t.Fatalf("gap write error = %v, want ErrSequenceGap", err)
	}
	if _, err := g.WriteBlob("cred-1", "device-1", 0, []byte("x")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero write error = %v, want ErrInvalidRequest", err)
	}
	record, _ := g.Record("cred-1")
	if record.Sequence != 1 || record.StoredBytes != 5 {
		t.Fatalf("record after rejections = %+v, want sequence 1 with five bytes", record)
	}
	stats := g.Stats()
	if stats.Accepted != 1 || stats.Rejected != 2 {
		t.Fatalf("stats after rejections = %+v, want one accept and two rejects", stats)
	}
}

func TestStatsCountsStatesAndBytes(t *testing.T) {
	g := newBlobGuard(0)
	mustRegisterBlob(t, g, "cred-1", "device-1")
	mustRegisterBlob(t, g, "cred-2", "device-2")
	mustBlobWrite(t, g, "cred-1", "device-1", 1, "abc")
	mustBlobWrite(t, g, "cred-2", "device-2", 1, "de")
	mustBlobWrite(t, g, "cred-2", "device-2", 2, "f")
	if _, err := g.Compact("cred-1", "device-1", 1); err != nil {
		t.Fatalf("Compact failed: %v", err)
	}
	stats := g.Stats()
	if stats.Credentials != 2 || stats.Written != 1 || stats.Compacted != 1 {
		t.Fatalf("stats states = %+v, want two credentials, one written and one compacted", stats)
	}
	if stats.StoredBytes != 3 || stats.Accepted != 3 || stats.Rejected != 0 {
		t.Fatalf("stats counters = %+v, want three stored bytes and three accepts", stats)
	}
}

func TestSnapshotRestorePreservesSequenceAndPayloads(t *testing.T) {
	g := newBlobGuard(0)
	mustRegisterBlob(t, g, "cred-1", "device-1")
	mustBlobWrite(t, g, "cred-1", "device-1", 1, "a")
	mustBlobWrite(t, g, "cred-1", "device-1", 2, "bb")
	before := g.Stats()
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newBlobGuard(0)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), g.Config())
	}
	record, ok := restored.Record("cred-1")
	if !ok || record.Sequence != 2 || record.StoredBytes != 3 || record.State != impl.BlobWritten {
		t.Fatalf("restored record = %+v, want sequence 2 with three bytes", record)
	}
	entries, err := restored.Replay("cred-1", "device-1", 1)
	if err != nil || len(entries) != 1 || entries[0].Sequence != 2 || !bytes.Equal(entries[0].Payload, []byte("bb")) {
		t.Fatalf("restored replay = %+v/%v, want sequence 2 payload bb", entries, err)
	}
	if after := restored.Stats(); after != before {
		t.Fatalf("restored stats = %+v, want %+v", after, before)
	}
	mustBlobWrite(t, restored, "cred-1", "device-1", 3, "ccc")
	record, _ = restored.Record("cred-1")
	if record.Sequence != 3 || record.StoredBytes != 6 {
		t.Fatalf("record after restored write = %+v, want sequence 3 with six bytes", record)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	g := newBlobGuard(0)
	mustRegisterBlob(t, g, "cred-1", "device-1")
	mustBlobWrite(t, g, "cred-1", "device-1", 1, "alpha")
	if err := g.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	record, ok := g.Record("cred-1")
	if !ok || record.Sequence != 1 || record.StoredBytes != 5 {
		t.Fatalf("record after bad restore = %+v, want sequence 1 with five bytes", record)
	}
	mustBlobWrite(t, g, "cred-1", "device-1", 2, "bb")
	record, _ = g.Record("cred-1")
	if record.Sequence != 2 || record.StoredBytes != 7 {
		t.Fatalf("record after recovery = %+v, want sequence 2 with seven bytes", record)
	}
}
