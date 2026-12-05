package task

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-auth-17"
)

func newHolderBinder(max int) *impl.SiopHolderBinder {
	return impl.NewSiopHolderBinder(impl.HolderConfig{MaxActiveChallenges: max})
}

func holderKey(keyID, material string) impl.HolderKey {
	return impl.HolderKey{KeyID: keyID, Algorithm: "ES256", Material: material}
}

func signHolderToken(t *testing.T, key impl.HolderKey, subject, relyingParty, challengeValue string) impl.SelfIssuedToken {
	t.Helper()
	message := subject + "\n" + relyingParty + "\n" + challengeValue + "\n" + key.KeyID
	mac := hmac.New(sha256.New, []byte(key.Material))
	mac.Write([]byte(message))
	return impl.SelfIssuedToken{
		Subject:        subject,
		RelyingParty:   relyingParty,
		ChallengeValue: challengeValue,
		PublicKey:      key,
		Signature:      base64.RawURLEncoding.EncodeToString(mac.Sum(nil)),
	}
}

func mustRegisterHolder(t *testing.T, b *impl.SiopHolderBinder, subject string, key impl.HolderKey) impl.HolderRegistration {
	t.Helper()
	registration, err := b.RegisterHolder(subject, key)
	if err != nil {
		t.Fatalf("RegisterHolder(%q) failed: %v", subject, err)
	}
	return registration
}

func mustIssueChallenge(t *testing.T, b *impl.SiopHolderBinder, subject, relyingParty string) impl.Challenge {
	t.Helper()
	challenge, err := b.IssueChallenge(subject, relyingParty)
	if err != nil {
		t.Fatalf("IssueChallenge(%q, %q) failed: %v", subject, relyingParty, err)
	}
	return challenge
}

func TestFingerprintStableAndKeySensitive(t *testing.T) {
	key := holderKey("key-1", "material-a")
	first, err := impl.Fingerprint(key)
	if err != nil || first == "" {
		t.Fatalf("Fingerprint = %q/%v, want a non-empty fingerprint", first, err)
	}
	second, err := impl.Fingerprint(key)
	if err != nil || second != first {
		t.Fatalf("second Fingerprint = %q/%v, want %q", second, err, first)
	}
	changed := key
	changed.Material = "material-b"
	third, err := impl.Fingerprint(changed)
	if err != nil || third == first {
		t.Fatalf("material change fingerprint = %q/%v, want a value different from %q", third, err, first)
	}
	if _, err := impl.Fingerprint(impl.HolderKey{KeyID: " "}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank key id error = %v, want ErrInvalidRequest", err)
	}
	if _, err := impl.Fingerprint(impl.HolderKey{KeyID: "key-1", Material: " "}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank material error = %v, want ErrInvalidRequest", err)
	}
}

