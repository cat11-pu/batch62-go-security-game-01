package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-vuln-01"
)

func newSignatureGate(window int64, maxReplay int) *impl.CallbackSignatureGate {
	return impl.NewCallbackSignatureGate(impl.SignatureConfig{Window: window, MaxReplayEntries: maxReplay})
}

func registerCallbackKey(t *testing.T, g *impl.CallbackSignatureGate, id, secret string, generation int) {
	t.Helper()
	if err := g.RegisterKey(impl.CallbackKey{ID: id, Secret: secret, Generation: generation}); err != nil {
		t.Fatalf("RegisterKey(%q, generation %d) failed: %v", id, generation, err)
	}
}

func mustComputeSignature(t *testing.T, g *impl.CallbackSignatureGate, method, path string, body []byte, timestamp int64, keyID string) string {
	t.Helper()
	signature, err := g.Compute(method, path, body, timestamp, keyID)
	if err != nil {
		t.Fatalf("Compute(%s, %s, %d, %s) failed: %v", method, path, timestamp, keyID, err)
	}
	return signature
}

func callbackRequest(keyID, method, path string, body []byte, timestamp int64, signature string) impl.CallbackRequest {
	return impl.CallbackRequest{
		KeyID:     keyID,
		Method:    method,
		Path:      path,
		Body:      body,
		Timestamp: timestamp,
		Signature: signature,
	}
}

func TestConfigAndUnknownKey(t *testing.T) {
	g := newSignatureGate(30, 100)
	if cfg := g.Config(); cfg.Window != 30 || cfg.MaxReplayEntries != 100 {
		t.Fatalf("Config = %+v, want window 30 and replay bound 100", cfg)
	}
	g.SetNow(1000)
	if stats := g.Stats(); stats != (impl.SignatureStats{}) {
		t.Fatalf("Stats on a fresh gate = %+v, want zero", stats)
	}
	if _, ok := g.KeyInfo("missing"); ok {
		t.Fatal("KeyInfo reported an unregistered key")
	}
	req := callbackRequest("missing", "POST", "/hook", []byte(`{"a":1}`), 1000, "opaque")
	if _, err := g.Verify(req); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("unknown key verify error = %v, want ErrKeyUnknown", err)
	}
	stats := g.Stats()
	if stats.Rejected != 1 || stats.Accepted != 0 || stats.ReplayEntries != 0 {
		t.Fatalf("stats after unknown key = %+v, want one rejection", stats)
	}
}

