package task

import (
	"bytes"
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-auth-09"
)

func testDecryptPolicy() impl.DecryptPolicy {
	return impl.DecryptPolicy{
		AllowedAlgs:         []string{"A128GCM"},
		AllowedEncs:         []string{"A128GCM"},
		AllowedContentTypes: []string{impl.ContentTypeClaims, impl.ContentTypeNested},
		ExpectedAudience:    "token-endpoint",
		MaxNesting:          1,
		MaxTokenBytes:       4096,
	}
}

func testKeySecret() []byte {
	return bytes.Repeat([]byte{0x01}, 16)
}

func newArbiter(t *testing.T) *impl.IdTokenDecryptArbiter {
	t.Helper()
	a := impl.NewIdTokenDecryptArbiter(testDecryptPolicy())
	a.SetNow(10000)
	if err := a.RegisterKey("kid-1", "A128GCM", "A128GCM", testKeySecret(), impl.KeyActive); err != nil {
		t.Fatalf("RegisterKey failed: %v", err)
	}
	return a
}

func testClaims() impl.TokenClaims {
	return impl.TokenClaims{
		Subject:   "alice",
		Audience:  "token-endpoint",
		Issuer:    "issuer",
		ExpiresAt: 10500,
		Nonce:     "nonce-1",
	}
}

func mustSeal(t *testing.T, a *impl.IdTokenDecryptArbiter, claims impl.TokenClaims) impl.TokenEnvelope {
	t.Helper()
	env, err := a.Seal(claims, "kid-1")
	if err != nil {
		t.Fatalf("Seal failed: %v", err)
	}
	return env
}

func TestPolicyAndClock(t *testing.T) {
	policy := testDecryptPolicy()
	a := impl.NewIdTokenDecryptArbiter(policy)
	if got := a.Policy(); !reflect.DeepEqual(got, policy) {
		t.Fatalf("Policy = %+v, want %+v", got, policy)
	}
	a.SetNow(1000)
	if err := a.ValidateClaims(testClaims()); err != nil {
		t.Fatalf("ValidateClaims failed: %v", err)
	}
}

func TestRegisterKeyValidation(t *testing.T) {
	a := impl.NewIdTokenDecryptArbiter(testDecryptPolicy())
	if err := a.RegisterKey("", "A128GCM", "A128GCM", testKeySecret(), impl.KeyActive); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty kid error = %v, want ErrInvalidRequest", err)
	}
	if err := a.RegisterKey("kid-1", "A128GCM", "A128GCM", make([]byte, 15), impl.KeyActive); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("bad secret length error = %v, want ErrInvalidRequest", err)
	}
	if err := a.RegisterKey("kid-1", "A128GCM", "A128GCM", testKeySecret(), "zombie"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("bad status error = %v, want ErrInvalidRequest", err)
	}
	if err := a.RegisterKey("kid-1", "A128GCM", "A128GCM", testKeySecret(), impl.KeyActive); err != nil {
		t.Fatalf("RegisterKey failed: %v", err)
	}
	if err := a.RegisterKey("kid-1", "A128GCM", "A128GCM", testKeySecret(), impl.KeyActive); !errors.Is(err, impl.ErrKeyExists) {
		t.Fatalf("duplicate key error = %v, want ErrKeyExists", err)
	}
}

func TestSealAndDecryptActiveKey(t *testing.T) {
	a := newArbiter(t)
	claims := testClaims()
	env := mustSeal(t, a, claims)
	decrypted, err := a.Decrypt(env)
	if err != nil {
		t.Fatalf("Decrypt failed: %v", err)
	}
	if !reflect.DeepEqual(decrypted.Claims, claims) {
		t.Fatalf("claims = %+v, want %+v", decrypted.Claims, claims)
	}
	if decrypted.KID != "kid-1" || decrypted.Layers != 1 {
		t.Fatalf("decrypted = %+v, want kid-1 with one layer", decrypted)
	}
	if stats := a.Stats(); stats.Accepted != 1 || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want one accepted", stats)
	}
}

func TestDecryptRejectsDisallowedAlg(t *testing.T) {
	a := newArbiter(t)
	env := mustSeal(t, a, testClaims())
	env.Header.Alg = "A256GCM"
	if _, err := a.Decrypt(env); !errors.Is(err, impl.ErrPolicy) {
		t.Fatalf("disallowed alg error = %v, want ErrPolicy", err)
	}
	if stats := a.Stats(); stats.RejectedPolicy != 1 || stats.Accepted != 0 {
		t.Fatalf("stats = %+v, want one policy rejection", stats)
	}
}

