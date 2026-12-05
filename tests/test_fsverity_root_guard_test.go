package task

import (
	"bytes"
	"errors"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-sys-03"
)

func newVerityGuard(maxBlockBytes, maxFileBytes, maxSaltBytes int) (*impl.FsVerityRootGuard, *impl.MemoryBlobStore) {
	store := impl.NewMemoryBlobStore()
	guard := impl.NewFsVerityRootGuard(impl.GuardConfig{
		MaxBlockBytes: maxBlockBytes,
		MaxFileBytes:  maxFileBytes,
		MaxSaltBytes:  maxSaltBytes,
	}, store)
	return guard, store
}

func patternBytes(size int) []byte {
	out := make([]byte, size)
	for i := range out {
		out[i] = byte(i*31 + 7)
	}
	return out
}

func mustSeedFile(t *testing.T, store *impl.MemoryBlobStore, fileID string, data []byte) {
	t.Helper()
	if err := store.Put(fileID, data); err != nil {
		t.Fatalf("Put(%q) failed: %v", fileID, err)
	}
}

func mustTrustKey(t *testing.T, guard *impl.FsVerityRootGuard, keyID string) {
	t.Helper()
	if err := guard.AddTrustedKey(keyID); err != nil {
		t.Fatalf("AddTrustedKey(%q) failed: %v", keyID, err)
	}
}

func mustEnable(t *testing.T, guard *impl.FsVerityRootGuard, fileID, keyID string, blockSize int, salt []byte) impl.IntegrityDescriptor {
	t.Helper()
	descriptor, err := guard.Enable(fileID, keyID, blockSize, salt)
	if err != nil {
		t.Fatalf("Enable(%q) failed: %v", fileID, err)
	}
	return descriptor
}

func mustRead(t *testing.T, guard *impl.FsVerityRootGuard, fileID string, offset, length int) []byte {
	t.Helper()
	out, err := guard.ReadFile(fileID, offset, length)
	if err != nil {
		t.Fatalf("ReadFile(%q, %d, %d) failed: %v", fileID, offset, length, err)
	}
	return out
}

func TestEnableRejectsUntrustedSigner(t *testing.T) {
	guard, store := newVerityGuard(4096, 1<<20, 64)
	mustSeedFile(t, store, "image", patternBytes(128))
	if _, err := guard.Enable("image", "key-missing", 4096, []byte("salt")); !errors.Is(err, impl.ErrUntrustedSigner) {
		t.Fatalf("Enable error = %v, want ErrUntrustedSigner", err)
	}
	if _, ok := guard.Descriptor("image"); ok {
		t.Fatal("rejected enable left a descriptor behind")
	}
	if stats := guard.Stats(); stats.Files != 0 {
		t.Fatalf("stats = %+v, want no files", stats)
	}
}

func TestTrustedKeyLifecycle(t *testing.T) {
	guard, _ := newVerityGuard(4096, 1<<20, 64)
	mustTrustKey(t, guard, "key-a")
	if err := guard.AddTrustedKey("key-a"); !errors.Is(err, impl.ErrKeyExists) {
		t.Fatalf("duplicate key error = %v, want ErrKeyExists", err)
	}
	if err := guard.RemoveTrustedKey("key-missing"); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("unknown key error = %v, want ErrKeyUnknown", err)
	}
	if err := guard.RemoveTrustedKey("key-a"); err != nil {
		t.Fatalf("RemoveTrustedKey failed: %v", err)
	}
	if stats := guard.Stats(); stats.TrustedKeys != 0 {
		t.Fatalf("stats after removal = %+v, want no trusted keys", stats)
	}
}