func TestRegisterHolderValidatesAndIsIdempotent(t *testing.T) {
	b := newHolderBinder(2)
	if _, err := b.RegisterHolder(" ", holderKey("key-1", "material-a")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank subject error = %v, want ErrInvalidRequest", err)
	}
	if _, err := b.RegisterHolder("subject-1", impl.HolderKey{KeyID: "key-1"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("invalid key error = %v, want ErrInvalidRequest", err)
	}
	registration := mustRegisterHolder(t, b, "subject-1", holderKey("key-1", "material-a"))
	if registration.Subject != "subject-1" || registration.KeyID != "key-1" || registration.Generation != 1 || registration.Fingerprint == "" {
		t.Fatalf("registration = %+v, want subject-1/key-1 generation 1", registration)
	}
	again, err := b.RegisterHolder("subject-1", holderKey("key-1", "material-a"))
	if err != nil {
		t.Fatalf("idempotent registration failed: %v", err)
	}
	if again != registration {
		t.Fatalf("idempotent registration = %+v, want %+v", again, registration)
	}
	if stats := b.Stats(); stats.Subjects != 1 {
		t.Fatalf("stats after registration = %+v, want one subject", stats)
	}
	mustRegisterHolder(t, b, "subject-2", holderKey("key-2", "material-b"))
	if stats := b.Stats(); stats.Subjects != 2 {
		t.Fatalf("stats after second subject = %+v, want two subjects", stats)
	}
}

func TestRegisterHolderRejectsDifferentKey(t *testing.T) {
	b := newHolderBinder(2)
	mustRegisterHolder(t, b, "subject-1", holderKey("key-1", "material-a"))
	if _, err := b.RegisterHolder("subject-1", holderKey("key-2", "material-b")); !errors.Is(err, impl.ErrKeyMismatch) {
		t.Fatalf("second key registration error = %v, want ErrKeyMismatch", err)
	}
	again, err := b.RegisterHolder("subject-1", holderKey("key-1", "material-a"))
	if err != nil || again.KeyID != "key-1" || again.Generation != 1 {
		t.Fatalf("registration after rejection = %+v/%v, want the original key-1 generation 1", again, err)
	}
}

func TestRotateHolderKeyRequiresCurrentKey(t *testing.T) {
	b := newHolderBinder(2)
	if _, err := b.RotateHolderKey("subject-ghost", holderKey("key-1", "material-a"), holderKey("key-2", "material-b")); !errors.Is(err, impl.ErrSubjectUnknown) {
		t.Fatalf("unknown subject rotation error = %v, want ErrSubjectUnknown", err)
	}
	mustRegisterHolder(t, b, "subject-1", holderKey("key-1", "material-a"))
	if _, err := b.RotateHolderKey("subject-1", holderKey("key-1", "wrong"), holderKey("key-2", "material-b")); !errors.Is(err, impl.ErrKeyMismatch) {
		t.Fatalf("wrong current key error = %v, want ErrKeyMismatch", err)
	}
	if _, err := b.RotateHolderKey("subject-1", holderKey("key-1", "material-a"), holderKey("key-1", "material-a")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("same key rotation error = %v, want ErrInvalidRequest", err)
	}
	rotated, err := b.RotateHolderKey("subject-1", holderKey("key-1", "material-a"), holderKey("key-2", "material-b"))
	if err != nil {
		t.Fatalf("rotation failed: %v", err)
	}
	if rotated.KeyID != "key-2" || rotated.Generation != 2 || rotated.Fingerprint == "" {
		t.Fatalf("rotated registration = %+v, want key-2 generation 2", rotated)
	}
	if _, err := b.RotateHolderKey("subject-1", holderKey("key-1", "material-a"), holderKey("key-3", "material-c")); !errors.Is(err, impl.ErrKeyMismatch) {
		t.Fatalf("retired current key error = %v, want ErrKeyMismatch", err)
	}
}

func TestIssueChallengeRequiresRegistration(t *testing.T) {
	b := newHolderBinder(2)
	if _, err := b.IssueChallenge("subject-ghost", "rp-1"); !errors.Is(err, impl.ErrSubjectUnknown) {
		t.Fatalf("unknown subject challenge error = %v, want ErrSubjectUnknown", err)
	}
	mustRegisterHolder(t, b, "subject-1", holderKey("key-1", "material-a"))
	if _, err := b.IssueChallenge("subject-1", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank relying party error = %v, want ErrInvalidRequest", err)
	}
	challenge := mustIssueChallenge(t, b, "subject-1", "rp-1")
	if challenge.ChallengeID == "" || challenge.Subject != "subject-1" || challenge.RelyingParty != "rp-1" || challenge.Value == "" || challenge.Consumed {
		t.Fatalf("challenge = %+v, want a fresh challenge for subject-1/rp-1", challenge)
	}
	found, ok := b.ChallengeStatus(challenge.ChallengeID)
	if !ok || found.Value != challenge.Value || found.Subject != "subject-1" {
		t.Fatalf("ChallengeStatus = %+v/%v, want %+v", found, ok, challenge)
	}
	if _, ok := b.ChallengeStatus("challenge-ghost"); ok {
		t.Fatal("ChallengeStatus reported an unknown challenge")
	}
}

func TestIssueChallengeBudget(t *testing.T) {
	b := newHolderBinder(1)
	key := holderKey("key-1", "material-a")
	mustRegisterHolder(t, b, "subject-1", key)
	first := mustIssueChallenge(t, b, "subject-1", "rp-1")
	if _, err := b.IssueChallenge("subject-1", "rp-1"); !errors.Is(err, impl.ErrChallengeBudget) {
		t.Fatalf("second challenge error = %v, want ErrChallengeBudget", err)
	}
	token := signHolderToken(t, key, "subject-1", "rp-1", first.Value)
	if _, err := b.VerifyToken(token); err != nil {
		t.Fatalf("VerifyToken failed: %v", err)
	}
	if _, err := b.IssueChallenge("subject-1", "rp-1"); err != nil {
		t.Fatalf("challenge after consumption failed: %v", err)
	}
	if stats := b.Stats(); stats.ActiveChallenges != 1 {
		t.Fatalf("active challenges = %d, want 1", stats.ActiveChallenges)
	}
}

func TestVerifyTokenAcceptsValidAssertion(t *testing.T) {
	b := newHolderBinder(2)
	key := holderKey("key-1", "material-a")
	mustRegisterHolder(t, b, "subject-1", key)
	challenge := mustIssueChallenge(t, b, "subject-1", "rp-1")
	assertion, err := b.VerifyToken(signHolderToken(t, key, "subject-1", "rp-1", challenge.Value))
	if err != nil {
		t.Fatalf("VerifyToken failed: %v", err)
	}
	if assertion.Subject != "subject-1" || assertion.KeyID != "key-1" || assertion.Fingerprint == "" || assertion.RelyingParty != "rp-1" || assertion.Generation != 1 {
		t.Fatalf("assertion = %+v, want subject-1/key-1 generation 1 for rp-1", assertion)
	}
	status, ok := b.ChallengeStatus(challenge.ChallengeID)
	if !ok || !status.Consumed {
		t.Fatalf("challenge status = %+v/%v, want a consumed challenge", status, ok)
	}
	stats := b.Stats()
	if stats.Authenticated != 1 || stats.Rejected != 0 || stats.ActiveChallenges != 0 {
		t.Fatalf("stats = %+v, want one authentication and no active challenge", stats)
	}
}

func TestVerifyTokenRejectsBadSignature(t *testing.T) {
	b := newHolderBinder(2)
	key := holderKey("key-1", "material-a")
	mustRegisterHolder(t, b, "subject-1", key)
	challenge := mustIssueChallenge(t, b, "subject-1", "rp-1")
	token := signHolderToken(t, key, "subject-1", "rp-1", challenge.Value)
	token.Signature = base64.RawURLEncoding.EncodeToString([]byte("tampered"))
	if _, err := b.VerifyToken(token); !errors.Is(err, impl.ErrSignatureInvalid) {
		t.Fatalf("tampered signature error = %v, want ErrSignatureInvalid", err)
	}
	status, ok := b.ChallengeStatus(challenge.ChallengeID)
	if !ok || status.Consumed {
		t.Fatalf("challenge after bad signature = %+v/%v, want an unconsumed challenge", status, ok)
	}
	if stats := b.Stats(); stats.Rejected != 1 || stats.Authenticated != 0 {
		t.Fatalf("stats after bad signature = %+v, want one rejection", stats)
	}
	if _, err := b.VerifyToken(signHolderToken(t, key, "subject-1", "rp-1", challenge.Value)); err != nil {
		t.Fatalf("VerifyToken after bad signature failed: %v", err)
	}
}

func TestVerifyTokenRejectsUnknownSubject(t *testing.T) {
	b := newHolderBinder(2)
	token := signHolderToken(t, holderKey("key-1", "material-a"), "subject-ghost", "rp-1", "challenge-1")
	if _, err := b.VerifyToken(token); !errors.Is(err, impl.ErrSubjectUnknown) {
		t.Fatalf("unknown subject error = %v, want ErrSubjectUnknown", err)
	}
}

func TestVerifyTokenConsumesChallengeOnce(t *testing.T) {
	b := newHolderBinder(2)
	key := holderKey("key-1", "material-a")
	mustRegisterHolder(t, b, "subject-1", key)
	challenge := mustIssueChallenge(t, b, "subject-1", "rp-1")
	token := signHolderToken(t, key, "subject-1", "rp-1", challenge.Value)
	if _, err := b.VerifyToken(token); err != nil {
		t.Fatalf("first VerifyToken failed: %v", err)
	}
	if _, err := b.VerifyToken(token); !errors.Is(err, impl.ErrChallengeConsumed) {
		t.Fatalf("second VerifyToken error = %v, want ErrChallengeConsumed", err)
	}
	if stats := b.Stats(); stats.Authenticated != 1 {
		t.Fatalf("authenticated = %d, want 1", stats.Authenticated)
	}
}

func TestVerifyTokenRejectsUnknownChallengeValue(t *testing.T) {
	b := newHolderBinder(2)
	key := holderKey("key-1", "material-a")
	mustRegisterHolder(t, b, "subject-1", key)
	mustIssueChallenge(t, b, "subject-1", "rp-1")
	token := signHolderToken(t, key, "subject-1", "rp-1", "challenge-unknown")
	if _, err := b.VerifyToken(token); !errors.Is(err, impl.ErrChallengeNotFound) {
		t.Fatalf("unknown challenge error = %v, want ErrChallengeNotFound", err)
	}
}

func TestRotateClearsPendingChallenges(t *testing.T) {
	b := newHolderBinder(2)
	oldKey := holderKey("key-1", "material-a")
	newKey := holderKey("key-2", "material-b")
	mustRegisterHolder(t, b, "subject-1", oldKey)
	stale := mustIssueChallenge(t, b, "subject-1", "rp-1")
	if _, err := b.RotateHolderKey("subject-1", oldKey, newKey); err != nil {
		t.Fatalf("rotation failed: %v", err)
	}
	if _, ok := b.ChallengeStatus(stale.ChallengeID); ok {
		t.Fatal("rotation kept a pending challenge")
	}
	if _, err := b.VerifyToken(signHolderToken(t, newKey, "subject-1", "rp-1", stale.Value)); !errors.Is(err, impl.ErrChallengeNotFound) {
		t.Fatalf("stale challenge after rotation error = %v, want ErrChallengeNotFound", err)
	}
	fresh := mustIssueChallenge(t, b, "subject-1", "rp-2")
	assertion, err := b.VerifyToken(signHolderToken(t, newKey, "subject-1", "rp-2", fresh.Value))
	if err != nil {
		t.Fatalf("VerifyToken with rotated key failed: %v", err)
	}
	if assertion.Generation != 2 || assertion.KeyID != "key-2" {
		t.Fatalf("assertion after rotation = %+v, want key-2 generation 2", assertion)
	}
}

func TestConcurrentVerifySingleSuccess(t *testing.T) {
	b := newHolderBinder(2)
	key := holderKey("key-1", "material-a")
	mustRegisterHolder(t, b, "subject-1", key)
	challenge := mustIssueChallenge(t, b, "subject-1", "rp-1")
	token := signHolderToken(t, key, "subject-1", "rp-1", challenge.Value)

	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := b.VerifyToken(token)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	success := 0
	consumed := 0
	for err := range errs {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrChallengeConsumed):
			consumed++
		default:
			t.Fatalf("concurrent verify error = %v, want nil or ErrChallengeConsumed", err)
		}
	}
	if success != 1 || consumed != workers-1 {
		t.Fatalf("success/consumed = %d/%d, want 1/%d", success, consumed, workers-1)
	}
	if stats := b.Stats(); stats.Authenticated != 1 || stats.ActiveChallenges != 0 {
		t.Fatalf("stats after concurrent verify = %+v, want one authentication", stats)
	}
}

