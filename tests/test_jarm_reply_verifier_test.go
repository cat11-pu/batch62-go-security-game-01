package task

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"sync"
	"testing"
	"time"

	impl "gsb/batch62-go-safety-auth-12"
)

const (
	jarmSecret   = "0123456789abcdef"
	jarmIssuer   = "issuer-1"
	jarmAudience = "aud-1"
)

var jarmNow = time.Date(2026, 10, 6, 10, 0, 0, 0, time.UTC)

func newJarmVerifier(cfg impl.JarmConfig) *impl.JarmReplyVerifier {
	v := impl.NewJarmReplyVerifier(cfg)
	v.SetNow(jarmNow)
	return v
}

func jarmConfig() impl.JarmConfig {
	return impl.JarmConfig{
		Issuer:     jarmIssuer,
		Audience:   jarmAudience,
		MaxAge:     5 * time.Minute,
		MaxPending: 2,
	}
}

func signReply(secret, kid, alg string, claims map[string]any) string {
	header := map[string]any{"alg": alg, "typ": "JWT", "kid": kid}
	headerJSON, _ := json.Marshal(header)
	payloadJSON, _ := json.Marshal(claims)
	headerPart := base64.RawURLEncoding.EncodeToString(headerJSON)
	payloadPart := base64.RawURLEncoding.EncodeToString(payloadJSON)
	signingInput := headerPart + "." + payloadPart
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(signingInput))
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func jarmClaims(issuer, audience, state, nonce, jti string, issuedAt, expiresAt time.Time) map[string]any {
	return map[string]any{
		"iss":   issuer,
		"aud":   audience,
		"sub":   "subject-1",
		"iat":   issuedAt.Unix(),
		"exp":   expiresAt.Unix(),
		"jti":   jti,
		"nonce": nonce,
		"state": state,
	}
}

func callbackQuery(reply, state string) string {
	return url.Values{"reply": {reply}, "state": {state}}.Encode()
}

func mustBeginAuth(t *testing.T, v *impl.JarmReplyVerifier, state, nonce string) {
	t.Helper()
	if _, err := v.BeginAuthorization(state, nonce); err != nil {
		t.Fatalf("BeginAuthorization(%q) failed: %v", state, err)
	}
}

func mustHandleCallback(t *testing.T, v *impl.JarmReplyVerifier, query string) impl.AuthGrant {
	t.Helper()
	grant, err := v.HandleCallback(query)
	if err != nil {
		t.Fatalf("HandleCallback failed: %v", err)
	}
	return grant
}

func TestRegisterSigningKeyValidation(t *testing.T) {
	v := newJarmVerifier(jarmConfig())
	if err := v.RegisterSigningKey(" ", jarmSecret); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("blank key id error = %v, want ErrInvalidKey", err)
	}
	if err := v.RegisterSigningKey("kid-1", "short"); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("short secret error = %v, want ErrInvalidKey", err)
	}
	if err := v.RegisterSigningKey("kid-1", jarmSecret); err != nil {
		t.Fatalf("RegisterSigningKey failed: %v", err)
	}
	if stats := v.Stats(); stats.SigningKeys != 1 {
		t.Fatalf("SigningKeys = %d, want 1", stats.SigningKeys)
	}
	if err := v.RevokeSigningKey("kid-ghost"); !errors.Is(err, impl.ErrUnknownSigningKey) {
		t.Fatalf("revoke unknown key error = %v, want ErrUnknownSigningKey", err)
	}
}

func TestRegisterSigningKeyRotationReplacesSecret(t *testing.T) {
	v := newJarmVerifier(jarmConfig())
	if err := v.RegisterSigningKey("kid-1", jarmSecret); err != nil {
		t.Fatalf("RegisterSigningKey failed: %v", err)
	}
	mustBeginAuth(t, v, "state-1", "nonce-1")
	claims := jarmClaims(jarmIssuer, jarmAudience, "state-1", "nonce-1", "jti-1", jarmNow, jarmNow.Add(time.Minute))
	if _, err := v.HandleCallback(callbackQuery(signReply(jarmSecret, "kid-1", "HS256", claims), "state-1")); err != nil {
		t.Fatalf("callback before rotation failed: %v", err)
	}
	rotated := "fedcba9876543210"
	if err := v.RegisterSigningKey("kid-1", rotated); err != nil {
		t.Fatalf("rotation failed: %v", err)
	}
	if stats := v.Stats(); stats.SigningKeys != 1 {
		t.Fatalf("SigningKeys after rotation = %d, want 1", stats.SigningKeys)
	}
	mustBeginAuth(t, v, "state-2", "nonce-2")
	claims2 := jarmClaims(jarmIssuer, jarmAudience, "state-2", "nonce-2", "jti-2", jarmNow, jarmNow.Add(time.Minute))
	if _, err := v.HandleCallback(callbackQuery(signReply(jarmSecret, "kid-1", "HS256", claims2), "state-2")); !errors.Is(err, impl.ErrBadSignature) {
		t.Fatalf("old secret error = %v, want ErrBadSignature", err)
	}
	if pending, ok := v.LookupAuthorization("state-2"); !ok || pending.Used {
		t.Fatalf("pending after bad signature = %+v/%v, want unused", pending, ok)
	}
	if _, err := v.HandleCallback(callbackQuery(signReply(rotated, "kid-1", "HS256", claims2), "state-2")); err != nil {
		t.Fatalf("callback with rotated secret failed: %v", err)
	}
}

