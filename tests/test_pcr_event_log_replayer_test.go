package task

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-sys-02"
)

func newPcrReplayer(maxEvents, maxDigestBytes int) *impl.PcrEventLogReplayer {
	return impl.NewPcrEventLogReplayer(impl.PcrReplayConfig{
		MaxEvents:      maxEvents,
		MaxDigestBytes: maxDigestBytes,
	})
}

func pcrDigest(seed string) []byte {
	sum := sha256.Sum256([]byte(seed))
	out := make([]byte, len(sum))
	copy(out, sum[:])
	return out
}

func pcrChain(digests ...[]byte) []byte {
	current := make([]byte, sha256.Size)
	for _, digest := range digests {
		buffer := make([]byte, 0, len(current)+len(digest))
		buffer = append(buffer, current...)
		buffer = append(buffer, digest...)
		sum := sha256.Sum256(buffer)
		current = append([]byte(nil), sum[:]...)
	}
	return current
}

func pcrEvent(index, sequence int, eventType string, digest []byte) impl.PcrEvent {
	return impl.PcrEvent{
		Index:    index,
		Sequence: sequence,
		Type:     eventType,
		Digest:   append([]byte(nil), digest...),
	}
}

func mustLoadPcr(t *testing.T, r *impl.PcrEventLogReplayer, entries ...impl.PcrEvent) {
	t.Helper()
	if err := r.LoadLog(entries); err != nil {
		t.Fatalf("LoadLog failed: %v", err)
	}
}

func mustShadow(t *testing.T, r *impl.PcrEventLogReplayer, index int) []byte {
	t.Helper()
	value, ok := r.Shadow(index)
	if !ok {
		t.Fatalf("Shadow(%d) reported no value", index)
	}
	return value
}

func pcrReport(t *testing.T, r *impl.PcrEventLogReplayer, index int) []impl.PcrReport {
	t.Helper()
	return []impl.PcrReport{{Index: index, Digest: mustShadow(t, r, index)}}
}

func TestLoadLogComputesDeterministicShadow(t *testing.T) {
	r := newPcrReplayer(16, 64)
	first := pcrDigest("first")
	second := pcrDigest("second")
	mustLoadPcr(t, r,
		pcrEvent(0, 1, "call", first),
		pcrEvent(0, 2, "app", second),
	)
	want := pcrChain(first, second)
	got := mustShadow(t, r, 0)
	if !bytes.Equal(got, want) {
		t.Fatalf("shadow = %x, want %x", got, want)
	}
	stats := r.Stats()
	if !stats.Loaded || stats.Events != 2 || stats.Indices != 1 || stats.Untrusted {
		t.Fatalf("stats = %+v, want a loaded log with two events on one index", stats)
	}
	if r.EventCount(0) != 2 {
		t.Fatalf("EventCount(0) = %d, want 2", r.EventCount(0))
	}
}

func TestInterleavedIndicesKeepSeparateShadows(t *testing.T) {
	r := newPcrReplayer(16, 64)
	d0a := pcrDigest("zero-a")
	d0b := pcrDigest("zero-b")
	d1a := pcrDigest("one-a")
	d1b := pcrDigest("one-b")
	mustLoadPcr(t, r,
		pcrEvent(0, 1, "call", d0a),
		pcrEvent(1, 1, "call", d1a),
		pcrEvent(0, 2, "call", d0b),
		pcrEvent(1, 2, "call", d1b),
	)
	if got, want := mustShadow(t, r, 0), pcrChain(d0a, d0b); !bytes.Equal(got, want) {
		t.Fatalf("index 0 shadow = %x, want %x", got, want)
	}
	if got, want := mustShadow(t, r, 1), pcrChain(d1a, d1b); !bytes.Equal(got, want) {
		t.Fatalf("index 1 shadow = %x, want %x", got, want)
	}
	if stats := r.Stats(); stats.Indices != 2 || stats.Events != 4 {
		t.Fatalf("stats = %+v, want two indices and four events", stats)
	}
}