func TestRevokeSubjectBlocksTokensAndChallenges(t *testing.T) {
	b := newHolderBinder(2)
	key := holderKey("key-1", "material-a")
	mustRegisterHolder(t, b, "subject-1", key)
	challenge := mustIssueChallenge(t, b, "subject-1", "rp-1")
	if err := b.RevokeSubject("subject-1"); err != nil {
		t.Fatalf("RevokeSubject failed: %v", err)
	}
	if _, err := b.VerifyToken(signHolderToken(t, key, "subject-1", "rp-1", challenge.Value)); !errors.Is(err, impl.ErrSubjectUnknown) {
		t.Fatalf("verify after revoke error = %v, want ErrSubjectUnknown", err)
	}
	if _, err := b.IssueChallenge("subject-1", "rp-1"); !errors.Is(err, impl.ErrSubjectUnknown) {
		t.Fatalf("challenge after revoke error = %v, want ErrSubjectUnknown", err)
	}
	if _, ok := b.ChallengeStatus(challenge.ChallengeID); ok {
		t.Fatal("revoke kept a challenge")
	}
	if err := b.RevokeSubject("subject-1"); !errors.Is(err, impl.ErrSubjectUnknown) {
		t.Fatalf("second revoke error = %v, want ErrSubjectUnknown", err)
	}
	if stats := b.Stats(); stats.Subjects != 0 {
		t.Fatalf("subjects after revoke = %d, want 0", stats.Subjects)
	}
}