func TestBeginAuthorizationValidationAndDuplicate(t *testing.T) {
	v := newJarmVerifier(jarmConfig())
	if _, err := v.BeginAuthorization("", "nonce-1"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank state error = %v, want ErrInvalidRequest", err)
	}
	if _, err := v.BeginAuthorization("state-1", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank nonce error = %v, want ErrInvalidRequest", err)
	}
	mustBeginAuth(t, v, "state-1", "nonce-1")
	if _, err := v.BeginAuthorization("state-1", "nonce-2"); !errors.Is(err, impl.ErrStateExists) {
		t.Fatalf("duplicate state error = %v, want ErrStateExists", err)
	}
	pending, ok := v.LookupAuthorization("state-1")
	if !ok || pending.Nonce != "nonce-1" || pending.Used {
		t.Fatalf("LookupAuthorization = %+v/%v, want unused nonce-1", pending, ok)
	}
}

func TestPendingBudgetAndAbandon(t *testing.T) {
	cfg := jarmConfig()
	cfg.MaxPending = 1
	v := newJarmVerifier(cfg)
	mustBeginAuth(t, v, "state-1", "nonce-1")
	if _, err := v.BeginAuthorization("state-2", "nonce-2"); !errors.Is(err, impl.ErrPendingBudget) {
		t.Fatalf("second pending error = %v, want ErrPendingBudget", err)
	}
	if err := v.AbandonAuthorization("state-1"); err != nil {
		t.Fatalf("AbandonAuthorization failed: %v", err)
	}
	if err := v.AbandonAuthorization("state-1"); err != nil {
		t.Fatalf("idempotent abandon failed: %v", err)
	}
	mustBeginAuth(t, v, "state-2", "nonce-2")
	if _, err := v.BeginAuthorization("state-1", "nonce-3"); !errors.Is(err, impl.ErrStateExists) {
		t.Fatalf("abandoned state reuse error = %v, want ErrStateExists", err)
	}
	if stats := v.Stats(); stats.Pending != 1 {
		t.Fatalf("Pending = %d, want 1", stats.Pending)
	}
}

func TestHandleCallbackHappyPathAndCodeConsumption(t *testing.T) {
	v := newJarmVerifier(jarmConfig())
	if err := v.RegisterSigningKey("kid-1", jarmSecret); err != nil {
		t.Fatalf("RegisterSigningKey failed: %v", err)
	}
	mustBeginAuth(t, v, "state-1", "nonce-1")
	claims := jarmClaims(jarmIssuer, jarmAudience, "state-1", "nonce-1", "jti-1", jarmNow, jarmNow.Add(time.Minute))
	grant := mustHandleCallback(t, v, callbackQuery(signReply(jarmSecret, "kid-1", "HS256", claims), "state-1"))
	if grant.Code == "" || grant.Issuer != jarmIssuer || grant.Subject != "subject-1" {
		t.Fatalf("grant = %+v, want code, issuer and subject", grant)
	}
	if stats := v.Stats(); stats.Pending != 0 || stats.ConsumedReplies != 1 || stats.Rejections != 0 {
		t.Fatalf("stats = %+v, want one consumed reply and no pending", stats)
	}
	tokens, err := v.ConsumeCode(grant.Code)
	if err != nil || tokens.Subject != "subject-1" || tokens.Issuer != jarmIssuer {
		t.Fatalf("ConsumeCode = %+v/%v, want token set", tokens, err)
	}
	if _, err := v.ConsumeCode(grant.Code); !errors.Is(err, impl.ErrCodeConsumed) {
		t.Fatalf("second ConsumeCode error = %v, want ErrCodeConsumed", err)
	}
	if _, err := v.ConsumeCode("code-ghost"); !errors.Is(err, impl.ErrUnknownCode) {
		t.Fatalf("unknown code error = %v, want ErrUnknownCode", err)
	}
}

