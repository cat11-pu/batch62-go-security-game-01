package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-auth-10"
)

const testTokenEndpoint = "https://issuer.example/token"

func testAssertionConfig() impl.AssertionConfig {
	return impl.AssertionConfig{
		TokenEndpoint:   testTokenEndpoint,
		MaxCacheEntries: 8,
		MaxLifetime:     300,
		ClockSkew:       30,
	}
}

func newAssertionCache(t *testing.T) *impl.JwtClientAuthCache {
	t.Helper()
	c := impl.NewJwtClientAuthCache(testAssertionConfig())
	c.SetNow(10000)
	keys := []impl.ClientKey{{KID: "kid-1", Secret: []byte("secret-1"), Alg: "HS256"}}
	if err := c.RegisterClient("client-a", keys); err != nil {
		t.Fatalf("RegisterClient failed: %v", err)
	}
	return c
}

func testAssertion() impl.ClientAssertion {
	return impl.ClientAssertion{
		ClientID:  "client-a",
		KID:       "kid-1",
		JTI:       "jti-1",
		Audience:  testTokenEndpoint,
		IssuedAt:  9900,
		ExpiresAt: 10200,
	}
}

func mustSignAssertion(t *testing.T, c *impl.JwtClientAuthCache, a impl.ClientAssertion) impl.ClientAssertion {
	t.Helper()
	signed, err := c.SignAssertion(a.ClientID, a.KID, a)
	if err != nil {
		t.Fatalf("SignAssertion failed: %v", err)
	}
	return signed
}

func TestConfigAndClock(t *testing.T) {
	cfg := testAssertionConfig()
	c := impl.NewJwtClientAuthCache(cfg)
	if got := c.Config(); got != cfg {
		t.Fatalf("Config = %+v, want %+v", got, cfg)
	}
	c.SetNow(10000)
	if err := c.RegisterClient("client-a", []impl.ClientKey{{KID: "kid-1", Secret: []byte("secret-1"), Alg: "HS256"}}); err != nil {
		t.Fatalf("RegisterClient failed: %v", err)
	}
	signed := mustSignAssertion(t, c, testAssertion())
	if len(signed.Signature) == 0 {
		t.Fatal("SignAssertion returned an empty signature")
	}
}

func TestRegisterClientValidation(t *testing.T) {
	c := impl.NewJwtClientAuthCache(testAssertionConfig())
	validKey := impl.ClientKey{KID: "kid-1", Secret: []byte("secret-1"), Alg: "HS256"}
	if err := c.RegisterClient("", []impl.ClientKey{validKey}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty client error = %v, want ErrInvalidRequest", err)
	}
	if err := c.RegisterClient("client-a", nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty key set error = %v, want ErrInvalidRequest", err)
	}
	if err := c.RegisterClient("client-a", []impl.ClientKey{{KID: "", Secret: []byte("secret-1"), Alg: "HS256"}}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty kid error = %v, want ErrInvalidRequest", err)
	}
	if err := c.RegisterClient("client-a", []impl.ClientKey{{KID: "kid-1", Secret: []byte("secret-1"), Alg: "RS256"}}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("bad alg error = %v, want ErrInvalidRequest", err)
	}
	duplicate := []impl.ClientKey{validKey, validKey}
	if err := c.RegisterClient("client-a", duplicate); !errors.Is(err, impl.ErrKeyExists) {
		t.Fatalf("duplicate kid error = %v, want ErrKeyExists", err)
	}
	if err := c.RegisterClient("client-a", []impl.ClientKey{validKey}); err != nil {
		t.Fatalf("RegisterClient failed: %v", err)
	}
	if err := c.RegisterClient("client-a", []impl.ClientKey{validKey}); !errors.Is(err, impl.ErrClientExists) {
		t.Fatalf("duplicate client error = %v, want ErrClientExists", err)
	}
	if err := c.AddKey("client-ghost", validKey); !errors.Is(err, impl.ErrUnknownClient) {
		t.Fatalf("AddKey unknown client error = %v, want ErrUnknownClient", err)
	}
	if err := c.AddKey("client-a", impl.ClientKey{KID: "kid-2", Secret: []byte("secret-2"), Alg: "HS256"}); err != nil {
		t.Fatalf("AddKey failed: %v", err)
	}
	if err := c.AddKey("client-a", validKey); !errors.Is(err, impl.ErrKeyExists) {
		t.Fatalf("AddKey duplicate error = %v, want ErrKeyExists", err)
	}
}

