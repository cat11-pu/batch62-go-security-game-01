package task

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	impl "gsb/batch62-go-safety-auth-02"
)

var (
	scramNow     = time.Date(2026, 11, 21, 10, 0, 0, 0, time.UTC)
	scramSalt    = []byte("scram-salt-01")
	scramSalted  = []byte("salted-password-01")
	scramBinding = []byte("tls-channel-binding-01")
)

func newScramBinder(minIterations int, requireBinding bool) *impl.ScramChannelBinder {
	b := impl.NewScramChannelBinder(impl.ScramConfig{
		MinIterations:         minIterations,
		RequireChannelBinding: requireBinding,
		ExchangeTTL:           5 * time.Minute,
		MaxBindingBytes:       64,
	})
	b.SetNow(scramNow)
	return b
}

func mustCredential(t *testing.T, b *impl.ScramChannelBinder, id string, iterations int) {
	t.Helper()
	err := b.RegisterCredential(impl.ScramCredential{
		ID:             id,
		Salt:           scramSalt,
		SaltedPassword: scramSalted,
		Iterations:     iterations,
	})
	if err != nil {
		t.Fatalf("RegisterCredential(%q) failed: %v", id, err)
	}
}

func mustBeginScram(t *testing.T, b *impl.ScramChannelBinder, id, clientFirst, clientNonce string, binding []byte) impl.ServerFirst {
	t.Helper()
	sf, err := b.Begin(id, clientFirst, clientNonce, binding)
	if err != nil {
		t.Fatalf("Begin(%q) failed: %v", id, err)
	}
	return sf
}

func hmacSHA256(key, data []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(data)
	return mac.Sum(nil)
}

func scramAuthMessage(clientFirst, serverFirst, finalWithoutProof string) string {
	return clientFirst + "," + serverFirst + "," + finalWithoutProof
}

func scramClientProof(saltedPassword []byte, authMessage string) []byte {
	clientKey := hmacSHA256(saltedPassword, []byte("Client Key"))
	stored := sha256.Sum256(clientKey)
	signature := hmacSHA256(stored[:], []byte(authMessage))
	proof := make([]byte, len(clientKey))
	for i := range clientKey {
		proof[i] = clientKey[i] ^ signature[i]
	}
	return proof
}

func scramServerSignature(saltedPassword []byte, authMessage string) []byte {
	serverKey := hmacSHA256(saltedPassword, []byte("Server Key"))
	return hmacSHA256(serverKey, []byte(authMessage))
}

func scramFinalWithoutProof(binding []byte, nonce string) string {
	return "c=" + base64.StdEncoding.EncodeToString(binding) + ",r=" + nonce
}

func scramFinal(sf impl.ServerFirst, clientFirst string, binding []byte, nonce string, proofOverride []byte) string {
	without := scramFinalWithoutProof(binding, nonce)
	proof := scramClientProof(scramSalted, scramAuthMessage(clientFirst, sf.Message, without))
	if proofOverride != nil {
		proof = proofOverride
	}
	return without + ",p=" + base64.StdEncoding.EncodeToString(proof)
}

func scramMessageFields(msg string) map[string]string {
	fields := make(map[string]string)
	for _, part := range strings.Split(msg, ",") {
		if i := strings.Index(part, "="); i >= 0 {
			fields[part[:i]] = part[i+1:]
		}
	}
	return fields
}