func TestHandleCallbackRejectsMalformedRequests(t *testing.T) {
	v := newJarmVerifier(jarmConfig())
	mustBeginAuth(t, v, "state-1", "nonce-1")
	for _, query := range []string{
		"",
		"state=state-1",
		"reply=a&reply=b&state=state-1",
		"reply=a&state=state-1&state=state-2",
	} {
		if _, err := v.HandleCallback(query); !errors.Is(err, impl.ErrBadRequest) {
			t.Fatalf("HandleCallback(%q) error = %v, want ErrBadRequest", query, err)
		}
	}
	if pending, ok := v.LookupAuthorization("state-1"); !ok || pending.Used {
		t.Fatalf("pending after bad requests = %+v/%v, want unused", pending, ok)
	}
	if stats := v.Stats(); stats.Rejections != 4 {
		t.Fatalf("Rejections = %d, want 4", stats.Rejections)
	}
}

func TestHandleCallbackRejectsMalformedReply(t *testing.T) {
	v := newJarmVerifier(jarmConfig())
	mustBeginAuth(t, v, "state-1", "nonce-1")
	for _, reply := range []string{"not-a-jwt", "a.b", "!!!.???.###"} {
		if _, err := v.HandleCallback(callbackQuery(reply, "state-1")); !errors.Is(err, impl.ErrBadReply) {
			t.Fatalf("HandleCallback(%q) error = %v, want ErrBadReply", reply, err)
		}
	}
	if stats := v.Stats(); stats.Rejections != 3 || stats.ConsumedReplies != 0 {
		t.Fatalf("stats = %+v, want three rejections and no consumption", stats)
	}
}

func TestHandleCallbackRejectsNonHS256Algorithm(t *testing.T) {
	v := newJarmVerifier(jarmConfig())
	if err := v.RegisterSigningKey("kid-1", jarmSecret); err != nil {
		t.Fatalf("RegisterSigningKey failed: %v", err)
	}
	mustBeginAuth(t, v, "state-1", "nonce-1")
	claims := jarmClaims(jarmIssuer, jarmAudience, "state-1", "nonce-1", "jti-1", jarmNow, jarmNow.Add(time.Minute))
	if _, err := v.HandleCallback(callbackQuery(signReply(jarmSecret, "kid-1", "none", claims), "state-1")); !errors.Is(err, impl.ErrAlgorithmRejected) {
		t.Fatalf("alg none error = %v, want ErrAlgorithmRejected", err)
	}
	if _, err := v.HandleCallback(callbackQuery(signReply(jarmSecret, "kid-1", "HS512", claims), "state-1")); !errors.Is(err, impl.ErrAlgorithmRejected) {
		t.Fatalf("alg HS512 error = %v, want ErrAlgorithmRejected", err)
	}
}

func TestHandleCallbackRejectsUnknownKey(t *testing.T) {
	v := newJarmVerifier(jarmConfig())
	mustBeginAuth(t, v, "state-1", "nonce-1")
	claims := jarmClaims(jarmIssuer, jarmAudience, "state-1", "nonce-1", "jti-1", jarmNow, jarmNow.Add(time.Minute))
	if _, err := v.HandleCallback(callbackQuery(signReply(jarmSecret, "kid-ghost", "HS256", claims), "state-1")); !errors.Is(err, impl.ErrUnknownSigningKey) {
		t.Fatalf("unknown kid error = %v, want ErrUnknownSigningKey", err)
	}
}

func TestHandleCallbackRejectsTamperedSignature(t *testing.T) {
	v := newJarmVerifier(jarmConfig())
	if err := v.RegisterSigningKey("kid-1", jarmSecret); err != nil {
		t.Fatalf("RegisterSigningKey failed: %v", err)
	}
	mustBeginAuth(t, v, "state-1", "nonce-1")
	claims := jarmClaims(jarmIssuer, jarmAudience, "state-1", "nonce-1", "jti-1", jarmNow, jarmNow.Add(time.Minute))
	if _, err := v.HandleCallback(callbackQuery(signReply("wrong-secret-000", "kid-1", "HS256", claims), "state-1")); !errors.Is(err, impl.ErrBadSignature) {
		t.Fatalf("wrong secret error = %v, want ErrBadSignature", err)
	}
	if pending, ok := v.LookupAuthorization("state-1"); !ok || pending.Used {
		t.Fatalf("pending after tampered reply = %+v/%v, want unused", pending, ok)
	}
	if stats := v.Stats(); stats.ConsumedReplies != 0 || stats.Rejections != 1 {
		t.Fatalf("stats = %+v, want one rejection and no consumption", stats)
	}
}