func TestEnableProducesDescriptor(t *testing.T) {
	guard, store := newVerityGuard(4096, 1<<20, 64)
	data := patternBytes(5000)
	salt := []byte("0123456789abcdef")
	mustSeedFile(t, store, "image", data)
	mustTrustKey(t, guard, "key-a")
	descriptor := mustEnable(t, guard, "image", "key-a", 4096, salt)
	if descriptor.FileID != "image" || descriptor.SignerKey != "key-a" {
		t.Fatalf("descriptor identity = %+v", descriptor)
	}
	if descriptor.BlockSize != 4096 || descriptor.Size != len(data) || descriptor.Algorithm != "sha256" {
		t.Fatalf("descriptor = %+v, want block 4096 and size %d", descriptor, len(data))
	}
	if !bytes.Equal(descriptor.Salt, salt) || len(descriptor.Root) != 32 {
		t.Fatalf("descriptor salt/root = %x/%x", descriptor.Salt, descriptor.Root)
	}
	status, ok := guard.FileStatus("image")
	if !ok || !status.Enabled || status.Isolated || status.Blocks != 2 || status.Size != len(data) {
		t.Fatalf("status = %+v/%v, want an enabled two-block file", status, ok)
	}
}

func TestEnableIsIrreversible(t *testing.T) {
	guard, store := newVerityGuard(4096, 1<<20, 64)
	mustSeedFile(t, store, "image", patternBytes(1024))
	mustTrustKey(t, guard, "key-a")
	first := mustEnable(t, guard, "image", "key-a", 4096, []byte("first-salt"))
	if _, err := guard.Enable("image", "key-a", 1024, []byte("second-salt")); !errors.Is(err, impl.ErrAlreadyEnabled) {
		t.Fatalf("second enable error = %v, want ErrAlreadyEnabled", err)
	}
	again, ok := guard.Descriptor("image")
	if !ok || again.BlockSize != first.BlockSize || !bytes.Equal(again.Salt, first.Salt) || !bytes.Equal(again.Root, first.Root) {
		t.Fatalf("descriptor after second enable = %+v, want the first descriptor", again)
	}
}

func TestReadReturnsExactBytes(t *testing.T) {
	guard, store := newVerityGuard(4096, 1<<20, 64)
	data := patternBytes(5000)
	mustSeedFile(t, store, "image", data)
	mustTrustKey(t, guard, "key-a")
	mustEnable(t, guard, "image", "key-a", 4096, []byte("salt-a"))
	if got := mustRead(t, guard, "image", 0, len(data)); !bytes.Equal(got, data) {
		t.Fatalf("full read = %x, want %x", got, data)
	}
	if got := mustRead(t, guard, "image", 4000, 500); !bytes.Equal(got, data[4000:4500]) {
		t.Fatalf("partial read = %x, want %x", got, data[4000:4500])
	}

	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := guard.ReadFile("image", 0, len(data))
			if err != nil || !bytes.Equal(got, data) {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent read failed: %v", err)
	}
}

func TestReadRejectsBadRange(t *testing.T) {
	guard, store := newVerityGuard(4096, 1<<20, 64)
	data := patternBytes(5000)
	mustSeedFile(t, store, "image", data)
	mustTrustKey(t, guard, "key-a")
	mustEnable(t, guard, "image", "key-a", 4096, []byte("salt-a"))
	cases := [][2]int{{-1, 10}, {0, -1}, {5000, 1}, {4999, 2}}
	for _, item := range cases {
		if _, err := guard.ReadFile("image", item[0], item[1]); !errors.Is(err, impl.ErrBadRange) {
			t.Fatalf("ReadFile(%d, %d) error = %v, want ErrBadRange", item[0], item[1], err)
		}
	}
}

func TestTamperedMiddleBlockIsIsolated(t *testing.T) {
	guard, store := newVerityGuard(4096, 1<<20, 64)
	data := patternBytes(3 * 4096)
	mustSeedFile(t, store, "image", data)
	mustTrustKey(t, guard, "key-a")
	mustEnable(t, guard, "image", "key-a", 4096, []byte("salt-a"))
	if err := store.Patch("image", 5000, []byte{0xde, 0xad}); err != nil {
		t.Fatalf("Patch failed: %v", err)
	}
	out, err := guard.ReadFile("image", 0, len(data))
	if !errors.Is(err, impl.ErrIntegrityMismatch) {
		t.Fatalf("ReadFile error = %v, want ErrIntegrityMismatch", err)
	}
	if len(out) != 0 {
		t.Fatalf("mismatched read returned %d bytes, want none", len(out))
	}
	status, ok := guard.FileStatus("image")
	if !ok || !status.Isolated {
		t.Fatalf("status = %+v/%v, want an isolated file", status, ok)
	}
}