func TestDecryptRejectsDisallowedEnc(t *testing.T) {
	a := newArbiter(t)
	env := mustSeal(t, a, testClaims())
	env.Header.Enc = "A256GCM"
	if _, err := a.Decrypt(env); !errors.Is(err, impl.ErrPolicy) {
		t.Fatalf("disallowed enc error = %v, want ErrPolicy", err)
	}
}

func TestDecryptRejectsUnknownKID(t *testing.T) {
	a := newArbiter(t)
	env := impl.TokenEnvelope{
		Header: impl.TokenHeader{
			KID:         "kid-ghost",
			Alg:         "A128GCM",
			Enc:         "A128GCM",
			ContentType: impl.ContentTypeClaims,
		},
		Nonce:      make([]byte, 12),
		Ciphertext: []byte{0x01, 0x02, 0x03},
	}
	if _, err := a.Decrypt(env); !errors.Is(err, impl.ErrUnknownKey) {
		t.Fatalf("unknown kid error = %v, want ErrUnknownKey", err)
	}
	if stats := a.Stats(); stats.RejectedKey != 1 {
		t.Fatalf("stats = %+v, want one key rejection", stats)
	}
}

func TestDecryptRejectsRetiredKey(t *testing.T) {
	a := newArbiter(t)
	env := mustSeal(t, a, testClaims())
	if err := a.RetireKey("kid-1"); err != nil {
		t.Fatalf("RetireKey failed: %v", err)
	}
	if _, err := a.Decrypt(env); !errors.Is(err, impl.ErrRetiredKey) {
		t.Fatalf("retired key error = %v, want ErrRetiredKey", err)
	}
}

func TestDecryptRejectsTamperedCiphertext(t *testing.T) {
	a := newArbiter(t)
	env := mustSeal(t, a, testClaims())
	env.Ciphertext[len(env.Ciphertext)-1] ^= 0xff
	if _, err := a.Decrypt(env); !errors.Is(err, impl.ErrDecrypt) {
		t.Fatalf("tampered ciphertext error = %v, want ErrDecrypt", err)
	}
}

func TestNestedTokenSingleLayer(t *testing.T) {
	a := newArbiter(t)
	inner := mustSeal(t, a, testClaims())
	outer, err := a.SealNested(inner, "kid-1")
	if err != nil {
		t.Fatalf("SealNested failed: %v", err)
	}
	decrypted, err := a.Decrypt(outer)
	if err != nil {
		t.Fatalf("Decrypt nested failed: %v", err)
	}
	if decrypted.Layers != 2 {
		t.Fatalf("layers = %d, want 2", decrypted.Layers)
	}
	if !reflect.DeepEqual(decrypted.Claims, testClaims()) {
		t.Fatalf("nested claims = %+v, want %+v", decrypted.Claims, testClaims())
	}
}

func TestNestedTokenTwoLayersRejected(t *testing.T) {
	a := newArbiter(t)
	inner := mustSeal(t, a, testClaims())
	middle, err := a.SealNested(inner, "kid-1")
	if err != nil {
		t.Fatalf("first SealNested failed: %v", err)
	}
	outer, err := a.SealNested(middle, "kid-1")
	if err != nil {
		t.Fatalf("second SealNested failed: %v", err)
	}
	if _, err := a.Decrypt(outer); !errors.Is(err, impl.ErrNestedLimit) {
		t.Fatalf("two-layer error = %v, want ErrNestedLimit", err)
	}
	if stats := a.Stats(); stats.RejectedNested != 1 {
		t.Fatalf("stats = %+v, want one nested rejection", stats)
	}
}

func TestValidateClaimsRules(t *testing.T) {
	a := newArbiter(t)
	if err := a.ValidateClaims(testClaims()); err != nil {
		t.Fatalf("valid claims rejected: %v", err)
	}
	noSubject := testClaims()
	noSubject.Subject = ""
	if err := a.ValidateClaims(noSubject); !errors.Is(err, impl.ErrClaims) {
		t.Fatalf("missing subject error = %v, want ErrClaims", err)
	}
	noIssuer := testClaims()
	noIssuer.Issuer = ""
	if err := a.ValidateClaims(noIssuer); !errors.Is(err, impl.ErrClaims) {
		t.Fatalf("missing issuer error = %v, want ErrClaims", err)
	}
	wrongAudience := testClaims()
	wrongAudience.Audience = "other-endpoint"
	if err := a.ValidateClaims(wrongAudience); !errors.Is(err, impl.ErrClaims) {
		t.Fatalf("wrong audience error = %v, want ErrClaims", err)
	}
	expired := testClaims()
	expired.ExpiresAt = 10000
	if err := a.ValidateClaims(expired); !errors.Is(err, impl.ErrExpired) {
		t.Fatalf("expired error = %v, want ErrExpired", err)
	}
}