func TestHandleCallbackRejectsIssuerAndAudienceMismatch(t *testing.T) {
	v := newJarmVerifier(jarmConfig())
	if err := v.RegisterSigningKey("kid-1", jarmSecret); err != nil {
		t.Fatalf("RegisterSigningKey failed: %v", err)
	}
	mustBeginAuth(t, v, "state-1", "nonce-1")
	claims := jarmClaims("issuer-other", jarmAudience, "state-1", "nonce-1", "jti-1", jarmNow, jarmNow.Add(time.Minute))
	if _, err := v.HandleCallback(callbackQuery(signReply(jarmSecret, "kid-1", "HS256", claims), "state-1")); !errors.Is(err, impl.ErrIssuerMismatch) {
		t.Fatalf("issuer mismatch error = %v, want ErrIssuerMismatch", err)
	}
	mustBeginAuth(t, v, "state-2", "nonce-2")
	claims2 := jarmClaims(jarmIssuer, "audience-other", "state-2", "nonce-2", "jti-2", jarmNow, jarmNow.Add(time.Minute))
	if _, err := v.HandleCallback(callbackQuery(signReply(jarmSecret, "kid-1", "HS256", claims2), "state-2")); !errors.Is(err, impl.ErrAudienceMismatch) {
		t.Fatalf("audience mismatch error = %v, want ErrAudienceMismatch", err)
	}
}

func TestHandleCallbackRejectsStateAndNonceMismatch(t *testing.T) {
	v := newJarmVerifier(jarmConfig())
	if err := v.RegisterSigningKey("kid-1", jarmSecret); err != nil {
		t.Fatalf("RegisterSigningKey failed: %v", err)
	}
	mustBeginAuth(t, v, "state-1", "nonce-1")
	claims := jarmClaims(jarmIssuer, jarmAudience, "state-other", "nonce-1", "jti-1", jarmNow, jarmNow.Add(time.Minute))
	if _, err := v.HandleCallback(callbackQuery(signReply(jarmSecret, "kid-1", "HS256", claims), "state-1")); !errors.Is(err, impl.ErrStateMismatch) {
		t.Fatalf("state mismatch error = %v, want ErrStateMismatch", err)
	}
	mustBeginAuth(t, v, "state-2", "nonce-2")
	claims2 := jarmClaims(jarmIssuer, jarmAudience, "state-2", "nonce-other", "jti-2", jarmNow, jarmNow.Add(time.Minute))
	if _, err := v.HandleCallback(callbackQuery(signReply(jarmSecret, "kid-1", "HS256", claims2), "state-2")); !errors.Is(err, impl.ErrNonceMismatch) {
		t.Fatalf("nonce mismatch error = %v, want ErrNonceMismatch", err)
	}
}

func TestHandleCallbackEnforcesReplyTimeWindow(t *testing.T) {
	cfg := jarmConfig()
	cfg.MaxPending = 8
	v := newJarmVerifier(cfg)
	if err := v.RegisterSigningKey("kid-1", jarmSecret); err != nil {
		t.Fatalf("RegisterSigningKey failed: %v", err)
	}
	cases := []struct {
		state   string
		nonce   string
		jti     string
		issued  time.Time
		expires time.Time
		want    error
	}{
		{"state-1", "nonce-1", "jti-1", jarmNow.Add(time.Minute), jarmNow.Add(2 * time.Minute), impl.ErrReplyNotYetValid},
		{"state-2", "nonce-2", "jti-2", jarmNow.Add(-5 * time.Minute), jarmNow, impl.ErrReplyExpired},
		{"state-3", "nonce-3", "jti-3", jarmNow.Add(-time.Minute), jarmNow.Add(10 * time.Minute), impl.ErrReplyWindowTooLong},
		{"state-4", "nonce-4", "jti-4", jarmNow, jarmNow, impl.ErrBadReply},
	}
	for _, tc := range cases {
		mustBeginAuth(t, v, tc.state, tc.nonce)
		claims := jarmClaims(jarmIssuer, jarmAudience, tc.state, tc.nonce, tc.jti, tc.issued, tc.expires)
		if _, err := v.HandleCallback(callbackQuery(signReply(jarmSecret, "kid-1", "HS256", claims), tc.state)); !errors.Is(err, tc.want) {
			t.Fatalf("%s error = %v, want %v", tc.state, err, tc.want)
		}
	}
}

