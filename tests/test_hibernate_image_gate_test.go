package task

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-sys-10"
)

var (
	hibernateKeyOne = []byte("hibernate-key-one")
	hibernateKeyTwo = []byte("hibernate-key-two")
)

func imageDigest(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

func imageSigningBytes(header impl.ImageHeader) []byte {
	return []byte(fmt.Sprintf("%s\n%s\n%s\n%s\n%d\n%s",
		header.ImageID,
		header.BuildID,
		header.KernelCmdline,
		header.DeviceID,
		header.PayloadLength,
		header.MemoryDigest,
	))
}

func imageSign(material []byte, header impl.ImageHeader) []byte {
	mac := hmac.New(sha256.New, material)
	mac.Write(imageSigningBytes(header))
	return mac.Sum(nil)
}

func imageHeader(imageID, deviceID string, payload []byte) impl.ImageHeader {
	header := impl.ImageHeader{
		ImageID:       imageID,
		BuildID:       "build-one",
		KernelCmdline: "root=/dev/sda1 quiet",
		DeviceID:      deviceID,
		PayloadLength: len(payload),
		MemoryDigest:  imageDigest(payload),
	}
	header.Signature = imageSign(hibernateKeyOne, header)
	return header
}

func newImageGate() *impl.HibernateImageGate {
	return impl.NewHibernateImageGate(impl.HibernateConfig{MaxImageBytes: 1 << 20})
}

func registerImageKey(t *testing.T, g *impl.HibernateImageGate, generation int, material []byte) {
	t.Helper()
	if err := g.RegisterKey(impl.TrustKey{Generation: generation, Material: material}); err != nil {
		t.Fatalf("RegisterKey(%d) failed: %v", generation, err)
	}
}

func submitImage(t *testing.T, g *impl.HibernateImageGate, header impl.ImageHeader) impl.PendingImage {
	t.Helper()
	pending, err := g.Submit(header)
	if err != nil {
		t.Fatalf("Submit(%q) failed: %v", header.ImageID, err)
	}
	return pending
}

func matchingDevice(deviceID string) impl.DeviceInfo {
	return impl.DeviceInfo{
		DeviceID:      deviceID,
		BuildID:       "build-one",
		KernelCmdline: "root=/dev/sda1 quiet",
	}
}

func TestRegisterKeyRequiresSequentialGenerations(t *testing.T) {
	g := newImageGate()
	header := imageHeader("img-1", "dev-a", []byte("payload"))
	if _, err := g.Submit(header); !errors.Is(err, impl.ErrNoTrustKey) {
		t.Fatalf("submit without key error = %v, want ErrNoTrustKey", err)
	}
	if err := g.RegisterKey(impl.TrustKey{Generation: 0, Material: hibernateKeyOne}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero generation error = %v, want ErrInvalidRequest", err)
	}
	if err := g.RegisterKey(impl.TrustKey{Generation: 2, Material: hibernateKeyOne}); !errors.Is(err, impl.ErrKeyGeneration) {
		t.Fatalf("skipped first generation error = %v, want ErrKeyGeneration", err)
	}
	registerImageKey(t, g, 1, hibernateKeyOne)
	if g.KeyGeneration() != 1 {
		t.Fatalf("key generation = %d, want 1", g.KeyGeneration())
	}
	if err := g.RegisterKey(impl.TrustKey{Generation: 3, Material: hibernateKeyTwo}); !errors.Is(err, impl.ErrKeyGeneration) {
		t.Fatalf("skipped second generation error = %v, want ErrKeyGeneration", err)
	}
	if err := g.RegisterKey(impl.TrustKey{Generation: 1, Material: hibernateKeyTwo}); !errors.Is(err, impl.ErrKeyGeneration) {
		t.Fatalf("duplicate generation error = %v, want ErrKeyGeneration", err)
	}
	registerImageKey(t, g, 2, hibernateKeyTwo)
	if stats := g.Stats(); stats.Keys != 2 {
		t.Fatalf("key count = %d, want 2", stats.Keys)
	}
}

func TestSubmitValidatesHeader(t *testing.T) {
	g := newImageGate()
	registerImageKey(t, g, 1, hibernateKeyOne)
	header := imageHeader("img-1", "dev-a", []byte("payload"))
	header.ImageID = ""
	if _, err := g.Submit(header); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank image id error = %v, want ErrInvalidRequest", err)
	}
	header = imageHeader("img-1", "dev-a", []byte("payload"))
	header.PayloadLength = -1
	if _, err := g.Submit(header); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative length error = %v, want ErrInvalidRequest", err)
	}
	header = imageHeader("img-1", "dev-a", []byte("payload"))
	header.PayloadLength = (1 << 20) + 1
	header.Signature = imageSign(hibernateKeyOne, header)
	if _, err := g.Submit(header); !errors.Is(err, impl.ErrImageTooLarge) {
		t.Fatalf("oversized image error = %v, want ErrImageTooLarge", err)
	}
	if stats := g.Stats(); stats.Pending != 0 {
		t.Fatalf("pending after rejected submits = %d, want 0", stats.Pending)
	}
}

