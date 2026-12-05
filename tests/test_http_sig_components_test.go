package task

import (
	"errors"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-net-10"
)

const sigKeyID = "key-1"
const sigSecret = "secret-1"

func newSig(maxCovered int) *impl.HttpSigComponents {
	return impl.NewHttpSigComponents(impl.SigConfig{MaxCovered: maxCovered})
}

func plainRequest() impl.SignedRequest {
	return impl.SignedRequest{
		Method:    "GET",
		TargetURI: "/v1/items",
		Headers: map[string][]string{
			"content-type": {"application/json"},
			"x-trace":      {"trace-1"},
		},
	}
}

func requestWithBody(g *impl.HttpSigComponents, body []byte) impl.SignedRequest {
	req := plainRequest()
	req.Method = "POST"
	req.Body = body
	req.Headers["content-digest"] = []string{g.Digest(body)}
	return req
}

func mustAddSigKey(t *testing.T, g *impl.HttpSigComponents) {
	t.Helper()
	if err := g.AddKey(sigKeyID, sigSecret); err != nil {
		t.Fatalf("AddKey failed: %v", err)
	}
}

func mustSign(t *testing.T, g *impl.HttpSigComponents, req impl.SignedRequest, covered []string) impl.Signature {
	t.Helper()
	sig, err := g.Sign(sigKeyID, req, covered)
	if err != nil {
		t.Fatalf("Sign(%v) failed: %v", covered, err)
	}
	return sig
}

func TestAddKeyValidatesAndRejectsDuplicates(t *testing.T) {
	g := newSig(4)
	if err := g.AddKey(" ", sigSecret); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("blank key id error = %v, want ErrInvalidKey", err)
	}
	if err := g.AddKey(sigKeyID, " "); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("blank secret error = %v, want ErrInvalidKey", err)
	}
	mustAddSigKey(t, g)
	if err := g.AddKey(sigKeyID, "other-secret"); !errors.Is(err, impl.ErrKeyExists) {
		t.Fatalf("duplicate key error = %v, want ErrKeyExists", err)
	}
	if stats := g.Stats(); stats.Keys != 1 {
		t.Fatalf("keys = %d, want 1", stats.Keys)
	}
	if err := g.RemoveKey("key-ghost"); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("unknown key removal error = %v, want ErrKeyUnknown", err)
	}
	if err := g.RemoveKey(sigKeyID); err != nil {
		t.Fatalf("RemoveKey failed: %v", err)
	}
	if stats := g.Stats(); stats.Keys != 0 {
		t.Fatalf("keys after removal = %d, want 0", stats.Keys)
	}
}

func TestDigestIsDeterministicAndBodySensitive(t *testing.T) {
	g := newSig(4)
	first := g.Digest([]byte("alpha"))
	if first == "" {
		t.Fatal("Digest(alpha) returned an empty value")
	}
	again := g.Digest([]byte("alpha"))
	if again != first {
		t.Fatalf("Digest(alpha) = %q then %q, want a stable value", first, again)
	}
	other := g.Digest([]byte("beta"))
	if other == "" || other == first {
		t.Fatalf("Digest(beta) = %q, want a distinct non-empty value", other)
	}
	if empty := g.Digest(nil); empty == "" {
		t.Fatal("Digest(nil) returned an empty value")
	}
}

func TestBaseStringFollowsCoveredOrder(t *testing.T) {
	g := newSig(4)
	req := plainRequest()
	covered := []string{"@method", "@target-uri", "x-trace"}
	base, err := g.BaseString(req, covered)
	if err != nil {
		t.Fatalf("BaseString failed: %v", err)
	}
	if base == "" {
		t.Fatal("BaseString returned an empty string")
	}
	again, err := g.BaseString(req, covered)
	if err != nil || again != base {
		t.Fatalf("repeated BaseString = %q/%v, want %q", again, err, base)
	}
	methodAt := strings.Index(base, "GET")
	targetAt := strings.Index(base, "/v1/items")
	traceAt := strings.Index(base, "trace-1")
	if methodAt < 0 || targetAt < 0 || traceAt < 0 {
		t.Fatalf("base string %q misses one of the covered components", base)
	}
	if !(methodAt < targetAt && targetAt < traceAt) {
		t.Fatalf("base string order = method %d, target %d, trace %d, want covered order", methodAt, targetAt, traceAt)
	}
}

