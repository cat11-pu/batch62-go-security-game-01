package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-vuln-02"
)

func newNonceLedger(nonceSize, maxNonces int) *impl.AeadNonceLedger {
	return impl.NewAeadNonceLedger(impl.NonceConfig{NonceSize: nonceSize, MaxNoncesPerKey: maxNonces})
}

func nonceFor(i int) string {
	return fmt.Sprintf("nonce-%02d", i)
}

func mustActivateKey(t *testing.T, l *impl.AeadNonceLedger, keyID string, cap int) {
	t.Helper()
	if err := l.ActivateKey(keyID, cap); err != nil {
		t.Fatalf("ActivateKey(%q, %d) failed: %v", keyID, cap, err)
	}
}

func mustEncrypt(t *testing.T, l *impl.AeadNonceLedger, keyID string, generation int, nonce string, plaintext []byte) impl.SealResult {
	t.Helper()
	result, err := l.Encrypt(keyID, generation, nonce, plaintext)
	if err != nil {
		t.Fatalf("Encrypt(%q, %d, %q) failed: %v", keyID, generation, nonce, err)
	}
	return result
}

func TestConfigAndActivateKey(t *testing.T) {
	l := newNonceLedger(8, 32)
	if cfg := l.Config(); cfg.NonceSize != 8 || cfg.MaxNoncesPerKey != 32 {
		t.Fatalf("Config = %+v, want nonce size 8 and registry bound 32", cfg)
	}
	if err := l.ActivateKey(" ", 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank key error = %v, want ErrInvalidRequest", err)
	}
	if err := l.ActivateKey("k1", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero cap error = %v, want ErrInvalidRequest", err)
	}
	mustActivateKey(t, l, "k1", 2)
	info, ok := l.KeyInfo("k1")
	if !ok || info.KeyID != "k1" || info.Generation != 1 || info.Cap != 2 || info.Encryptions != 0 || info.Nonces != 0 || info.State != "active" {
		t.Fatalf("KeyInfo = %+v/%v, want active generation 1 with cap 2", info, ok)
	}
	if err := l.ActivateKey("k1", 3); !errors.Is(err, impl.ErrKeyExists) {
		t.Fatalf("duplicate key error = %v, want ErrKeyExists", err)
	}
	if keys := l.Keys(); len(keys) != 1 || keys[0].KeyID != "k1" {
		t.Fatalf("Keys = %+v, want one k1 entry", keys)
	}
	stats := l.Stats()
	if stats.Keys != 1 || stats.Generations != 1 || stats.Encryptions != 0 || stats.NonceEntries != 0 {
		t.Fatalf("stats = %+v, want one key and no encryptions", stats)
	}
}

func TestEncryptValidatesRequest(t *testing.T) {
	l := newNonceLedger(8, 32)
	mustActivateKey(t, l, "k1", 2)
	if _, err := l.Encrypt("k-ghost", 1, nonceFor(1), []byte("payload")); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("unknown key error = %v, want ErrKeyUnknown", err)
	}
	if _, err := l.Encrypt("k1", 2, nonceFor(1), []byte("payload")); !errors.Is(err, impl.ErrKeyRetired) {
		t.Fatalf("wrong generation error = %v, want ErrKeyRetired", err)
	}
	if _, err := l.Encrypt("k1", 1, "short", []byte("payload")); !errors.Is(err, impl.ErrInvalidNonce) {
		t.Fatalf("short nonce error = %v, want ErrInvalidNonce", err)
	}
	if _, err := l.Encrypt("k1", 1, nonceFor(1), []byte("payload")); err != nil {
		t.Fatalf("valid Encrypt failed: %v", err)
	}
	stats := l.Stats()
	if stats.Encryptions != 1 || stats.NonceEntries != 1 || stats.Keys != 1 {
		t.Fatalf("stats = %+v, want one encryption", stats)
	}
}

func TestEncryptSealsAndRegistersNonce(t *testing.T) {
	l := newNonceLedger(8, 32)
	mustActivateKey(t, l, "k1", 3)
	result := mustEncrypt(t, l, "k1", 1, nonceFor(1), []byte("payload"))
	if result.KeyID != "k1" || result.Generation != 1 || result.Nonce != nonceFor(1) || result.Encryptions != 1 || result.Token == "" {
		t.Fatalf("result = %+v, want one sealed payload on generation 1", result)
	}
	info, ok := l.KeyInfo("k1")
	if !ok || info.Encryptions != 1 || info.Nonces != 1 || info.State != "active" {
		t.Fatalf("KeyInfo = %+v/%v, want one encryption and one nonce", info, ok)
	}
	stats := l.Stats()
	if stats.Encryptions != 1 || stats.Decryptions != 0 || stats.NonceEntries != 1 {
		t.Fatalf("stats = %+v, want one registered nonce", stats)
	}
}

