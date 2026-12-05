package task

import (
	"bytes"
	"errors"
	"strconv"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-auth-08"
)

func newIndexer(t *testing.T, chunkBits int) *impl.StatusBitstringIndexer {
	t.Helper()
	s := impl.NewStatusBitstringIndexer(impl.BitstringConfig{ChunkBits: chunkBits, SignerID: "status-issuer"})
	if err := s.SetSigningKey([]byte("status-signing-key")); err != nil {
		t.Fatalf("SetSigningKey failed: %v", err)
	}
	return s
}

func mustAllocate(t *testing.T, s *impl.StatusBitstringIndexer, credential string) impl.IndexRecord {
	t.Helper()
	record, err := s.Allocate(credential)
	if err != nil {
		t.Fatalf("Allocate(%q) failed: %v", credential, err)
	}
	return record
}

func TestConfigAndSigningKey(t *testing.T) {
	cfg := impl.BitstringConfig{ChunkBits: 8, SignerID: "status-issuer"}
	s := impl.NewStatusBitstringIndexer(cfg)
	if got := s.Config(); got != cfg {
		t.Fatalf("Config = %+v, want %+v", got, cfg)
	}
	if err := s.SetSigningKey(nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("SetSigningKey(nil) error = %v, want ErrInvalidRequest", err)
	}
	if _, err := s.Publish(0); !errors.Is(err, impl.ErrKeysNotSet) {
		t.Fatalf("Publish without key error = %v, want ErrKeysNotSet", err)
	}
	invalid := impl.NewStatusBitstringIndexer(impl.BitstringConfig{ChunkBits: 0, SignerID: "status-issuer"})
	if _, err := invalid.Allocate("cred-a"); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("zero chunk bits error = %v, want ErrInvalidConfig", err)
	}
}

func TestAllocateAssignsSequentialBits(t *testing.T) {
	s := newIndexer(t, 8)
	first := mustAllocate(t, s, "cred-a")
	if first.Chunk != 0 || first.Bit != 0 || first.Revoked {
		t.Fatalf("first record = %+v, want chunk 0 bit 0", first)
	}
	second := mustAllocate(t, s, "cred-b")
	if second.Chunk != 0 || second.Bit != 1 {
		t.Fatalf("second record = %+v, want chunk 0 bit 1", second)
	}
	record, ok := s.Lookup("cred-a")
	if !ok || record != first {
		t.Fatalf("Lookup = %+v/%v, want %+v", record, ok, first)
	}
	stats := s.Stats()
	if stats.Chunks != 1 || stats.Allocated != 2 || stats.Revoked != 0 || stats.Version != 0 {
		t.Fatalf("stats = %+v, want one chunk with two allocations", stats)
	}
}

func TestAllocateIsIdempotent(t *testing.T) {
	s := newIndexer(t, 8)
	first := mustAllocate(t, s, "cred-a")
	again := mustAllocate(t, s, "cred-a")
	if again != first {
		t.Fatalf("second allocation = %+v, want %+v", again, first)
	}
	if stats := s.Stats(); stats.Allocated != 1 {
		t.Fatalf("stats = %+v, want one allocation", stats)
	}
}

func TestAllocateAcrossChunks(t *testing.T) {
	s := newIndexer(t, 4)
	want := []impl.IndexRecord{
		{Credential: "cred-0", Chunk: 0, Bit: 0},
		{Credential: "cred-1", Chunk: 0, Bit: 1},
		{Credential: "cred-2", Chunk: 0, Bit: 2},
		{Credential: "cred-3", Chunk: 0, Bit: 3},
		{Credential: "cred-4", Chunk: 1, Bit: 0},
		{Credential: "cred-5", Chunk: 1, Bit: 1},
	}
	for i, expected := range want {
		record := mustAllocate(t, s, "cred-"+strconv.Itoa(i))
		if record != expected {
			t.Fatalf("record %d = %+v, want %+v", i, record, expected)
		}
	}
	stats := s.Stats()
	if stats.Chunks != 2 || stats.Allocated != 6 {
		t.Fatalf("stats = %+v, want two chunks and six allocations", stats)
	}
}

func TestAllocateRejectsEmptyCredential(t *testing.T) {
	s := newIndexer(t, 8)
	if _, err := s.Allocate(""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty credential error = %v, want ErrInvalidRequest", err)
	}
	if _, err := s.Allocate("   "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank credential error = %v, want ErrInvalidRequest", err)
	}
	if stats := s.Stats(); stats.Allocated != 0 || stats.Chunks != 0 {
		t.Fatalf("stats = %+v, want no allocations", stats)
	}
}