func TestConcurrentCallbacksConsumeStateOnce(t *testing.T) {
	v := newJarmVerifier(jarmConfig())
	if err := v.RegisterSigningKey("kid-1", jarmSecret); err != nil {
		t.Fatalf("RegisterSigningKey failed: %v", err)
	}
	mustBeginAuth(t, v, "state-1", "nonce-1")
	first := signReply(jarmSecret, "kid-1", "HS256",
		jarmClaims(jarmIssuer, jarmAudience, "state-1", "nonce-1", "jti-1", jarmNow, jarmNow.Add(time.Minute)))
	second := signReply(jarmSecret, "kid-1", "HS256",
		jarmClaims(jarmIssuer, jarmAudience, "state-1", "nonce-1", "jti-2", jarmNow, jarmNow.Add(time.Minute)))
	const workers = 16
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		reply := first
		if i%2 == 1 {
			reply = second
		}
		wg.Add(1)
		go func(reply string) {
			defer wg.Done()
			_, err := v.HandleCallback(callbackQuery(reply, "state-1"))
			errs <- err
		}(reply)
	}
	wg.Wait()
	close(errs)
	successes := 0
	for err := range errs {
		if err == nil {
			successes++
			continue
		}
		if !errors.Is(err, impl.ErrStateUnknown) {
			t.Fatalf("losing callback error = %v, want ErrStateUnknown", err)
		}
	}
	if successes != 1 {
		t.Fatalf("successful callbacks = %d, want 1", successes)
	}
	if stats := v.Stats(); stats.ConsumedReplies != 1 || stats.Pending != 0 {
		t.Fatalf("stats = %+v, want one consumed reply and no pending", stats)
	}
}

func TestSnapshotRestorePreservesPendingAndConsumedState(t *testing.T) {
	v := newJarmVerifier(jarmConfig())
	if err := v.RegisterSigningKey("kid-1", jarmSecret); err != nil {
		t.Fatalf("RegisterSigningKey failed: %v", err)
	}
	mustBeginAuth(t, v, "state-1", "nonce-1")
	claims := jarmClaims(jarmIssuer, jarmAudience, "state-1", "nonce-1", "jti-1", jarmNow, jarmNow.Add(time.Minute))
	grant := mustHandleCallback(t, v, callbackQuery(signReply(jarmSecret, "kid-1", "HS256", claims), "state-1"))
	if _, err := v.ConsumeCode(grant.Code); err != nil {
		t.Fatalf("ConsumeCode failed: %v", err)
	}
	mustBeginAuth(t, v, "state-2", "nonce-2")
	mustBeginAuth(t, v, "state-3", "nonce-3")
	data, err := v.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if bytes.Contains(data, []byte(jarmSecret)) {
		t.Fatal("snapshot contains a signing secret")
	}
	restored := impl.NewJarmReplyVerifier(impl.JarmConfig{})
	restored.SetNow(jarmNow)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != v.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), v.Config())
	}
	stats := restored.Stats()
	if stats.SigningKeys != 0 || stats.ConsumedReplies != 1 || stats.ConsumedCodes != 1 || stats.Pending != 2 {
		t.Fatalf("restored stats = %+v, want no keys, one consumed reply, one code and two pending", stats)
	}
	if err := restored.RegisterSigningKey("kid-1", jarmSecret); err != nil {
		t.Fatalf("re-register key failed: %v", err)
	}
	claims2 := jarmClaims(jarmIssuer, jarmAudience, "state-2", "nonce-2", "jti-2", jarmNow, jarmNow.Add(time.Minute))
	grant2 := mustHandleCallback(t, restored, callbackQuery(signReply(jarmSecret, "kid-1", "HS256", claims2), "state-2"))
	if grant2.Code == "" {
		t.Fatal("restored callback returned an empty code")
	}
	if _, err := restored.ConsumeCode(grant.Code); !errors.Is(err, impl.ErrCodeConsumed) {
		t.Fatalf("consumed code after restore error = %v, want ErrCodeConsumed", err)
	}
	if _, err := restored.ConsumeCode(grant2.Code); err != nil {
		t.Fatalf("new code after restore failed: %v", err)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if pending, ok := restored.LookupAuthorization("state-3"); !ok || pending.Used {
		t.Fatalf("pending after malformed restore = %+v/%v, want unused", pending, ok)
	}
}