func TestEncryptRejectsDuplicateNonce(t *testing.T) {
	l := newNonceLedger(8, 32)
	mustActivateKey(t, l, "k1", 5)
	mustEncrypt(t, l, "k1", 1, nonceFor(1), []byte("first"))
	if _, err := l.Encrypt("k1", 1, nonceFor(1), []byte("second")); !errors.Is(err, impl.ErrNonceReused) {
		t.Fatalf("duplicate nonce error = %v, want ErrNonceReused", err)
	}
	info, ok := l.KeyInfo("k1")
	if !ok || info.Encryptions != 1 || info.Nonces != 1 {
		t.Fatalf("KeyInfo = %+v/%v, want the first encryption only", info, ok)
	}
	stats := l.Stats()
	if stats.Encryptions != 1 || stats.NonceEntries != 1 {
		t.Fatalf("stats = %+v, want the rejected encryption ignored", stats)
	}
}

func TestEncryptRejectsExhaustedKey(t *testing.T) {
	l := newNonceLedger(8, 32)
	mustActivateKey(t, l, "k1", 2)
	mustEncrypt(t, l, "k1", 1, nonceFor(1), []byte("one"))
	mustEncrypt(t, l, "k1", 1, nonceFor(2), []byte("two"))
	if _, err := l.Encrypt("k1", 1, nonceFor(3), []byte("three")); !errors.Is(err, impl.ErrKeyExhausted) {
		t.Fatalf("exhausted key error = %v, want ErrKeyExhausted", err)
	}
	info, ok := l.KeyInfo("k1")
	if !ok || info.Encryptions != 2 || info.Nonces != 2 || info.State != "exhausted" {
		t.Fatalf("KeyInfo = %+v/%v, want exhausted generation with two encryptions", info, ok)
	}
	stats := l.Stats()
	if stats.Encryptions != 2 || stats.NonceEntries != 2 {
		t.Fatalf("stats = %+v, want two encryptions after the rejected third", stats)
	}
}

func TestEncryptRejectsRetiredGeneration(t *testing.T) {
	l := newNonceLedger(8, 32)
	mustActivateKey(t, l, "k1", 5)
	mustEncrypt(t, l, "k1", 1, nonceFor(1), []byte("one"))
	generation, err := l.RotateKey("k1")
	if err != nil || generation != 2 {
		t.Fatalf("RotateKey = %d/%v, want generation 2", generation, err)
	}
	if _, err := l.Encrypt("k1", 1, nonceFor(2), []byte("two")); !errors.Is(err, impl.ErrKeyRetired) {
		t.Fatalf("retired generation error = %v, want ErrKeyRetired", err)
	}
	mustEncrypt(t, l, "k1", 2, nonceFor(3), []byte("three"))
	info, ok := l.KeyInfo("k1")
	if !ok || info.Generation != 2 || info.Encryptions != 1 {
		t.Fatalf("KeyInfo = %+v/%v, want generation 2 with one encryption", info, ok)
	}
	stats := l.Stats()
	if stats.Generations != 2 || stats.Encryptions != 2 || stats.NonceEntries != 2 {
		t.Fatalf("stats = %+v, want two generations and two encryptions", stats)
	}
}

func TestDecryptRoundTrip(t *testing.T) {
	l := newNonceLedger(8, 32)
	mustActivateKey(t, l, "k1", 3)
	plaintext := []byte("payload-bytes")
	result := mustEncrypt(t, l, "k1", 1, nonceFor(1), plaintext)
	opened, err := l.Decrypt("k1", nonceFor(1), result.Token)
	if err != nil || string(opened) != string(plaintext) {
		t.Fatalf("Decrypt = %q/%v, want the original payload", opened, err)
	}
	if _, err := l.Decrypt("k1", nonceFor(2), result.Token); !errors.Is(err, impl.ErrTokenInvalid) {
		t.Fatalf("wrong nonce error = %v, want ErrTokenInvalid", err)
	}
	if _, err := l.Decrypt("k1", nonceFor(1), result.Token+"00"); !errors.Is(err, impl.ErrTokenInvalid) {
		t.Fatalf("tampered token error = %v, want ErrTokenInvalid", err)
	}
	if _, err := l.Decrypt("k-ghost", nonceFor(1), result.Token); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("unknown key decrypt error = %v, want ErrKeyUnknown", err)
	}
	stats := l.Stats()
	if stats.Decryptions != 1 || stats.Encryptions != 1 {
		t.Fatalf("stats = %+v, want one successful decryption", stats)
	}
}