func TestSubmitRejectsDuplicateImageAndDevice(t *testing.T) {
	g := newImageGate()
	registerImageKey(t, g, 1, hibernateKeyOne)
	submitImage(t, g, imageHeader("img-1", "dev-a", []byte("payload")))
	if _, err := g.Submit(imageHeader("img-1", "dev-b", []byte("payload"))); !errors.Is(err, impl.ErrImageExists) {
		t.Fatalf("duplicate image error = %v, want ErrImageExists", err)
	}
	if _, err := g.Submit(imageHeader("img-2", "dev-a", []byte("payload"))); !errors.Is(err, impl.ErrDeviceBusy) {
		t.Fatalf("busy device error = %v, want ErrDeviceBusy", err)
	}
	second := submitImage(t, g, imageHeader("img-2", "dev-b", []byte("payload")))
	if second.KeyGeneration != 1 {
		t.Fatalf("pending key generation = %d, want 1", second.KeyGeneration)
	}
	if stats := g.Stats(); stats.Pending != 2 {
		t.Fatalf("pending images = %d, want 2", stats.Pending)
	}
}

func TestRestoreSucceedsWithMatchingImage(t *testing.T) {
	g := newImageGate()
	registerImageKey(t, g, 1, hibernateKeyOne)
	payload := []byte("sealed memory image")
	submitImage(t, g, imageHeader("img-1", "dev-a", payload))
	decision, err := g.Restore("img-1", payload, matchingDevice("dev-a"))
	if err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if decision.Status != "restored" || decision.Discarded || decision.KeyGeneration != 1 {
		t.Fatalf("decision = %+v, want a restored image at generation 1", decision)
	}
	if _, ok := g.Lookup("img-1"); ok {
		t.Fatal("restored image is still pending")
	}
	if stats := g.Stats(); stats.Restored != 1 || stats.Pending != 0 {
		t.Fatalf("stats = %+v, want one restored image", stats)
	}
}

func TestRestoreRejectsTamperedPayload(t *testing.T) {
	g := newImageGate()
	registerImageKey(t, g, 1, hibernateKeyOne)
	payload := []byte("sealed memory image")
	submitImage(t, g, imageHeader("img-1", "dev-a", payload))
	tampered := append([]byte{}, payload...)
	tampered[len(tampered)-1] ^= 0xff
	decision, err := g.Restore("img-1", tampered, matchingDevice("dev-a"))
	if !errors.Is(err, impl.ErrImageRejected) {
		t.Fatalf("tampered restore error = %v, want ErrImageRejected", err)
	}
	if !decision.Discarded || decision.Status != "discarded" {
		t.Fatalf("tampered decision = %+v, want a discarded image", decision)
	}
	if _, ok := g.Tombstone("img-1"); !ok {
		t.Fatal("tampered image did not leave a tombstone")
	}
	if stats := g.Stats(); stats.Discarded != 1 || stats.Tombstones != 1 || stats.Pending != 0 {
		t.Fatalf("stats after tampered restore = %+v, want one discarded image", stats)
	}
}