func TestBaseStringRejectsInvalidCoveredLists(t *testing.T) {
	g := newSig(4)
	req := plainRequest()
	if _, err := g.BaseString(req, nil); !errors.Is(err, impl.ErrCoveredEmpty) {
		t.Fatalf("empty covered list error = %v, want ErrCoveredEmpty", err)
	}
	if _, err := g.BaseString(req, []string{"x-trace", "X-Trace"}); !errors.Is(err, impl.ErrCoveredDuplicate) {
		t.Fatalf("duplicate covered entry error = %v, want ErrCoveredDuplicate", err)
	}
	if _, err := g.BaseString(req, []string{"@foo"}); !errors.Is(err, impl.ErrInvalidComponent) {
		t.Fatalf("unknown derived component error = %v, want ErrInvalidComponent", err)
	}
	if _, err := g.BaseString(req, []string{""}); !errors.Is(err, impl.ErrInvalidComponent) {
		t.Fatalf("blank component error = %v, want ErrInvalidComponent", err)
	}
	if _, err := g.BaseString(req, []string{"x-missing"}); !errors.Is(err, impl.ErrComponentMissing) {
		t.Fatalf("missing header error = %v, want ErrComponentMissing", err)
	}
}

func TestSignRequiresKnownKeyAndCoverageBudget(t *testing.T) {
	g := newSig(2)
	req := plainRequest()
	if _, err := g.Sign("key-ghost", req, []string{"@method"}); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("unknown key sign error = %v, want ErrKeyUnknown", err)
	}
	mustAddSigKey(t, g)
	if _, err := g.Sign(sigKeyID, req, []string{"@method", "@target-uri", "x-trace"}); !errors.Is(err, impl.ErrCoveredBudget) {
		t.Fatalf("over-budget covered list error = %v, want ErrCoveredBudget", err)
	}
	if _, err := g.Sign(sigKeyID, req, nil); !errors.Is(err, impl.ErrCoveredEmpty) {
		t.Fatalf("empty covered list sign error = %v, want ErrCoveredEmpty", err)
	}
	if _, err := g.Sign(sigKeyID, req, []string{"@foo"}); !errors.Is(err, impl.ErrInvalidComponent) {
		t.Fatalf("invalid component sign error = %v, want ErrInvalidComponent", err)
	}
}

func TestSignBindsContentDigest(t *testing.T) {
	g := newSig(4)
	mustAddSigKey(t, g)
	req := requestWithBody(g, []byte(`{"id":1}`))
	covered := []string{"@method", "content-digest"}
	sig := mustSign(t, g, req, covered)
	if sig.KeyID != sigKeyID || len(sig.Covered) != 2 || sig.Value == "" {
		t.Fatalf("signature = %+v, want key %q with a value over two components", sig, sigKeyID)
	}
	verdict, err := g.Verify(req, sig)
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if !verdict.Allowed || verdict.Covered != 2 || !verdict.BodyBound {
		t.Fatalf("verdict = %+v, want an allowed body-bound signature", verdict)
	}
	stats := g.Stats()
	if stats.Verified != 1 || stats.Allowed != 1 || stats.DigestChecks != 1 {
		t.Fatalf("stats = %+v, want one allowed verification with a digest check", stats)
	}
}

func TestSignRejectsMissingDigestCoverage(t *testing.T) {
	g := newSig(4)
	mustAddSigKey(t, g)
	req := requestWithBody(g, []byte(`{"id":2}`))
	if _, err := g.Sign(sigKeyID, req, []string{"@method"}); !errors.Is(err, impl.ErrCoverageMissingDigest) {
		t.Fatalf("missing digest coverage error = %v, want ErrCoverageMissingDigest", err)
	}
}

func TestSignRejectsDigestMismatch(t *testing.T) {
	g := newSig(4)
	mustAddSigKey(t, g)
	req := requestWithBody(g, []byte(`{"id":3}`))
	req.Headers["content-digest"] = []string{"sha-256=:AAAA:"}
	if _, err := g.Sign(sigKeyID, req, []string{"@method", "content-digest"}); !errors.Is(err, impl.ErrDigestMismatch) {
		t.Fatalf("digest mismatch error = %v, want ErrDigestMismatch", err)
	}
}