func TestRegisterCredentialValidates(t *testing.T) {
	b := newScramBinder(4096, false)
	if err := b.RegisterCredential(impl.ScramCredential{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty credential error = %v, want ErrInvalidRequest", err)
	}
	if err := b.RegisterCredential(impl.ScramCredential{ID: "alice", Salt: scramSalt, SaltedPassword: scramSalted}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero iterations error = %v, want ErrInvalidRequest", err)
	}
	if err := b.RegisterCredential(impl.ScramCredential{ID: "alice", SaltedPassword: scramSalted, Iterations: 4096}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty salt error = %v, want ErrInvalidRequest", err)
	}
	if err := b.RegisterCredential(impl.ScramCredential{ID: "alice", Salt: scramSalt, Iterations: 4096}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty salted password error = %v, want ErrInvalidRequest", err)
	}
	mustCredential(t, b, "alice", 4096)
	if err := b.RegisterCredential(impl.ScramCredential{ID: "alice", Salt: scramSalt, SaltedPassword: scramSalted, Iterations: 4096}); !errors.Is(err, impl.ErrCredentialExists) {
		t.Fatalf("duplicate credential error = %v, want ErrCredentialExists", err)
	}
	cred, ok := b.Credential("alice")
	if !ok || cred.ID != "alice" || cred.Iterations != 4096 || !bytes.Equal(cred.Salt, scramSalt) {
		t.Fatalf("credential = %+v/%v, want alice with the registered salt", cred, ok)
	}
}

func TestBeginRejectsUnknownCredentialAndBlankInput(t *testing.T) {
	b := newScramBinder(4096, false)
	if _, err := b.Begin("ghost", "n=user,r=clientnonce", "clientnonce", nil); !errors.Is(err, impl.ErrCredentialUnknown) {
		t.Fatalf("unknown credential error = %v, want ErrCredentialUnknown", err)
	}
	mustCredential(t, b, "alice", 4096)
	if _, err := b.Begin("alice", "", "clientnonce", nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank client-first error = %v, want ErrInvalidRequest", err)
	}
	if _, err := b.Begin("alice", "n=user,r=clientnonce", "", nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank client nonce error = %v, want ErrInvalidRequest", err)
	}
	if stats := b.Stats(); stats.Pending != 0 {
		t.Fatalf("pending = %d, want 0", stats.Pending)
	}
}

func TestBeginEnforcesIterationFloor(t *testing.T) {
	b := newScramBinder(4096, false)
	mustCredential(t, b, "legacy", 1024)
	if _, err := b.Begin("legacy", "n=user,r=clientnonce", "clientnonce", nil); !errors.Is(err, impl.ErrWeakIterations) {
		t.Fatalf("weak iteration error = %v, want ErrWeakIterations", err)
	}
	if stats := b.Stats(); stats.Pending != 0 {
		t.Fatalf("pending after weak start = %d, want 0", stats.Pending)
	}
	mustCredential(t, b, "modern", 4096)
	if _, err := b.Begin("modern", "n=user,r=clientnonce", "clientnonce", nil); err != nil {
		t.Fatalf("Begin at the floor failed: %v", err)
	}
}

func TestBeginCreatesServerFirstMessage(t *testing.T) {
	b := newScramBinder(4096, false)
	mustCredential(t, b, "alice", 4096)
	sf := mustBeginScram(t, b, "alice", "n=user,r=clientnonce", "clientnonce", nil)
	if sf.ExchangeID == "" || sf.CredentialID != "alice" || sf.Iterations != 4096 {
		t.Fatalf("server-first = %+v, want a handle for alice at 4096", sf)
	}
	if !strings.HasPrefix(sf.CombinedNonce, "clientnonce") || len(sf.CombinedNonce) <= len("clientnonce") {
		t.Fatalf("combined nonce = %q, want the client nonce as prefix plus server material", sf.CombinedNonce)
	}
	fields := scramMessageFields(sf.Message)
	if fields["r"] != sf.CombinedNonce {
		t.Fatalf("message nonce = %q, want %q", fields["r"], sf.CombinedNonce)
	}
	if fields["i"] != "4096" {
		t.Fatalf("message iterations = %q, want 4096", fields["i"])
	}
	if fields["s"] != base64.StdEncoding.EncodeToString(scramSalt) {
		t.Fatalf("message salt = %q, want %q", fields["s"], base64.StdEncoding.EncodeToString(scramSalt))
	}
	if !bytes.Equal(sf.Salt, scramSalt) || sf.Message == "" {
		t.Fatalf("server-first = %+v, want the registered salt and a message", sf)
	}
	if _, ok := b.Lookup(sf.ExchangeID); !ok {
		t.Fatal("Lookup missed the new exchange")
	}
	if stats := b.Stats(); stats.Credentials != 1 || stats.Pending != 1 {
		t.Fatalf("stats = %+v, want one credential and one pending exchange", stats)
	}
}

func TestBeginAllowsEmptyBindingWhenNotRequired(t *testing.T) {
	b := newScramBinder(4096, false)
	mustCredential(t, b, "alice", 4096)
	sf := mustBeginScram(t, b, "alice", "n=user,r=clientnonce", "clientnonce", nil)
	final := scramFinal(sf, "n=user,r=clientnonce", nil, sf.CombinedNonce, nil)
	result, err := b.Finish(sf.ExchangeID, final)
	if err != nil {
		t.Fatalf("Finish without binding failed: %v", err)
	}
	if !result.Authenticated || len(result.ChannelBinding) != 0 {
		t.Fatalf("result = %+v, want an authenticated exchange with empty binding", result)
	}
}

func TestFinishAuthenticatesWithValidProof(t *testing.T) {
	b := newScramBinder(4096, false)
	mustCredential(t, b, "alice", 4096)
	sf := mustBeginScram(t, b, "alice", "n=user,r=clientnonce", "clientnonce", scramBinding)
	without := scramFinalWithoutProof(scramBinding, sf.CombinedNonce)
	final := scramFinal(sf, "n=user,r=clientnonce", scramBinding, sf.CombinedNonce, nil)
	result, err := b.Finish(sf.ExchangeID, final)
	if err != nil {
		t.Fatalf("Finish failed: %v", err)
	}
	if !result.Authenticated || result.CredentialID != "alice" || !bytes.Equal(result.ChannelBinding, scramBinding) {
		t.Fatalf("result = %+v, want alice authenticated with the bound channel", result)
	}
	wantSignature := scramServerSignature(scramSalted, scramAuthMessage("n=user,r=clientnonce", sf.Message, without))
	if !bytes.Equal(result.ServerSignature, wantSignature) {
		t.Fatalf("server signature = %x, want %x", result.ServerSignature, wantSignature)
	}
	if stats := b.Stats(); stats.Pending != 0 || stats.Authenticated != 1 {
		t.Fatalf("stats = %+v, want no pending and one authenticated", stats)
	}
}

func TestFinishRejectsWrongNonce(t *testing.T) {
	b := newScramBinder(4096, false)
	mustCredential(t, b, "alice", 4096)
	sf := mustBeginScram(t, b, "alice", "n=user,r=clientnonce", "clientnonce", scramBinding)
	badNonce := sf.CombinedNonce + "x"
	final := scramFinal(sf, "n=user,r=clientnonce", scramBinding, badNonce, nil)
	if _, err := b.Finish(sf.ExchangeID, final); !errors.Is(err, impl.ErrNonceMismatch) {
		t.Fatalf("wrong nonce error = %v, want ErrNonceMismatch", err)
	}
	if stats := b.Stats(); stats.Pending != 1 {
		t.Fatalf("pending after nonce rejection = %d, want 1", stats.Pending)
	}
}

func TestFinishRejectsBindingSubstitution(t *testing.T) {
	b := newScramBinder(4096, false)
	mustCredential(t, b, "alice", 4096)
	sf := mustBeginScram(t, b, "alice", "n=user,r=clientnonce", "clientnonce", scramBinding)
	substituted := []byte("tls-channel-binding-02")
	final := scramFinal(sf, "n=user,r=clientnonce", substituted, sf.CombinedNonce, nil)
	if _, err := b.Finish(sf.ExchangeID, final); !errors.Is(err, impl.ErrChannelBindingMismatch) {
		t.Fatalf("binding substitution error = %v, want ErrChannelBindingMismatch", err)
	}
	if stats := b.Stats(); stats.Pending != 1 {
		t.Fatalf("pending after binding rejection = %d, want 1", stats.Pending)
	}
}

func TestFinishRejectsWrongProof(t *testing.T) {
	b := newScramBinder(4096, false)
	mustCredential(t, b, "alice", 4096)
	sf := mustBeginScram(t, b, "alice", "n=user,r=clientnonce", "clientnonce", scramBinding)
	without := scramFinalWithoutProof(scramBinding, sf.CombinedNonce)
	proof := scramClientProof(scramSalted, scramAuthMessage("n=user,r=clientnonce", sf.Message, without))
	proof[0] ^= 0xff
	final := without + ",p=" + base64.StdEncoding.EncodeToString(proof)
	if _, err := b.Finish(sf.ExchangeID, final); !errors.Is(err, impl.ErrProofMismatch) {
		t.Fatalf("wrong proof error = %v, want ErrProofMismatch", err)
	}
}

func TestFinishIsOneShot(t *testing.T) {
	b := newScramBinder(4096, false)
	mustCredential(t, b, "alice", 4096)
	sf := mustBeginScram(t, b, "alice", "n=user,r=clientnonce", "clientnonce", scramBinding)
	final := scramFinal(sf, "n=user,r=clientnonce", scramBinding, sf.CombinedNonce, nil)
	if _, err := b.Finish(sf.ExchangeID, final); err != nil {
		t.Fatalf("first Finish failed: %v", err)
	}
	if _, err := b.Finish(sf.ExchangeID, final); !errors.Is(err, impl.ErrExchangeConsumed) {
		t.Fatalf("second Finish error = %v, want ErrExchangeConsumed", err)
	}
	if stats := b.Stats(); stats.Authenticated != 1 || stats.Pending != 0 {
		t.Fatalf("stats = %+v, want one authenticated and no pending", stats)
	}
}

func TestFinishRejectsUnknownExchangeAndMalformedFinal(t *testing.T) {
	b := newScramBinder(4096, false)
	mustCredential(t, b, "alice", 4096)
	if _, err := b.Finish("exchange-missing", "c=,r=x,p=y"); !errors.Is(err, impl.ErrExchangeUnknown) {
		t.Fatalf("unknown exchange error = %v, want ErrExchangeUnknown", err)
	}
	if _, err := b.Finish("", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank finish error = %v, want ErrInvalidRequest", err)
	}
	sf := mustBeginScram(t, b, "alice", "n=user,r=clientnonce", "clientnonce", scramBinding)
	if _, err := b.Finish(sf.ExchangeID, "r="+sf.CombinedNonce+",p=zzz"); !errors.Is(err, impl.ErrMalformedFinal) {
		t.Fatalf("missing c error = %v, want ErrMalformedFinal", err)
	}
	if _, err := b.Finish(sf.ExchangeID, "c=,p=zzz"); !errors.Is(err, impl.ErrMalformedFinal) {
		t.Fatalf("missing r error = %v, want ErrMalformedFinal", err)
	}
}

func TestFinishRejectsExpiredExchange(t *testing.T) {
	b := newScramBinder(4096, false)
	mustCredential(t, b, "alice", 4096)
	sf := mustBeginScram(t, b, "alice", "n=user,r=clientnonce", "clientnonce", scramBinding)
	final := scramFinal(sf, "n=user,r=clientnonce", scramBinding, sf.CombinedNonce, nil)
	b.SetNow(scramNow.Add(6 * time.Minute))
	if _, err := b.Finish(sf.ExchangeID, final); !errors.Is(err, impl.ErrExchangeExpired) {
		t.Fatalf("expired exchange error = %v, want ErrExchangeExpired", err)
	}
	if stats := b.Stats(); stats.Pending != 0 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want no pending and one rejection", stats)
	}
}