func TestRegisterKeyValidates(t *testing.T) {
	g := newSignatureGate(30, 0)
	if err := g.RegisterKey(impl.CallbackKey{ID: " ", Secret: "s", Generation: 1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank key id error = %v, want ErrInvalidRequest", err)
	}
	if err := g.RegisterKey(impl.CallbackKey{ID: "k1", Secret: " ", Generation: 1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank secret error = %v, want ErrInvalidRequest", err)
	}
	if err := g.RegisterKey(impl.CallbackKey{ID: "k1", Secret: "s1", Generation: 0}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero generation error = %v, want ErrInvalidRequest", err)
	}
	registerCallbackKey(t, g, "k1", "secret-1", 1)
	if err := g.RegisterKey(impl.CallbackKey{ID: "k1", Secret: "other", Generation: 2}); !errors.Is(err, impl.ErrKeyExists) {
		t.Fatalf("duplicate key error = %v, want ErrKeyExists", err)
	}
	info, ok := g.KeyInfo("k1")
	if !ok || info.ID != "k1" || info.Generation != 1 || info.Retired {
		t.Fatalf("KeyInfo = %+v/%v, want active generation 1", info, ok)
	}
	registerCallbackKey(t, g, "k2", "secret-2", 2)
	stats := g.Stats()
	if stats.Keys != 2 || stats.ActiveKeys != 2 {
		t.Fatalf("stats = %+v, want two active keys", stats)
	}
}

func TestVerifyAcceptsValidSignature(t *testing.T) {
	g := newSignatureGate(30, 100)
	registerCallbackKey(t, g, "k1", "secret-1", 1)
	g.SetNow(1000)
	body := []byte(`{"order":"A-1"}`)
	signature := mustComputeSignature(t, g, "POST", "/hook", body, 1000, "k1")
	verdict, err := g.Verify(callbackRequest("k1", "POST", "/hook", body, 1000, signature))
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if !verdict.Accepted || verdict.KeyID != "k1" || verdict.Path != "/hook" {
		t.Fatalf("verdict = %+v, want an accepted k1 callback", verdict)
	}
	stats := g.Stats()
	if stats.Accepted != 1 || stats.Rejected != 0 || stats.Replays != 0 || stats.ReplayEntries != 1 {
		t.Fatalf("stats = %+v, want one accepted signature in the replay set", stats)
	}
}

func TestVerifyRejectsUnknownAndRetiredKey(t *testing.T) {
	g := newSignatureGate(30, 100)
	g.SetNow(1000)
	req := callbackRequest("k1", "POST", "/hook", []byte("body"), 1000, "opaque")
	if _, err := g.Verify(req); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("unknown key error = %v, want ErrKeyUnknown", err)
	}
	registerCallbackKey(t, g, "k1", "secret-1", 1)
	signature := mustComputeSignature(t, g, "POST", "/hook", []byte("body"), 1000, "k1")
	req.Signature = signature
	if err := g.RetireKey("k1"); err != nil {
		t.Fatalf("RetireKey failed: %v", err)
	}
	if _, err := g.Verify(req); !errors.Is(err, impl.ErrKeyRetired) {
		t.Fatalf("retired key verify error = %v, want ErrKeyRetired", err)
	}
	if err := g.RetireKey("k-ghost"); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("unknown retire error = %v, want ErrKeyUnknown", err)
	}
	if err := g.RetireKey("k1"); !errors.Is(err, impl.ErrKeyRetired) {
		t.Fatalf("second retire error = %v, want ErrKeyRetired", err)
	}
	info, ok := g.KeyInfo("k1")
	if !ok || !info.Retired {
		t.Fatalf("KeyInfo = %+v/%v, want retired", info, ok)
	}
	stats := g.Stats()
	if stats.Keys != 1 || stats.ActiveKeys != 0 || stats.Rejected != 2 {
		t.Fatalf("stats = %+v, want one retired key and two rejections", stats)
	}
}

func TestVerifyRejectsStaleTimestamp(t *testing.T) {
	g := newSignatureGate(30, 100)
	registerCallbackKey(t, g, "k1", "secret-1", 1)
	g.SetNow(1000)
	oldSignature := mustComputeSignature(t, g, "POST", "/hook", []byte("body"), 969, "k1")
	if _, err := g.Verify(callbackRequest("k1", "POST", "/hook", []byte("body"), 969, oldSignature)); !errors.Is(err, impl.ErrStaleTimestamp) {
		t.Fatalf("old timestamp error = %v, want ErrStaleTimestamp", err)
	}
	futureSignature := mustComputeSignature(t, g, "POST", "/hook", []byte("body"), 1031, "k1")
	if _, err := g.Verify(callbackRequest("k1", "POST", "/hook", []byte("body"), 1031, futureSignature)); !errors.Is(err, impl.ErrStaleTimestamp) {
		t.Fatalf("future timestamp error = %v, want ErrStaleTimestamp", err)
	}
	stats := g.Stats()
	if stats.Rejected != 2 || stats.Accepted != 0 || stats.ReplayEntries != 0 {
		t.Fatalf("stats = %+v, want two stale rejections and an empty replay set", stats)
	}
}