func TestDecryptOldGenerationAfterRotation(t *testing.T) {
	l := newNonceLedger(8, 32)
	mustActivateKey(t, l, "k1", 5)
	first := mustEncrypt(t, l, "k1", 1, nonceFor(1), []byte("old"))
	if _, err := l.RotateKey("k1"); err != nil {
		t.Fatalf("RotateKey failed: %v", err)
	}
	opened, err := l.Decrypt("k1", nonceFor(1), first.Token)
	if err != nil || string(opened) != "old" {
		t.Fatalf("old generation Decrypt = %q/%v, want the old payload", opened, err)
	}
	second := mustEncrypt(t, l, "k1", 2, nonceFor(2), []byte("new"))
	opened, err = l.Decrypt("k1", nonceFor(2), second.Token)
	if err != nil || string(opened) != "new" {
		t.Fatalf("current generation Decrypt = %q/%v, want the new payload", opened, err)
	}
	stats := l.Stats()
	if stats.Decryptions != 2 || stats.Generations != 2 {
		t.Fatalf("stats = %+v, want two decryptions across two generations", stats)
	}
}

func TestRotateKeyValidatesKey(t *testing.T) {
	l := newNonceLedger(8, 32)
	if _, err := l.RotateKey("k-ghost"); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("unknown rotate error = %v, want ErrKeyUnknown", err)
	}
	mustActivateKey(t, l, "k1", 3)
	for want := 2; want <= 3; want++ {
		generation, err := l.RotateKey("k1")
		if err != nil || generation != want {
			t.Fatalf("RotateKey = %d/%v, want generation %d", generation, err, want)
		}
	}
	info, ok := l.KeyInfo("k1")
	if !ok || info.Generation != 3 || info.Encryptions != 0 || info.Cap != 3 || info.State != "active" {
		t.Fatalf("KeyInfo = %+v/%v, want a fresh generation 3", info, ok)
	}
	if stats := l.Stats(); stats.Keys != 1 || stats.Generations != 3 || stats.Encryptions != 0 {
		t.Fatalf("stats = %+v, want three generations and no encryptions", stats)
	}
}

func TestNonceRegistryBudget(t *testing.T) {
	l := newNonceLedger(8, 2)
	mustActivateKey(t, l, "k1", 10)
	mustEncrypt(t, l, "k1", 1, nonceFor(1), []byte("one"))
	mustEncrypt(t, l, "k1", 1, nonceFor(2), []byte("two"))
	if _, err := l.Encrypt("k1", 1, nonceFor(3), []byte("three")); !errors.Is(err, impl.ErrNonceBudget) {
		t.Fatalf("registry budget error = %v, want ErrNonceBudget", err)
	}
	info, ok := l.KeyInfo("k1")
	if !ok || info.Nonces != 2 || info.Encryptions != 2 {
		t.Fatalf("KeyInfo = %+v/%v, want two registered nonces", info, ok)
	}
	stats := l.Stats()
	if stats.NonceEntries != 2 || stats.Encryptions != 2 {
		t.Fatalf("stats = %+v, want the rejected encryption ignored", stats)
	}
}

func TestConcurrentSameNonceAcceptedOnce(t *testing.T) {
	l := newNonceLedger(8, 32)
	mustActivateKey(t, l, "k1", 8)
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := l.Encrypt("k1", 1, nonceFor(1), []byte("payload"))
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	accepted := 0
	reused := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrNonceReused):
			reused++
		default:
			t.Fatalf("concurrent encrypt error = %v, want nil or ErrNonceReused", err)
		}
	}
	if accepted != 1 || reused != workers-1 {
		t.Fatalf("accepted/reused = %d/%d, want 1/%d", accepted, reused, workers-1)
	}
	stats := l.Stats()
	if stats.Encryptions != 1 || stats.NonceEntries != 1 {
		t.Fatalf("stats = %+v, want one registered nonce", stats)
	}
}

func TestConcurrentDistinctNoncesRespectCap(t *testing.T) {
	l := newNonceLedger(8, 32)
	mustActivateKey(t, l, "k1", 4)
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		index := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := l.Encrypt("k1", 1, nonceFor(index), []byte("payload"))
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	accepted := 0
	exhausted := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrKeyExhausted):
			exhausted++
		default:
			t.Fatalf("concurrent encrypt error = %v, want nil or ErrKeyExhausted", err)
		}
	}
	if accepted != 4 || exhausted != workers-4 {
		t.Fatalf("accepted/exhausted = %d/%d, want 4/%d", accepted, exhausted, workers-4)
	}
	info, ok := l.KeyInfo("k1")
	if !ok || info.Encryptions != 4 || info.Nonces != 4 || info.State != "exhausted" {
		t.Fatalf("KeyInfo = %+v/%v, want four encryptions and exhausted", info, ok)
	}
}