func TestSnapshotRestorePreservesHolderState(t *testing.T) {
	b := newHolderBinder(4)
	key := holderKey("key-1", "material-a")
	mustRegisterHolder(t, b, "subject-1", key)
	used := mustIssueChallenge(t, b, "subject-1", "rp-1")
	if _, err := b.VerifyToken(signHolderToken(t, key, "subject-1", "rp-1", used.Value)); err != nil {
		t.Fatalf("VerifyToken failed: %v", err)
	}
	pending := mustIssueChallenge(t, b, "subject-1", "rp-2")
	before := b.Stats()
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newHolderBinder(99)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != b.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), b.Config())
	}
	if after := restored.Stats(); after != before {
		t.Fatalf("restored stats = %+v, want %+v", after, before)
	}
	if _, ok := restored.ChallengeStatus(pending.ChallengeID); !ok {
		t.Fatal("restored binder lost a pending challenge")
	}
	if _, err := restored.VerifyToken(signHolderToken(t, key, "subject-1", "rp-2", pending.Value)); err != nil {
		t.Fatalf("VerifyToken after restore failed: %v", err)
	}
	if _, err := restored.VerifyToken(signHolderToken(t, key, "subject-1", "rp-1", used.Value)); !errors.Is(err, impl.ErrChallengeConsumed) {
		t.Fatalf("consumed challenge after restore error = %v, want ErrChallengeConsumed", err)
	}
	afterVerify := restored.Stats()
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if again := restored.Stats(); again != afterVerify {
		t.Fatalf("stats after bad restore = %+v, want %+v", again, afterVerify)
	}
	status, ok := restored.ChallengeStatus(pending.ChallengeID)
	if !ok || !status.Consumed {
		t.Fatalf("pending challenge after bad restore = %+v/%v, want a consumed challenge", status, ok)
	}
}