func TestRestoreRejectsBadSignature(t *testing.T) {
	g := newImageGate()
	registerImageKey(t, g, 1, hibernateKeyOne)
	payload := []byte("sealed memory image")
	header := imageHeader("img-1", "dev-a", payload)
	header.Signature[0] ^= 0xff
	submitImage(t, g, header)
	if _, err := g.Restore("img-1", payload, matchingDevice("dev-a")); !errors.Is(err, impl.ErrImageRejected) {
		t.Fatalf("bad signature restore error = %v, want ErrImageRejected", err)
	}
	if _, ok := g.Tombstone("img-1"); !ok {
		t.Fatal("bad signature did not leave a tombstone")
	}
}

func TestRestoreRejectsOldKeyGeneration(t *testing.T) {
	g := newImageGate()
	registerImageKey(t, g, 1, hibernateKeyOne)
	payload := []byte("sealed memory image")
	submitImage(t, g, imageHeader("img-1", "dev-a", payload))
	registerImageKey(t, g, 2, hibernateKeyTwo)
	if _, err := g.Restore("img-1", payload, matchingDevice("dev-a")); !errors.Is(err, impl.ErrImageRejected) {
		t.Fatalf("old key restore error = %v, want ErrImageRejected", err)
	}
	if stats := g.Stats(); stats.Discarded != 1 {
		t.Fatalf("discarded count = %d, want 1", stats.Discarded)
	}
}

func TestRestoreRejectsBuildAndDeviceMismatch(t *testing.T) {
	g := newImageGate()
	registerImageKey(t, g, 1, hibernateKeyOne)
	payload := []byte("sealed memory image")
	submitImage(t, g, imageHeader("img-1", "dev-a", payload))
	device := matchingDevice("dev-a")
	device.BuildID = "build-two"
	if _, err := g.Restore("img-1", payload, device); !errors.Is(err, impl.ErrImageRejected) {
		t.Fatalf("build mismatch restore error = %v, want ErrImageRejected", err)
	}
	submitImage(t, g, imageHeader("img-2", "dev-b", payload))
	device = matchingDevice("dev-c")
	if _, err := g.Restore("img-2", payload, device); !errors.Is(err, impl.ErrImageRejected) {
		t.Fatalf("device mismatch restore error = %v, want ErrImageRejected", err)
	}
}

func TestRestoreRejectsLengthMismatch(t *testing.T) {
	g := newImageGate()
	registerImageKey(t, g, 1, hibernateKeyOne)
	payload := []byte("sealed memory image")
	header := imageHeader("img-1", "dev-a", payload)
	header.PayloadLength = len(payload) + 1
	header.Signature = imageSign(hibernateKeyOne, header)
	submitImage(t, g, header)
	if _, err := g.Restore("img-1", payload, matchingDevice("dev-a")); !errors.Is(err, impl.ErrImageRejected) {
		t.Fatalf("length mismatch restore error = %v, want ErrImageRejected", err)
	}
}

func TestRestoreUnknownImage(t *testing.T) {
	g := newImageGate()
	registerImageKey(t, g, 1, hibernateKeyOne)
	if _, err := g.Restore("img-missing", []byte("payload"), matchingDevice("dev-a")); !errors.Is(err, impl.ErrImageNotFound) {
		t.Fatalf("unknown image restore error = %v, want ErrImageNotFound", err)
	}
	if err := g.RestoreState(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil state restore error = %v, want ErrBadSnapshot", err)
	}
}