func TestSignAndAuthenticate(t *testing.T) {
	c := newAssertionCache(t)
	a := testAssertion()
	signed := mustSignAssertion(t, c, a)
	result, err := c.Authenticate(signed)
	if err != nil {
		t.Fatalf("Authenticate failed: %v", err)
	}
	if result.ClientID != "client-a" || result.JTI != "jti-1" || result.ExpiresAt != 10200 {
		t.Fatalf("result = %+v, want client-a jti-1", result)
	}
	if !c.Seen("client-a", "jti-1") {
		t.Fatal("accepted one-time identifier is not cached")
	}
	stats := c.Stats()
	if stats.Accepted != 1 || stats.Rejected != 0 || stats.Cached != 1 {
		t.Fatalf("stats = %+v, want one accepted and one cached", stats)
	}
}

func TestUnknownClient(t *testing.T) {
	c := newAssertionCache(t)
	a := testAssertion()
	a.ClientID = "client-ghost"
	a.Signature = []byte{0x01}
	if _, err := c.Authenticate(a); !errors.Is(err, impl.ErrUnknownClient) {
		t.Fatalf("unknown client error = %v, want ErrUnknownClient", err)
	}
}

func TestUnknownKID(t *testing.T) {
	c := newAssertionCache(t)
	a := testAssertion()
	a.KID = "kid-ghost"
	a.Signature = []byte{0x01}
	if _, err := c.Authenticate(a); !errors.Is(err, impl.ErrUnknownKey) {
		t.Fatalf("unknown kid error = %v, want ErrUnknownKey", err)
	}
}

func TestSignatureMismatch(t *testing.T) {
	c := newAssertionCache(t)
	a := mustSignAssertion(t, c, testAssertion())
	a.Signature[0] ^= 0xff
	if _, err := c.Authenticate(a); !errors.Is(err, impl.ErrSignature) {
		t.Fatalf("tampered signature error = %v, want ErrSignature", err)
	}
}

func TestAudienceMismatch(t *testing.T) {
	c := newAssertionCache(t)
	a := testAssertion()
	a.Audience = "https://other.example/token"
	signed := mustSignAssertion(t, c, a)
	if _, err := c.Authenticate(signed); !errors.Is(err, impl.ErrAudience) {
		t.Fatalf("audience mismatch error = %v, want ErrAudience", err)
	}
}

func TestExpiredAssertion(t *testing.T) {
	c := newAssertionCache(t)
	a := testAssertion()
	a.ExpiresAt = 10000
	signed := mustSignAssertion(t, c, a)
	if _, err := c.Authenticate(signed); !errors.Is(err, impl.ErrExpired) {
		t.Fatalf("expired assertion error = %v, want ErrExpired", err)
	}
}

func TestLifetimeLimit(t *testing.T) {
	c := newAssertionCache(t)
	a := testAssertion()
	a.ExpiresAt = 10301
	signed := mustSignAssertion(t, c, a)
	if _, err := c.Authenticate(signed); !errors.Is(err, impl.ErrLifetime) {
		t.Fatalf("lifetime error = %v, want ErrLifetime", err)
	}
	backwards := testAssertion()
	backwards.IssuedAt = 10020
	backwards.ExpiresAt = 10010
	signed = mustSignAssertion(t, c, backwards)
	if _, err := c.Authenticate(signed); !errors.Is(err, impl.ErrLifetime) {
		t.Fatalf("backwards lifetime error = %v, want ErrLifetime", err)
	}
}

func TestNotYetValid(t *testing.T) {
	c := newAssertionCache(t)
	a := testAssertion()
	a.IssuedAt = 10031
	a.ExpiresAt = 10500
	signed := mustSignAssertion(t, c, a)
	if _, err := c.Authenticate(signed); !errors.Is(err, impl.ErrNotYetValid) {
		t.Fatalf("future assertion error = %v, want ErrNotYetValid", err)
	}
}