func TestIsolatedFileStaysIsolated(t *testing.T) {
	guard, store := newVerityGuard(4096, 1<<20, 64)
	data := patternBytes(2 * 4096)
	mustSeedFile(t, store, "image", data)
	mustTrustKey(t, guard, "key-a")
	mustEnable(t, guard, "image", "key-a", 4096, []byte("salt-a"))
	if err := store.Patch("image", 100, []byte{0xaa}); err != nil {
		t.Fatalf("Patch failed: %v", err)
	}
	if _, err := guard.ReadFile("image", 0, len(data)); !errors.Is(err, impl.ErrIntegrityMismatch) {
		t.Fatalf("tampered read error = %v, want ErrIntegrityMismatch", err)
	}
	if err := store.Patch("image", 100, data[100:101]); err != nil {
		t.Fatalf("restore patch failed: %v", err)
	}
	if _, err := guard.ReadFile("image", 0, len(data)); !errors.Is(err, impl.ErrFileIsolated) {
		t.Fatalf("read after repair error = %v, want ErrFileIsolated", err)
	}
}

func TestTamperedTailBlockIsRejected(t *testing.T) {
	guard, store := newVerityGuard(4096, 1<<20, 64)
	data := patternBytes(2*4096 + 100)
	mustSeedFile(t, store, "image", data)
	mustTrustKey(t, guard, "key-a")
	mustEnable(t, guard, "image", "key-a", 4096, []byte("salt-a"))
	if err := store.Patch("image", len(data)-1, []byte{data[len(data)-1] ^ 0xff}); err != nil {
		t.Fatalf("tail patch failed: %v", err)
	}
	out, err := guard.ReadFile("image", 0, len(data))
	if !errors.Is(err, impl.ErrIntegrityMismatch) || len(out) != 0 {
		t.Fatalf("tail read = %d bytes/%v, want no data and ErrIntegrityMismatch", len(out), err)
	}
}

func TestBlockSizeValidation(t *testing.T) {
	guard, store := newVerityGuard(4096, 1<<20, 64)
	mustSeedFile(t, store, "image", patternBytes(1024))
	mustTrustKey(t, guard, "key-a")
	if _, err := guard.Enable("image", "key-a", 3000, []byte("salt")); !errors.Is(err, impl.ErrBadBlockSize) {
		t.Fatalf("non-power block size error = %v, want ErrBadBlockSize", err)
	}
	if _, err := guard.Enable("image", "key-a", 8192, []byte("salt")); !errors.Is(err, impl.ErrBadBlockSize) {
		t.Fatalf("oversized block error = %v, want ErrBadBlockSize", err)
	}
	if _, ok := guard.Descriptor("image"); ok {
		t.Fatal("rejected block size left a descriptor behind")
	}
}

func TestFileTooLargeIsRejected(t *testing.T) {
	guard, store := newVerityGuard(4096, 1024, 64)
	mustSeedFile(t, store, "image", patternBytes(2048))
	mustTrustKey(t, guard, "key-a")
	if _, err := guard.Enable("image", "key-a", 4096, []byte("salt")); !errors.Is(err, impl.ErrFileTooLarge) {
		t.Fatalf("Enable error = %v, want ErrFileTooLarge", err)
	}
	if _, ok := guard.Descriptor("image"); ok {
		t.Fatal("oversized file left a descriptor behind")
	}
}