func TestTombstoneRecordRetainsFailure(t *testing.T) {
	g := newImageGate()
	registerImageKey(t, g, 1, hibernateKeyOne)
	payload := []byte("sealed memory image")
	submitImage(t, g, imageHeader("img-1", "dev-a", payload))
	if _, err := g.Restore("img-1", []byte("different"), matchingDevice("dev-a")); !errors.Is(err, impl.ErrImageRejected) {
		t.Fatalf("restore error = %v, want ErrImageRejected", err)
	}
	record, ok := g.Tombstone("img-1")
	if !ok {
		t.Fatal("missing tombstone record")
	}
	if record.ImageID != "img-1" || record.BuildID != "build-one" || record.DeviceID != "dev-a" {
		t.Fatalf("tombstone record = %+v, want the submitted identity", record)
	}
	if record.KeyGeneration != 1 || record.Reason == "" {
		t.Fatalf("tombstone generation/reason = %d/%q, want generation 1 and a reason", record.KeyGeneration, record.Reason)
	}
	if _, ok := g.Tombstone("img-missing"); ok {
		t.Fatal("unknown image reported a tombstone")
	}
}

func TestStatsAcrossLifecycle(t *testing.T) {
	g := newImageGate()
	registerImageKey(t, g, 1, hibernateKeyOne)
	payload := []byte("sealed memory image")
	submitImage(t, g, imageHeader("img-1", "dev-a", payload))
	if _, err := g.Restore("img-1", payload, matchingDevice("dev-a")); err != nil {
		t.Fatalf("successful restore failed: %v", err)
	}
	submitImage(t, g, imageHeader("img-2", "dev-b", payload))
	if _, err := g.Restore("img-2", []byte("broken"), matchingDevice("dev-b")); !errors.Is(err, impl.ErrImageRejected) {
		t.Fatalf("broken restore error = %v, want ErrImageRejected", err)
	}
	stats := g.Stats()
	if stats.Keys != 1 || stats.Pending != 0 || stats.Restored != 1 || stats.Discarded != 1 || stats.Tombstones != 1 {
		t.Fatalf("stats = %+v, want one key, one restored, one discarded and one tombstone", stats)
	}
}

func TestConcurrentSubmitSameDevice(t *testing.T) {
	g := newImageGate()
	registerImageKey(t, g, 1, hibernateKeyOne)
	payload := []byte("sealed memory image")
	const workers = 16
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			header := imageHeader(fmt.Sprintf("img-%02d", index), "dev-a", payload)
			_, err := g.Submit(header)
			results <- err
		}(i)
	}
	wg.Wait()
	close(results)
	success := 0
	busy := 0
	for err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrDeviceBusy):
			busy++
		default:
			t.Fatalf("concurrent submit error = %v, want nil or ErrDeviceBusy", err)
		}
	}
	if success != 1 || busy != workers-1 {
		t.Fatalf("concurrent submits = %d success/%d busy, want 1/%d", success, busy, workers-1)
	}
	if stats := g.Stats(); stats.Pending != 1 {
		t.Fatalf("pending after concurrent submits = %d, want 1", stats.Pending)
	}
}

func TestSnapshotRestoreStatePreservesPending(t *testing.T) {
	g := newImageGate()
	registerImageKey(t, g, 1, hibernateKeyOne)
	payload := []byte("sealed memory image")
	submitImage(t, g, imageHeader("img-1", "dev-a", payload))
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newImageGate()
	if err := restored.RestoreState(data); err != nil {
		t.Fatalf("RestoreState failed: %v", err)
	}
	if restored.KeyGeneration() != 1 {
		t.Fatalf("restored key generation = %d, want 1", restored.KeyGeneration())
	}
	if _, ok := restored.Lookup("img-1"); !ok {
		t.Fatal("restored gate lost the pending image")
	}
	if _, err := restored.Restore("img-1", payload, matchingDevice("dev-a")); err != nil {
		t.Fatalf("restore after state restore failed: %v", err)
	}
	if stats := restored.Stats(); stats.Restored != 1 {
		t.Fatalf("restored stats = %+v, want one restored image", stats)
	}
}

func TestRestoreStateRejectsMalformedSnapshot(t *testing.T) {
	g := newImageGate()
	registerImageKey(t, g, 1, hibernateKeyOne)
	submitImage(t, g, imageHeader("img-1", "dev-a", []byte("payload")))
	if err := g.RestoreState([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed state restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.RestoreState(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil state restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := g.Lookup("img-1"); !ok {
		t.Fatal("bad state restore removed the pending image")
	}
}