func TestRevokeSetsBit(t *testing.T) {
	s := newIndexer(t, 8)
	mustAllocate(t, s, "cred-a")
	if err := s.Revoke("cred-a"); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	revoked, err := s.IsRevoked("cred-a")
	if err != nil || !revoked {
		t.Fatalf("IsRevoked = %v/%v, want true", revoked, err)
	}
	record, ok := s.Lookup("cred-a")
	if !ok || !record.Revoked {
		t.Fatalf("Lookup = %+v/%v, want a revoked record", record, ok)
	}
	if stats := s.Stats(); stats.Revoked != 1 || stats.Version != 0 {
		t.Fatalf("stats = %+v, want one revocation and version 0", stats)
	}
	view, err := s.Publish(0)
	if err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	if len(view.Bits) != 1 || view.Bits[0]&0x80 == 0 {
		t.Fatalf("published bits = %08b, want bit 0 set", view.Bits)
	}
}

func TestRevokeUnknownCredential(t *testing.T) {
	s := newIndexer(t, 8)
	if err := s.Revoke("cred-ghost"); !errors.Is(err, impl.ErrUnknownCredential) {
		t.Fatalf("Revoke unknown error = %v, want ErrUnknownCredential", err)
	}
	if _, err := s.IsRevoked("cred-ghost"); !errors.Is(err, impl.ErrUnknownCredential) {
		t.Fatalf("IsRevoked unknown error = %v, want ErrUnknownCredential", err)
	}
}

func TestPublishSignsAndVerifies(t *testing.T) {
	s := newIndexer(t, 8)
	mustAllocate(t, s, "cred-a")
	if err := s.Revoke("cred-a"); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	view, err := s.Publish(0)
	if err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	if view.Chunk != 0 || view.Version != 1 || len(view.Signature) == 0 {
		t.Fatalf("view = %+v, want chunk 0 version 1 with a signature", view)
	}
	if err := s.VerifyView(view); err != nil {
		t.Fatalf("VerifyView failed: %v", err)
	}
}

func TestPublishVersionMonotonic(t *testing.T) {
	s := newIndexer(t, 4)
	for i := 0; i < 5; i++ {
		mustAllocate(t, s, "cred-"+strconv.Itoa(i))
	}
	first, err := s.Publish(0)
	if err != nil || first.Version != 1 {
		t.Fatalf("first Publish = %+v/%v, want version 1", first, err)
	}
	second, err := s.Publish(0)
	if err != nil || second.Version != 2 {
		t.Fatalf("second Publish = %+v/%v, want version 2", second, err)
	}
	third, err := s.Publish(1)
	if err != nil || third.Version != 3 {
		t.Fatalf("third Publish = %+v/%v, want version 3", third, err)
	}
	view, err := s.View(0)
	if err != nil || view.Version != 2 {
		t.Fatalf("View(0) = %+v/%v, want version 2", view, err)
	}
	if stats := s.Stats(); stats.Version != 3 {
		t.Fatalf("stats = %+v, want version 3", stats)
	}
}

func TestViewBeforePublish(t *testing.T) {
	s := newIndexer(t, 8)
	mustAllocate(t, s, "cred-a")
	if _, err := s.View(0); !errors.Is(err, impl.ErrNotPublished) {
		t.Fatalf("unpublished View error = %v, want ErrNotPublished", err)
	}
	if _, err := s.View(2); !errors.Is(err, impl.ErrChunkNotFound) {
		t.Fatalf("missing chunk View error = %v, want ErrChunkNotFound", err)
	}
	if _, err := s.Publish(2); !errors.Is(err, impl.ErrChunkNotFound) {
		t.Fatalf("missing chunk Publish error = %v, want ErrChunkNotFound", err)
	}
}