func TestReplayRejected(t *testing.T) {
	c := newAssertionCache(t)
	signed := mustSignAssertion(t, c, testAssertion())
	if _, err := c.Authenticate(signed); err != nil {
		t.Fatalf("first Authenticate failed: %v", err)
	}
	if _, err := c.Authenticate(signed); !errors.Is(err, impl.ErrReplay) {
		t.Fatalf("second Authenticate error = %v, want ErrReplay", err)
	}
	stats := c.Stats()
	if stats.Accepted != 1 || stats.Rejected != 1 || stats.Cached != 1 {
		t.Fatalf("stats = %+v, want one accepted and one replay rejection", stats)
	}
}

func TestCacheFull(t *testing.T) {
	cfg := testAssertionConfig()
	cfg.MaxCacheEntries = 2
	c := impl.NewJwtClientAuthCache(cfg)
	c.SetNow(10000)
	if err := c.RegisterClient("client-a", []impl.ClientKey{{KID: "kid-1", Secret: []byte("secret-1"), Alg: "HS256"}}); err != nil {
		t.Fatalf("RegisterClient failed: %v", err)
	}
	first := testAssertion()
	first.JTI = "jti-1"
	if _, err := c.Authenticate(mustSignAssertion(t, c, first)); err != nil {
		t.Fatalf("first Authenticate failed: %v", err)
	}
	second := testAssertion()
	second.JTI = "jti-2"
	if _, err := c.Authenticate(mustSignAssertion(t, c, second)); err != nil {
		t.Fatalf("second Authenticate failed: %v", err)
	}
	third := testAssertion()
	third.JTI = "jti-3"
	if _, err := c.Authenticate(mustSignAssertion(t, c, third)); !errors.Is(err, impl.ErrCacheFull) {
		t.Fatalf("third Authenticate error = %v, want ErrCacheFull", err)
	}
	stats := c.Stats()
	if stats.Cached != 2 || stats.Accepted != 2 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want two cached and one rejection", stats)
	}
}

func TestConcurrentSameAssertion(t *testing.T) {
	c := newAssertionCache(t)
	signed := mustSignAssertion(t, c, testAssertion())
	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := c.Authenticate(signed)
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
			t.Fatalf("concurrent Authenticate error = %v, want ErrReplay", err)
		}
	}
	if accepted != 1 || replayed != workers-1 {
		t.Fatalf("concurrent result accepted=%d replayed=%d, want 1/%d", accepted, replayed, workers-1)
	}
	if stats := c.Stats(); stats.Accepted != 1 || stats.Rejected != workers-1 || stats.Cached != 1 {
		t.Fatalf("stats = %+v, want one accepted", stats)
	}
}

func TestSnapshotRestore(t *testing.T) {
	c := newAssertionCache(t)
	signed := mustSignAssertion(t, c, testAssertion())
	if _, err := c.Authenticate(signed); err != nil {
		t.Fatalf("Authenticate failed: %v", err)
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewJwtClientAuthCache(testAssertionConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != c.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), c.Config())
	}
	if restored.Stats() != c.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), c.Stats())
	}
	if !restored.Seen("client-a", "jti-1") {
		t.Fatal("restored cache lost the accepted one-time identifier")
	}
	if _, err := restored.Authenticate(signed); !errors.Is(err, impl.ErrReplay) {
		t.Fatalf("replay after restore error = %v, want ErrReplay", err)
	}
	second := testAssertion()
	second.JTI = "jti-2"
	if _, err := restored.Authenticate(mustSignAssertion(t, restored, second)); err != nil {
		t.Fatalf("new assertion after restore failed: %v", err)
	}
}

func TestRestoreRejectsMalformed(t *testing.T) {
	c := newAssertionCache(t)
	signed := mustSignAssertion(t, c, testAssertion())
	if _, err := c.Authenticate(signed); err != nil {
		t.Fatalf("Authenticate failed: %v", err)
	}
	before := c.Stats()
	if err := c.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := c.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("junk restore error = %v, want ErrBadSnapshot", err)
	}
	if after := c.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	second := testAssertion()
	second.JTI = "jti-2"
	if _, err := c.Authenticate(mustSignAssertion(t, c, second)); err != nil {
		t.Fatalf("Authenticate after bad restore failed: %v", err)
	}
}