func TestVerifyRejectsSignatureMismatch(t *testing.T) {
	g := newSignatureGate(30, 100)
	registerCallbackKey(t, g, "k1", "secret-1", 1)
	g.SetNow(1000)
	body := []byte("body")
	valid := mustComputeSignature(t, g, "POST", "/hook", body, 1000, "k1")
	if _, err := g.Verify(callbackRequest("k1", "POST", "/hook", body, 1000, valid+"00")); !errors.Is(err, impl.ErrSignatureMismatch) {
		t.Fatalf("tampered signature error = %v, want ErrSignatureMismatch", err)
	}
	methodSignature := mustComputeSignature(t, g, "GET", "/hook", body, 1000, "k1")
	if _, err := g.Verify(callbackRequest("k1", "POST", "/hook", body, 1000, methodSignature)); !errors.Is(err, impl.ErrSignatureMismatch) {
		t.Fatalf("method mismatch error = %v, want ErrSignatureMismatch", err)
	}
	pathSignature := mustComputeSignature(t, g, "POST", "/other", body, 1000, "k1")
	if _, err := g.Verify(callbackRequest("k1", "POST", "/hook", body, 1000, pathSignature)); !errors.Is(err, impl.ErrSignatureMismatch) {
		t.Fatalf("path mismatch error = %v, want ErrSignatureMismatch", err)
	}
	if _, err := g.Verify(callbackRequest("k1", "POST", "/hook", []byte("tampered"), 1000, valid)); !errors.Is(err, impl.ErrSignatureMismatch) {
		t.Fatalf("body tamper error = %v, want ErrSignatureMismatch", err)
	}
	stats := g.Stats()
	if stats.Rejected != 4 || stats.Accepted != 0 || stats.ReplayEntries != 0 {
		t.Fatalf("stats = %+v, want four mismatches and an empty replay set", stats)
	}
}

func TestVerifyRejectsReplay(t *testing.T) {
	g := newSignatureGate(30, 100)
	registerCallbackKey(t, g, "k1", "secret-1", 1)
	g.SetNow(1000)
	body := []byte("body")
	req := callbackRequest("k1", "POST", "/hook", body, 1000, mustComputeSignature(t, g, "POST", "/hook", body, 1000, "k1"))
	if _, err := g.Verify(req); err != nil {
		t.Fatalf("first Verify failed: %v", err)
	}
	if _, err := g.Verify(req); !errors.Is(err, impl.ErrReplay) {
		t.Fatalf("second Verify error = %v, want ErrReplay", err)
	}
	stats := g.Stats()
	if stats.Accepted != 1 || stats.Rejected != 1 || stats.Replays != 1 || stats.ReplayEntries != 1 {
		t.Fatalf("stats = %+v, want one accepted and one replay rejection", stats)
	}
}

func TestVerifyRejectsInvalidRequest(t *testing.T) {
	g := newSignatureGate(30, 100)
	registerCallbackKey(t, g, "k1", "secret-1", 1)
	g.SetNow(1000)
	cases := []impl.CallbackRequest{
		callbackRequest(" ", "POST", "/hook", []byte("body"), 1000, "sig"),
		callbackRequest("k1", " ", "/hook", []byte("body"), 1000, "sig"),
		callbackRequest("k1", "POST", " ", []byte("body"), 1000, "sig"),
		callbackRequest("k1", "POST", "/hook", []byte("body"), 1000, " "),
	}
	for i, req := range cases {
		if _, err := g.Verify(req); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("case %d error = %v, want ErrInvalidRequest", i, err)
		}
	}
	stats := g.Stats()
	if stats.Rejected != 4 || stats.Accepted != 0 {
		t.Fatalf("stats = %+v, want four rejections", stats)
	}
}

func TestVerifyAcceptsWindowBoundaries(t *testing.T) {
	g := newSignatureGate(30, 100)
	registerCallbackKey(t, g, "k1", "secret-1", 1)
	g.SetNow(1000)
	oldSignature := mustComputeSignature(t, g, "POST", "/hook", []byte("old"), 970, "k1")
	if _, err := g.Verify(callbackRequest("k1", "POST", "/hook", []byte("old"), 970, oldSignature)); err != nil {
		t.Fatalf("lower boundary verify failed: %v", err)
	}
	newSignature := mustComputeSignature(t, g, "POST", "/hook", []byte("new"), 1030, "k1")
	if _, err := g.Verify(callbackRequest("k1", "POST", "/hook", []byte("new"), 1030, newSignature)); err != nil {
		t.Fatalf("upper boundary verify failed: %v", err)
	}
	stats := g.Stats()
	if stats.Accepted != 2 || stats.Rejected != 0 || stats.ReplayEntries != 2 {
		t.Fatalf("stats = %+v, want two accepted boundary signatures", stats)
	}
}