func TestVerifyAcceptsUnmodifiedRequest(t *testing.T) {
	g := newSig(4)
	mustAddSigKey(t, g)
	req := plainRequest()
	sig := mustSign(t, g, req, []string{"@method", "x-trace"})
	verdict, err := g.Verify(req, sig)
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if !verdict.Allowed || verdict.Covered != 2 || verdict.BodyBound {
		t.Fatalf("verdict = %+v, want an allowed signature over two components", verdict)
	}
	stats := g.Stats()
	if stats.Verified != 1 || stats.Allowed != 1 {
		t.Fatalf("stats = %+v, want one allowed verification", stats)
	}
}

func TestVerifyRejectsTamperedCoveredHeader(t *testing.T) {
	g := newSig(4)
	mustAddSigKey(t, g)
	req := plainRequest()
	sig := mustSign(t, g, req, []string{"@method", "x-trace"})
	req.Headers["x-trace"] = []string{"trace-tampered"}
	if _, err := g.Verify(req, sig); !errors.Is(err, impl.ErrSignatureMismatch) {
		t.Fatalf("tampered covered header error = %v, want ErrSignatureMismatch", err)
	}
	stats := g.Stats()
	if stats.Verified != 1 || stats.Rejected != 1 || stats.Allowed != 0 {
		t.Fatalf("stats = %+v, want one rejected verification", stats)
	}
}

func TestVerifyAllowsUncoveredChange(t *testing.T) {
	g := newSig(4)
	mustAddSigKey(t, g)
	req := plainRequest()
	sig := mustSign(t, g, req, []string{"@method"})
	req.Headers["x-extra"] = []string{"uncovered"}
	if _, err := g.Verify(req, sig); err != nil {
		t.Fatalf("uncovered header change failed verification: %v", err)
	}
}

func TestVerifyRejectsUnknownKeyAndMissingComponent(t *testing.T) {
	g := newSig(4)
	mustAddSigKey(t, g)
	req := plainRequest()
	sig := mustSign(t, g, req, []string{"@method", "x-trace"})
	fake := sig
	fake.KeyID = "key-ghost"
	if _, err := g.Verify(req, fake); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("unknown key verify error = %v, want ErrKeyUnknown", err)
	}
	delete(req.Headers, "x-trace")
	if _, err := g.Verify(req, sig); !errors.Is(err, impl.ErrComponentMissing) {
		t.Fatalf("missing covered component error = %v, want ErrComponentMissing", err)
	}
	if stats := g.Stats(); stats.MissingComponents != 1 {
		t.Fatalf("missing component count = %d, want 1", stats.MissingComponents)
	}
}

func TestCoverageRequiresDigestForBody(t *testing.T) {
	g := newSig(4)
	body := []byte(`{"id":4}`)
	req := requestWithBody(g, body)
	if err := g.Coverage(req, []string{"@method"}); !errors.Is(err, impl.ErrCoverageMissingDigest) {
		t.Fatalf("body without digest coverage error = %v, want ErrCoverageMissingDigest", err)
	}
	if err := g.Coverage(req, []string{"@method", "content-digest"}); err != nil {
		t.Fatalf("body with digest coverage failed: %v", err)
	}
	plain := plainRequest()
	if err := g.Coverage(plain, []string{"@method"}); err != nil {
		t.Fatalf("bodyless coverage failed: %v", err)
	}
}

func TestConcurrentVerifyIsAtomic(t *testing.T) {
	g := newSig(4)
	mustAddSigKey(t, g)
	req := plainRequest()
	sig := mustSign(t, g, req, []string{"@method", "x-trace"})
	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			verdict, err := g.Verify(req, sig)
			if err == nil && !verdict.Allowed {
				err = errors.New("verdict rejected an unmodified request")
			}
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent verify error = %v, want nil", err)
		}
	}
	stats := g.Stats()
	if stats.Verified != workers || stats.Allowed != workers || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want %d allowed verifications", stats, workers)
	}
}

func TestSnapshotRestorePreservesKeysAndStats(t *testing.T) {
	g := newSig(4)
	mustAddSigKey(t, g)
	req := requestWithBody(g, []byte(`{"id":5}`))
	sig := mustSign(t, g, req, []string{"@method", "content-digest"})
	if _, err := g.Verify(req, sig); err != nil {
		t.Fatalf("Verify before snapshot failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSig(4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	if _, err := restored.Verify(req, sig); err != nil {
		t.Fatalf("Verify after restore failed: %v", err)
	}
	before := restored.Stats()
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if restored.Stats() != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", restored.Stats(), before)
	}
	if _, err := restored.Verify(req, sig); err != nil {
		t.Fatalf("Verify after bad restore failed: %v", err)
	}
}