func TestUnknownFileAndNotEnabledReads(t *testing.T) {
	guard, store := newVerityGuard(4096, 1<<20, 64)
	if _, err := guard.ReadFile("missing", 0, 1); !errors.Is(err, impl.ErrFileNotFound) {
		t.Fatalf("unknown file error = %v, want ErrFileNotFound", err)
	}
	mustSeedFile(t, store, "plain", patternBytes(64))
	if _, err := guard.ReadFile("plain", 0, 10); !errors.Is(err, impl.ErrNotEnabled) {
		t.Fatalf("not-enabled read error = %v, want ErrNotEnabled", err)
	}
}

func TestAppendBeforeEnableParticipatesInRoot(t *testing.T) {
	guard, store := newVerityGuard(4096, 1<<20, 64)
	mustSeedFile(t, store, "image", []byte("abc"))
	mustTrustKey(t, guard, "key-a")
	if err := guard.AppendFile("image", []byte("def")); err != nil {
		t.Fatalf("AppendFile failed: %v", err)
	}
	descriptor := mustEnable(t, guard, "image", "key-a", 4096, []byte("salt-a"))
	if descriptor.Size != 6 {
		t.Fatalf("descriptor size = %d, want 6", descriptor.Size)
	}
	if got := mustRead(t, guard, "image", 0, 6); string(got) != "abcdef" {
		t.Fatalf("read = %q, want %q", got, "abcdef")
	}
}

func TestSnapshotRestorePreservesGuardState(t *testing.T) {
	guard, store := newVerityGuard(4096, 1<<20, 64)
	mustTrustKey(t, guard, "key-a")
	first := patternBytes(3000)
	second := patternBytes(2000)
	mustSeedFile(t, store, "first", first)
	mustSeedFile(t, store, "second", second)
	firstDescriptor := mustEnable(t, guard, "first", "key-a", 4096, []byte("salt-one"))
	mustEnable(t, guard, "second", "key-a", 1024, []byte("salt-two"))
	if err := store.Patch("second", 0, []byte{0xff}); err != nil {
		t.Fatalf("Patch failed: %v", err)
	}
	if _, err := guard.ReadFile("second", 0, len(second)); !errors.Is(err, impl.ErrIntegrityMismatch) {
		t.Fatalf("tampered read error = %v, want ErrIntegrityMismatch", err)
	}
	data, err := guard.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewFsVerityRootGuard(guard.Config(), store)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	descriptor, ok := restored.Descriptor("first")
	if !ok || descriptor.BlockSize != firstDescriptor.BlockSize || !bytes.Equal(descriptor.Root, firstDescriptor.Root) {
		t.Fatalf("restored descriptor = %+v/%v", descriptor, ok)
	}
	if got := mustRead(t, restored, "first", 0, len(first)); !bytes.Equal(got, first) {
		t.Fatalf("read after restore = %x, want %x", got, first)
	}
	if _, err := restored.ReadFile("second", 0, len(second)); !errors.Is(err, impl.ErrFileIsolated) {
		t.Fatalf("isolated read after restore error = %v, want ErrFileIsolated", err)
	}
	mustTrustKey(t, restored, "key-b")
	mustSeedFile(t, store, "third", patternBytes(64))
	mustEnable(t, restored, "third", "key-b", 1024, []byte("salt-three"))
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	guard, store := newVerityGuard(4096, 1<<20, 64)
	data := patternBytes(512)
	mustSeedFile(t, store, "image", data)
	mustTrustKey(t, guard, "key-a")
	descriptor := mustEnable(t, guard, "image", "key-a", 1024, []byte("salt-a"))
	for _, payload := range [][]byte{nil, []byte("broken")} {
		if err := guard.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", payload, err)
		}
	}
	again, ok := guard.Descriptor("image")
	if !ok || !bytes.Equal(again.Root, descriptor.Root) {
		t.Fatalf("descriptor after bad restore = %+v/%v", again, ok)
	}
	if got := mustRead(t, guard, "image", 0, len(data)); !bytes.Equal(got, data) {
		t.Fatalf("read after bad restore = %x, want %x", got, data)
	}
}