func TestConcurrentFinishOnlyOneSucceeds(t *testing.T) {
	b := newScramBinder(4096, false)
	mustCredential(t, b, "alice", 4096)
	sf := mustBeginScram(t, b, "alice", "n=user,r=clientnonce", "clientnonce", scramBinding)
	final := scramFinal(sf, "n=user,r=clientnonce", scramBinding, sf.CombinedNonce, nil)

	const workers = 16
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := b.Finish(sf.ExchangeID, final)
			results <- err
		}()
	}
	wg.Wait()
	close(results)

	successes := 0
	for err := range results {
		if err == nil {
			successes++
			continue
		}
		if !errors.Is(err, impl.ErrExchangeConsumed) {
			t.Fatalf("concurrent finish error = %v, want nil or ErrExchangeConsumed", err)
		}
	}
	if successes != 1 {
		t.Fatalf("successful finishes = %d, want 1", successes)
	}
	if stats := b.Stats(); stats.Authenticated != 1 {
		t.Fatalf("authenticated = %d, want 1", stats.Authenticated)
	}
}

func TestSnapshotRestorePreservesExchanges(t *testing.T) {
	b := newScramBinder(4096, false)
	mustCredential(t, b, "alice", 4096)

	first := mustBeginScram(t, b, "alice", "n=user,r=clientnonce", "clientnonce", scramBinding)
	firstFinal := scramFinal(first, "n=user,r=clientnonce", scramBinding, first.CombinedNonce, nil)
	if _, err := b.Finish(first.ExchangeID, firstFinal); err != nil {
		t.Fatalf("first Finish failed: %v", err)
	}
	second := mustBeginScram(t, b, "alice", "n=user,r=secondnonce", "secondnonce", scramBinding)
	secondFinal := scramFinal(second, "n=user,r=secondnonce", scramBinding, second.CombinedNonce, nil)

	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewScramChannelBinder(impl.ScramConfig{})
	restored.SetNow(scramNow)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != b.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), b.Config())
	}
	if _, err := restored.Finish(first.ExchangeID, firstFinal); !errors.Is(err, impl.ErrExchangeConsumed) {
		t.Fatalf("replayed exchange error = %v, want ErrExchangeConsumed", err)
	}
	if _, err := restored.Finish(second.ExchangeID, secondFinal); err != nil {
		t.Fatalf("pending exchange after restore failed: %v", err)
	}
	next := mustBeginScram(t, restored, "alice", "n=user,r=thirdnonce", "thirdnonce", scramBinding)
	if next.ExchangeID == first.ExchangeID || next.ExchangeID == second.ExchangeID {
		t.Fatalf("new exchange reused restored handle %q", next.ExchangeID)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	b := newScramBinder(4096, false)
	mustCredential(t, b, "alice", 4096)
	sf := mustBeginScram(t, b, "alice", "n=user,r=clientnonce", "clientnonce", scramBinding)
	final := scramFinal(sf, "n=user,r=clientnonce", scramBinding, sf.CombinedNonce, nil)
	if err := b.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	if err := b.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil Restore error = %v, want ErrBadSnapshot", err)
	}
	if _, err := b.Finish(sf.ExchangeID, final); err != nil {
		t.Fatalf("exchange after bad restore failed: %v", err)
	}
}