func TestRetireKeyBlocksOldGeneration(t *testing.T) {
	g := newSignatureGate(30, 100)
	registerCallbackKey(t, g, "k1", "secret-1", 1)
	registerCallbackKey(t, g, "k2", "secret-2", 2)
	g.SetNow(1000)
	if err := g.RetireKey("k1"); err != nil {
		t.Fatalf("RetireKey(k1) failed: %v", err)
	}
	if _, err := g.Verify(callbackRequest("k1", "POST", "/hook", []byte("body"), 1000, "opaque")); !errors.Is(err, impl.ErrKeyRetired) {
		t.Fatalf("old generation verify error = %v, want ErrKeyRetired", err)
	}
	signature := mustComputeSignature(t, g, "POST", "/hook", []byte("body"), 1000, "k2")
	if _, err := g.Verify(callbackRequest("k2", "POST", "/hook", []byte("body"), 1000, signature)); err != nil {
		t.Fatalf("new generation verify failed: %v", err)
	}
	k1, ok := g.KeyInfo("k1")
	if !ok || !k1.Retired || k1.Generation != 1 {
		t.Fatalf("k1 info = %+v/%v, want retired generation 1", k1, ok)
	}
	k2, ok := g.KeyInfo("k2")
	if !ok || k2.Retired || k2.Generation != 2 {
		t.Fatalf("k2 info = %+v/%v, want active generation 2", k2, ok)
	}
	stats := g.Stats()
	if stats.Keys != 2 || stats.ActiveKeys != 1 || stats.Accepted != 1 {
		t.Fatalf("stats = %+v, want one active key and one acceptance", stats)
	}
}

func TestReplayBudgetRejectsNewSignature(t *testing.T) {
	g := newSignatureGate(100, 1)
	registerCallbackKey(t, g, "k1", "secret-1", 1)
	g.SetNow(1000)
	first := mustComputeSignature(t, g, "POST", "/a", []byte("body"), 1000, "k1")
	if _, err := g.Verify(callbackRequest("k1", "POST", "/a", []byte("body"), 1000, first)); err != nil {
		t.Fatalf("first Verify failed: %v", err)
	}
	second := mustComputeSignature(t, g, "POST", "/b", []byte("body"), 1000, "k1")
	if _, err := g.Verify(callbackRequest("k1", "POST", "/b", []byte("body"), 1000, second)); !errors.Is(err, impl.ErrReplayBudget) {
		t.Fatalf("second Verify error = %v, want ErrReplayBudget", err)
	}
	if _, err := g.Verify(callbackRequest("k1", "POST", "/a", []byte("body"), 1000, first)); !errors.Is(err, impl.ErrReplay) {
		t.Fatalf("replayed first signature error = %v, want ErrReplay", err)
	}
	stats := g.Stats()
	if stats.Accepted != 1 || stats.Rejected != 2 || stats.Replays != 1 || stats.ReplayEntries != 1 {
		t.Fatalf("stats = %+v, want one accepted and one replay entry", stats)
	}
}

func TestReplaySetPrunesOutsideWindow(t *testing.T) {
	g := newSignatureGate(10, 100)
	registerCallbackKey(t, g, "k1", "secret-1", 1)
	g.SetNow(100)
	body := []byte("body")
	req := callbackRequest("k1", "POST", "/hook", body, 100, mustComputeSignature(t, g, "POST", "/hook", body, 100, "k1"))
	if _, err := g.Verify(req); err != nil {
		t.Fatalf("first Verify failed: %v", err)
	}
	if stats := g.Stats(); stats.ReplayEntries != 1 {
		t.Fatalf("replay entries = %d, want 1", stats.ReplayEntries)
	}
	g.SetNow(111)
	if _, err := g.Verify(req); !errors.Is(err, impl.ErrStaleTimestamp) {
		t.Fatalf("stale Verify error = %v, want ErrStaleTimestamp", err)
	}
	if stats := g.Stats(); stats.ReplayEntries != 0 {
		t.Fatalf("replay entries after pruning = %d, want 0", stats.ReplayEntries)
	}
	later := callbackRequest("k1", "POST", "/later", body, 111, mustComputeSignature(t, g, "POST", "/later", body, 111, "k1"))
	if _, err := g.Verify(later); err != nil {
		t.Fatalf("later Verify failed: %v", err)
	}
	stats := g.Stats()
	if stats.Accepted != 2 || stats.Rejected != 1 || stats.ReplayEntries != 1 {
		t.Fatalf("stats = %+v, want two accepted and one stale rejection", stats)
	}
}