func TestTamperedViewRejected(t *testing.T) {
	s := newIndexer(t, 8)
	mustAllocate(t, s, "cred-a")
	view, err := s.Publish(0)
	if err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	badSignature := view
	badSignature.Signature = append([]byte(nil), view.Signature...)
	badSignature.Signature[0] ^= 0xff
	if err := s.VerifyView(badSignature); !errors.Is(err, impl.ErrBadSignature) {
		t.Fatalf("tampered signature error = %v, want ErrBadSignature", err)
	}
	badBits := view
	badBits.Bits = append([]byte(nil), view.Bits...)
	badBits.Bits[0] ^= 0x01
	if err := s.VerifyView(badBits); !errors.Is(err, impl.ErrBadSignature) {
		t.Fatalf("tampered bits error = %v, want ErrBadSignature", err)
	}
	badChunk := view
	badChunk.Chunk = -1
	if err := s.VerifyView(badChunk); !errors.Is(err, impl.ErrInvalidView) {
		t.Fatalf("bad chunk error = %v, want ErrInvalidView", err)
	}
	badVersion := view
	badVersion.Version = 0
	if err := s.VerifyView(badVersion); !errors.Is(err, impl.ErrInvalidView) {
		t.Fatalf("bad version error = %v, want ErrInvalidView", err)
	}
	badLength := view
	badLength.Bits = []byte{0, 0}
	if err := s.VerifyView(badLength); !errors.Is(err, impl.ErrInvalidView) {
		t.Fatalf("bad length error = %v, want ErrInvalidView", err)
	}
}

func TestSnapshotRestorePreservesState(t *testing.T) {
	s := newIndexer(t, 4)
	for i := 0; i < 5; i++ {
		mustAllocate(t, s, "cred-"+strconv.Itoa(i))
	}
	if err := s.Revoke("cred-1"); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	view, err := s.Publish(0)
	if err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newIndexer(t, 4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != s.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), s.Config())
	}
	if stats := restored.Stats(); stats != s.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", stats, s.Stats())
	}
	record, ok := restored.Lookup("cred-4")
	if !ok || record.Chunk != 1 || record.Bit != 0 {
		t.Fatalf("restored record = %+v/%v, want chunk 1 bit 0", record, ok)
	}
	revoked, err := restored.IsRevoked("cred-1")
	if err != nil || !revoked {
		t.Fatalf("restored revocation = %v/%v, want true", revoked, err)
	}
	restoredView, err := restored.View(0)
	if err != nil {
		t.Fatalf("restored View failed: %v", err)
	}
	if restoredView.Version != view.Version || !bytes.Equal(restoredView.Signature, view.Signature) {
		t.Fatalf("restored view = %+v, want the snapshot view %+v", restoredView, view)
	}
	next, err := restored.Publish(1)
	if err != nil || next.Version != 2 {
		t.Fatalf("publish after restore = %+v/%v, want version 2", next, err)
	}
}

func TestRestoreRejectsStaleSnapshot(t *testing.T) {
	s := newIndexer(t, 8)
	mustAllocate(t, s, "cred-a")
	if _, err := s.Publish(0); err != nil {
		t.Fatalf("first Publish failed: %v", err)
	}
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if _, err := s.Publish(0); err != nil {
		t.Fatalf("second Publish failed: %v", err)
	}
	if err := s.Restore(data); !errors.Is(err, impl.ErrStaleVersion) {
		t.Fatalf("stale restore error = %v, want ErrStaleVersion", err)
	}
	if stats := s.Stats(); stats.Version != 2 {
		t.Fatalf("stats after stale restore = %+v, want version 2", stats)
	}
}

func TestRestoreRejectsMalformed(t *testing.T) {
	s := newIndexer(t, 8)
	mustAllocate(t, s, "cred-a")
	before := s.Stats()
	if err := s.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := s.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("junk restore error = %v, want ErrBadSnapshot", err)
	}
	if after := s.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	if record, ok := s.Lookup("cred-a"); !ok || record.Bit != 0 {
		t.Fatalf("record after bad restore = %+v/%v, want chunk 0 bit 0", record, ok)
	}
}

func TestConcurrentAllocateUniqueIndices(t *testing.T) {
	s := newIndexer(t, 64)
	const workers = 32
	var wg sync.WaitGroup
	records := make(chan impl.IndexRecord, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			record, err := s.Allocate("cred-" + strconv.Itoa(id))
			records <- record
			errs <- err
		}(i)
	}
	wg.Wait()
	close(records)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Allocate error = %v, want nil", err)
		}
	}
	seen := make(map[[2]int]string, workers)
	for record := range records {
		key := [2]int{record.Chunk, record.Bit}
		if other, ok := seen[key]; ok {
			t.Fatalf("records %q and %q share chunk %d bit %d", other, record.Credential, record.Chunk, record.Bit)
		}
		seen[key] = record.Credential
	}
	if stats := s.Stats(); stats.Allocated != workers || stats.Chunks != 1 {
		t.Fatalf("stats = %+v, want %d allocations in one chunk", stats, workers)
	}
}