func TestStatsCounters(t *testing.T) {
	a := newArbiter(t)
	valid := mustSeal(t, a, testClaims())
	if _, err := a.Decrypt(valid); err != nil {
		t.Fatalf("valid Decrypt failed: %v", err)
	}
	unknown := valid
	unknown.Header.KID = "kid-ghost"
	if _, err := a.Decrypt(unknown); !errors.Is(err, impl.ErrUnknownKey) {
		t.Fatalf("unknown kid error = %v, want ErrUnknownKey", err)
	}
	disallowed := mustSeal(t, a, testClaims())
	disallowed.Header.Alg = "A256GCM"
	if _, err := a.Decrypt(disallowed); !errors.Is(err, impl.ErrPolicy) {
		t.Fatalf("disallowed alg error = %v, want ErrPolicy", err)
	}
	tampered := mustSeal(t, a, testClaims())
	tampered.Ciphertext[0] ^= 0xff
	if _, err := a.Decrypt(tampered); !errors.Is(err, impl.ErrDecrypt) {
		t.Fatalf("tampered error = %v, want ErrDecrypt", err)
	}
	inner := mustSeal(t, a, testClaims())
	middle, err := a.SealNested(inner, "kid-1")
	if err != nil {
		t.Fatalf("SealNested failed: %v", err)
	}
	outer, err := a.SealNested(middle, "kid-1")
	if err != nil {
		t.Fatalf("SealNested outer failed: %v", err)
	}
	if _, err := a.Decrypt(outer); !errors.Is(err, impl.ErrNestedLimit) {
		t.Fatalf("nested error = %v, want ErrNestedLimit", err)
	}
	stats := a.Stats()
	if stats.Accepted != 1 || stats.Rejected != 4 || stats.RejectedKey != 1 || stats.RejectedPolicy != 1 || stats.RejectedNested != 1 || stats.RejectedDecrypt != 1 {
		t.Fatalf("stats = %+v, want one accepted and four classified rejections", stats)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	a := newArbiter(t)
	if err := a.RegisterKey("kid-old", "A128GCM", "A128GCM", testKeySecret(), impl.KeyActive); err != nil {
		t.Fatalf("RegisterKey(kid-old) failed: %v", err)
	}
	activeToken := mustSeal(t, a, testClaims())
	retiredToken, err := a.Seal(testClaims(), "kid-old")
	if err != nil {
		t.Fatalf("Seal(kid-old) failed: %v", err)
	}
	if err := a.RetireKey("kid-old"); err != nil {
		t.Fatalf("RetireKey(kid-old) failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewIdTokenDecryptArbiter(testDecryptPolicy())
	restored.SetNow(10000)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Policy(); !reflect.DeepEqual(got, testDecryptPolicy()) {
		t.Fatalf("restored policy = %+v, want %+v", got, testDecryptPolicy())
	}
	if _, err := restored.Decrypt(activeToken); err != nil {
		t.Fatalf("Decrypt after restore failed: %v", err)
	}
	if _, err := restored.Decrypt(retiredToken); !errors.Is(err, impl.ErrRetiredKey) {
		t.Fatalf("retired key after restore error = %v, want ErrRetiredKey", err)
	}
	info, ok := restored.KeyInfo("kid-old")
	if !ok || info.Status != impl.KeyRetired {
		t.Fatalf("restored key info = %+v/%v, want retired kid-old", info, ok)
	}
}

func TestRestoreRejectsMalformed(t *testing.T) {
	a := newArbiter(t)
	env := mustSeal(t, a, testClaims())
	before := a.Stats()
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("junk restore error = %v, want ErrBadSnapshot", err)
	}
	if after := a.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	if _, err := a.Decrypt(env); err != nil {
		t.Fatalf("Decrypt after bad restore failed: %v", err)
	}
}

func TestConcurrentDecrypt(t *testing.T) {
	a := newArbiter(t)
	env := mustSeal(t, a, testClaims())
	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := a.Decrypt(env)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Decrypt error = %v, want nil", err)
		}
	}
	if stats := a.Stats(); stats.Accepted != workers || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want %d accepted", stats, workers)
	}
}