func TestSequenceGapMakesWholeLogUntrusted(t *testing.T) {
	r := newPcrReplayer(16, 64)
	err := r.LoadLog([]impl.PcrEvent{
		pcrEvent(0, 1, "call", pcrDigest("a")),
		pcrEvent(0, 3, "call", pcrDigest("b")),
	})
	if !errors.Is(err, impl.ErrSequenceGap) {
		t.Fatalf("LoadLog error = %v, want ErrSequenceGap", err)
	}
	verdict, verifyErr := r.VerifyReport(nil)
	if !errors.Is(verifyErr, impl.ErrLogUntrusted) || verdict.Trusted {
		t.Fatalf("VerifyReport = %+v/%v, want untrusted without a verdict", verdict, verifyErr)
	}
	if _, ok := r.Shadow(0); ok {
		t.Fatal("a rejected log still exposes a shadow register")
	}
	if !r.Stats().Untrusted {
		t.Fatal("stats do not report the untrusted state")
	}
}

func TestTruncatedLogStartingAboveOneIsRejected(t *testing.T) {
	r := newPcrReplayer(16, 64)
	err := r.LoadLog([]impl.PcrEvent{pcrEvent(2, 2, "call", pcrDigest("tail"))})
	if !errors.Is(err, impl.ErrSequenceGap) {
		t.Fatalf("LoadLog error = %v, want ErrSequenceGap", err)
	}
	if !r.Stats().Untrusted {
		t.Fatal("truncated log did not enter the untrusted state")
	}
}

func TestSeparatorAdvancesStageWithoutExtending(t *testing.T) {
	r := newPcrReplayer(16, 64)
	first := pcrDigest("first")
	second := pcrDigest("second")
	mustLoadPcr(t, r,
		pcrEvent(0, 1, "call", first),
		pcrEvent(0, 2, "separator", nil),
		pcrEvent(0, 3, "app", second),
	)
	stage, ok := r.Stage(0)
	if !ok || stage != 2 {
		t.Fatalf("Stage(0) = %d/%v, want stage 2", stage, ok)
	}
	if got, want := mustShadow(t, r, 0), pcrChain(first, second); !bytes.Equal(got, want) {
		t.Fatalf("shadow = %x, want %x", got, want)
	}
	if r.EventCount(0) != 2 {
		t.Fatalf("EventCount(0) = %d, want 2", r.EventCount(0))
	}
	stats := r.Stats()
	if stats.Events != 2 || stats.Separators != 1 || stats.Indices != 1 {
		t.Fatalf("stats = %+v, want two events and one separator", stats)
	}
}

func TestDigestOverLimitIsRejected(t *testing.T) {
	r := newPcrReplayer(16, 4)
	err := r.LoadLog([]impl.PcrEvent{pcrEvent(0, 1, "call", []byte{1, 2, 3, 4, 5})})
	if !errors.Is(err, impl.ErrDigestTooLong) {
		t.Fatalf("LoadLog error = %v, want ErrDigestTooLong", err)
	}
	if !r.Stats().Untrusted {
		t.Fatal("over-long digest did not make the log untrusted")
	}
}

func TestEventLimitIsRejected(t *testing.T) {
	r := newPcrReplayer(2, 64)
	err := r.LoadLog([]impl.PcrEvent{
		pcrEvent(0, 1, "call", pcrDigest("a")),
		pcrEvent(0, 2, "call", pcrDigest("b")),
		pcrEvent(1, 1, "call", pcrDigest("c")),
	})
	if !errors.Is(err, impl.ErrEventLimit) {
		t.Fatalf("LoadLog error = %v, want ErrEventLimit", err)
	}
	if _, ok := r.Shadow(0); ok {
		t.Fatal("rejected log left a shadow register behind")
	}
}

func TestIndexOutsideRangeIsRejected(t *testing.T) {
	r := newPcrReplayer(16, 64)
	err := r.LoadLog([]impl.PcrEvent{pcrEvent(24, 1, "call", pcrDigest("out"))})
	if !errors.Is(err, impl.ErrIndexRange) {
		t.Fatalf("LoadLog error = %v, want ErrIndexRange", err)
	}
	if !r.Stats().Untrusted {
		t.Fatal("out-of-range index did not make the log untrusted")
	}
}

func TestVerifyAcceptsMatchingReport(t *testing.T) {
	r := newPcrReplayer(16, 64)
	first := pcrDigest("first")
	second := pcrDigest("second")
	mustLoadPcr(t, r,
		pcrEvent(0, 1, "call", first),
		pcrEvent(0, 2, "app", second),
	)
	report := pcrReport(t, r, 0)
	verdict, err := r.VerifyReport(report)
	if err != nil || !verdict.Trusted {
		t.Fatalf("VerifyReport = %+v/%v, want a trusted verdict", verdict, err)
	}
	if verdict.Compared != 1 || verdict.Events != 2 {
		t.Fatalf("verdict = %+v, want one compared register and two events", verdict)
	}

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			concurrent, verifyErr := r.VerifyReport(report)
			if verifyErr != nil || !concurrent.Trusted {
				errs <- verifyErr
			}
		}()
	}
	wg.Wait()
	close(errs)
	for verifyErr := range errs {
		t.Fatalf("concurrent VerifyReport failed: %v", verifyErr)
	}
}