func TestSnapshotRestorePreservesLedger(t *testing.T) {
	l := newNonceLedger(8, 32)
	mustActivateKey(t, l, "k1", 2)
	mustActivateKey(t, l, "k2", 5)
	if _, err := l.RotateKey("k1"); err != nil {
		t.Fatalf("RotateKey(k1) failed: %v", err)
	}
	first := mustEncrypt(t, l, "k1", 2, nonceFor(11), []byte("one"))
	if _, err := l.RotateKey("k2"); err != nil {
		t.Fatalf("RotateKey(k2) failed: %v", err)
	}
	second := mustEncrypt(t, l, "k2", 2, nonceFor(22), []byte("two"))
	before := l.Stats()
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newNonceLedger(4, 1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != l.Config() {
		t.Fatalf("restored Config = %+v, want %+v", restored.Config(), l.Config())
	}
	if restored.Stats() != before {
		t.Fatalf("restored Stats = %+v, want %+v", restored.Stats(), before)
	}
	keys := restored.Keys()
	if len(keys) != 2 || keys[0].KeyID != "k1" || keys[1].KeyID != "k2" {
		t.Fatalf("restored Keys = %+v, want k1 then k2", keys)
	}
	info, ok := restored.KeyInfo("k1")
	if !ok || info.Generation != 2 || info.Cap != 2 || info.Encryptions != 1 || info.State != "active" {
		t.Fatalf("restored k1 = %+v/%v, want active generation 2", info, ok)
	}
	opened, err := restored.Decrypt("k1", nonceFor(11), first.Token)
	if err != nil || string(opened) != "one" {
		t.Fatalf("restored old token = %q/%v, want one", opened, err)
	}
	opened, err = restored.Decrypt("k2", nonceFor(22), second.Token)
	if err != nil || string(opened) != "two" {
		t.Fatalf("restored current token = %q/%v, want two", opened, err)
	}
	if _, err := restored.Encrypt("k1", 2, nonceFor(11), []byte("again")); !errors.Is(err, impl.ErrKeyExhausted) && !errors.Is(err, impl.ErrNonceReused) {
		t.Fatalf("reused nonce after restore error = %v, want ErrKeyExhausted or ErrNonceReused", err)
	}
	generation, err := restored.RotateKey("k1")
	if err != nil || generation != 3 {
		t.Fatalf("RotateKey after restore = %d/%v, want generation 3", generation, err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	l := newNonceLedger(8, 32)
	mustActivateKey(t, l, "k1", 4)
	result := mustEncrypt(t, l, "k1", 1, nonceFor(1), []byte("payload"))
	before := l.Stats()
	for _, payload := range [][]byte{nil, []byte("not-a-snapshot"), []byte("{}")} {
		if err := l.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", payload, err)
		}
	}
	if l.Stats() != before {
		t.Fatalf("stats after malformed restore = %+v, want %+v", l.Stats(), before)
	}
	if _, err := l.Encrypt("k1", 1, nonceFor(1), []byte("again")); !errors.Is(err, impl.ErrNonceReused) {
		t.Fatalf("duplicate nonce after malformed restore error = %v, want ErrNonceReused", err)
	}
	opened, err := l.Decrypt("k1", nonceFor(1), result.Token)
	if err != nil || string(opened) != "payload" {
		t.Fatalf("decrypt after malformed restore = %q/%v, want payload", opened, err)
	}
}

func TestSameNonceAcrossKeysAllowed(t *testing.T) {
	l := newNonceLedger(8, 32)
	mustActivateKey(t, l, "k1", 3)
	mustActivateKey(t, l, "k2", 3)
	first := mustEncrypt(t, l, "k1", 1, nonceFor(1), []byte("one"))
	second := mustEncrypt(t, l, "k2", 1, nonceFor(1), []byte("two"))
	stats := l.Stats()
	if stats.Keys != 2 || stats.NonceEntries != 2 || stats.Encryptions != 2 {
		t.Fatalf("stats = %+v, want the same nonce registered under both keys", stats)
	}
	opened, err := l.Decrypt("k1", nonceFor(1), first.Token)
	if err != nil || string(opened) != "one" {
		t.Fatalf("k1 decrypt = %q/%v, want one", opened, err)
	}
	opened, err = l.Decrypt("k2", nonceFor(1), second.Token)
	if err != nil || string(opened) != "two" {
		t.Fatalf("k2 decrypt = %q/%v, want two", opened, err)
	}
	if _, err := l.Decrypt("k2", nonceFor(1), first.Token); !errors.Is(err, impl.ErrTokenInvalid) {
		t.Fatalf("cross-key token error = %v, want ErrTokenInvalid", err)
	}
}