func TestConcurrentSameSignatureAcceptedOnce(t *testing.T) {
	g := newSignatureGate(30, 100)
	registerCallbackKey(t, g, "k1", "secret-1", 1)
	g.SetNow(1000)
	body := []byte("body")
	req := callbackRequest("k1", "POST", "/hook", body, 1000, mustComputeSignature(t, g, "POST", "/hook", body, 1000, "k1"))
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := g.Verify(req)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	accepted := 0
	replayed := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrReplay):
			replayed++
		default:
			t.Fatalf("concurrent verify error = %v, want nil or ErrReplay", err)
		}
	}
	if accepted != 1 || replayed != workers-1 {
		t.Fatalf("accepted/replayed = %d/%d, want 1/%d", accepted, replayed, workers-1)
	}
	stats := g.Stats()
	if stats.Accepted != 1 || stats.Rejected != workers-1 || stats.Replays != workers-1 || stats.ReplayEntries != 1 {
		t.Fatalf("stats = %+v, want one accepted signature", stats)
	}
}

func TestSnapshotRestorePreservesGate(t *testing.T) {
	g := newSignatureGate(30, 100)
	registerCallbackKey(t, g, "k1", "secret-1", 1)
	registerCallbackKey(t, g, "k2", "secret-2", 2)
	g.SetNow(1000)
	if err := g.RetireKey("k2"); err != nil {
		t.Fatalf("RetireKey failed: %v", err)
	}
	body := []byte("body")
	req := callbackRequest("k1", "POST", "/hook", body, 1000, mustComputeSignature(t, g, "POST", "/hook", body, 1000, "k1"))
	if _, err := g.Verify(req); err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	before := g.Stats()
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSignatureGate(1, 1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored Config = %+v, want %+v", restored.Config(), g.Config())
	}
	if restored.Stats() != before {
		t.Fatalf("restored Stats = %+v, want %+v", restored.Stats(), before)
	}
	if _, err := restored.Verify(req); !errors.Is(err, impl.ErrReplay) {
		t.Fatalf("restored replay error = %v, want ErrReplay", err)
	}
	if _, err := restored.Verify(callbackRequest("k2", "POST", "/hook", body, 1000, "opaque")); !errors.Is(err, impl.ErrKeyRetired) {
		t.Fatalf("restored retired key error = %v, want ErrKeyRetired", err)
	}
	registerCallbackKey(t, restored, "k3", "secret-3", 3)
	last := callbackRequest("k3", "POST", "/hook", body, 1000, mustComputeSignature(t, restored, "POST", "/hook", body, 1000, "k3"))
	if _, err := restored.Verify(last); err != nil {
		t.Fatalf("new key verify after restore failed: %v", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	g := newSignatureGate(30, 100)
	registerCallbackKey(t, g, "k1", "secret-1", 1)
	g.SetNow(1000)
	body := []byte("body")
	req := callbackRequest("k1", "POST", "/hook", body, 1000, mustComputeSignature(t, g, "POST", "/hook", body, 1000, "k1"))
	if _, err := g.Verify(req); err != nil {
		t.Fatalf("Verify failed: %v", err)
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
	if _, err := g.Verify(req); !errors.Is(err, impl.ErrReplay) {
		t.Fatalf("verify after malformed restore error = %v, want ErrReplay", err)
	}
}