func TestVerifyRejectsTamperedReport(t *testing.T) {
	r := newPcrReplayer(16, 64)
	mustLoadPcr(t, r, pcrEvent(0, 1, "call", pcrDigest("first")))
	report := pcrReport(t, r, 0)
	report[0].Digest[0] ^= 0xff
	verdict, err := r.VerifyReport(report)
	if !errors.Is(err, impl.ErrDigestMismatch) || verdict.Trusted {
		t.Fatalf("VerifyReport = %+v/%v, want a mismatch", verdict, err)
	}
	if verdict.Compared != 0 {
		t.Fatalf("verdict compared = %d, want no partial conclusion", verdict.Compared)
	}
}

func TestVerifyRejectsDuplicateReportIndex(t *testing.T) {
	r := newPcrReplayer(16, 64)
	mustLoadPcr(t, r, pcrEvent(0, 1, "call", pcrDigest("first")))
	digest := mustShadow(t, r, 0)
	_, err := r.VerifyReport([]impl.PcrReport{
		{Index: 0, Digest: digest},
		{Index: 0, Digest: digest},
	})
	if !errors.Is(err, impl.ErrBadReport) {
		t.Fatalf("VerifyReport error = %v, want ErrBadReport", err)
	}
}

func TestVerifyRequiresLoadedLog(t *testing.T) {
	r := newPcrReplayer(16, 64)
	_, err := r.VerifyReport([]impl.PcrReport{{Index: 0, Digest: pcrDigest("none")}})
	if !errors.Is(err, impl.ErrNoLog) {
		t.Fatalf("VerifyReport error = %v, want ErrNoLog", err)
	}
}

func TestVerifyRejectsReportIndexWithoutEvents(t *testing.T) {
	r := newPcrReplayer(16, 64)
	mustLoadPcr(t, r, pcrEvent(0, 1, "call", pcrDigest("first")))
	digest := mustShadow(t, r, 0)
	_, err := r.VerifyReport([]impl.PcrReport{
		{Index: 0, Digest: digest},
		{Index: 5, Digest: pcrDigest("extra")},
	})
	if !errors.Is(err, impl.ErrDigestMismatch) {
		t.Fatalf("VerifyReport error = %v, want ErrDigestMismatch", err)
	}
}

func TestSnapshotRestorePreservesReplayState(t *testing.T) {
	r := newPcrReplayer(16, 64)
	first := pcrDigest("first")
	second := pcrDigest("second")
	mustLoadPcr(t, r,
		pcrEvent(0, 1, "call", first),
		pcrEvent(0, 2, "separator", nil),
		pcrEvent(0, 3, "app", second),
	)
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPcrReplayer(16, 64)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got, want := mustShadow(t, restored, 0), mustShadow(t, r, 0); !bytes.Equal(got, want) {
		t.Fatalf("restored shadow = %x, want %x", got, want)
	}
	stage, ok := restored.Stage(0)
	if !ok || stage != 2 {
		t.Fatalf("restored stage = %d/%v, want 2", stage, ok)
	}
	verdict, err := restored.VerifyReport([]impl.PcrReport{{Index: 0, Digest: mustShadow(t, restored, 0)}})
	if err != nil || !verdict.Trusted {
		t.Fatalf("VerifyReport after restore = %+v/%v, want trusted", verdict, err)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	r := newPcrReplayer(16, 64)
	first := pcrDigest("first")
	mustLoadPcr(t, r, pcrEvent(0, 1, "call", first))
	before := mustShadow(t, r, 0)
	for _, payload := range [][]byte{nil, []byte("not-a-snapshot")} {
		if err := r.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", payload, err)
		}
	}
	if got := mustShadow(t, r, 0); !bytes.Equal(got, before) {
		t.Fatalf("shadow after bad restore = %x, want %x", got, before)
	}
	verdict, err := r.VerifyReport([]impl.PcrReport{{Index: 0, Digest: before}})
	if err != nil || !verdict.Trusted {
		t.Fatalf("VerifyReport after bad restore = %+v/%v, want trusted", verdict, err)
	}
}
