package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch62-go-safety-vuln-06"
)

var csrfNow = time.Date(2026, 9, 14, 9, 15, 0, 0, time.UTC)

func newArbiter(maxTokens int) *impl.CsrfBindingArbiter {
	a := impl.NewCsrfBindingArbiter(impl.CsrfConfig{
		MaxTokensPerSession: maxTokens,
		AllowedOrigins:      []string{"https://app.example"},
	})
	a.SetNow(csrfNow)
	return a
}

func mustIssue(t *testing.T, a *impl.CsrfBindingArbiter, sessionID, formID, operation string) string {
	t.Helper()
	token, err := a.Issue(impl.TokenBinding{SessionID: sessionID, FormID: formID, Operation: operation})
	if err != nil {
		t.Fatalf("Issue(%q, %q, %q) failed: %v", sessionID, formID, operation, err)
	}
	return token
}

func boundRequest(sessionID, formID, operation, token string) impl.RequestContext {
	return impl.RequestContext{
		Method:    "POST",
		SessionID: sessionID,
		FormID:    formID,
		Operation: operation,
		Token:     token,
	}
}

func TestIssueValidatesBindingAndCreatesRecord(t *testing.T) {
	a := newArbiter(0)
	if _, err := a.Issue(impl.TokenBinding{FormID: "form-a", Operation: "purchase"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank session error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.Issue(impl.TokenBinding{SessionID: "session-a", Operation: "purchase"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank form error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.Issue(impl.TokenBinding{SessionID: "session-a", FormID: "form-a"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank operation error = %v, want ErrInvalidRequest", err)
	}
	first := mustIssue(t, a, "session-a", "form-a", "purchase")
	second := mustIssue(t, a, "session-a", "form-a", "purchase")
	if first == "" || second == "" || first == second {
		t.Fatalf("issued tokens = %q/%q, want two non-empty distinct tokens", first, second)
	}
	record, ok := a.Lookup(first)
	if !ok {
		t.Fatal("Lookup missed the issued token")
	}
	if record.SessionID != "session-a" || record.FormID != "form-a" || record.Operation != "purchase" {
		t.Fatalf("record = %+v, want the issued binding", record)
	}
	if !record.IssuedAt.Equal(csrfNow) || record.Redeemed {
		t.Fatalf("record time/redeemed = %v/%v, want %v and false", record.IssuedAt, record.Redeemed, csrfNow)
	}
	if stats := a.Stats(); stats.Issued != 2 {
		t.Fatalf("issued stats = %d, want 2", stats.Issued)
	}
}

func TestIssueEnforcesSessionTokenBudget(t *testing.T) {
	a := newArbiter(1)
	first := mustIssue(t, a, "session-a", "form-a", "purchase")
	if _, err := a.Issue(impl.TokenBinding{SessionID: "session-a", FormID: "form-b", Operation: "purchase"}); !errors.Is(err, impl.ErrTokenBudget) {
		t.Fatalf("second issue error = %v, want ErrTokenBudget", err)
	}
	if a.ActiveTokens("session-a") != 1 {
		t.Fatalf("active tokens = %d, want 1", a.ActiveTokens("session-a"))
	}
	if err := a.Redeem(boundRequest("session-a", "form-a", "purchase", first)); err != nil {
		t.Fatalf("Redeem failed: %v", err)
	}
	if _, err := a.Issue(impl.TokenBinding{SessionID: "session-a", FormID: "form-b", Operation: "purchase"}); err != nil {
		t.Fatalf("issue after redemption failed: %v", err)
	}
}

func TestRedeemAcceptsBoundToken(t *testing.T) {
	a := newArbiter(0)
	token := mustIssue(t, a, "session-a", "form-a", "purchase")
	if err := a.Redeem(boundRequest("session-a", "form-a", "purchase", token)); err != nil {
		t.Fatalf("Redeem failed: %v", err)
	}
	record, ok := a.Lookup(token)
	if !ok || !record.Redeemed {
		t.Fatalf("record after redeem = %+v/%v, want redeemed", record, ok)
	}
	if stats := a.Stats(); stats.Redeemed != 1 {
		t.Fatalf("redeemed stats = %d, want 1", stats.Redeemed)
	}
}

func TestRedeemRejectsUnknownToken(t *testing.T) {
	a := newArbiter(0)
	err := a.Redeem(boundRequest("session-a", "form-a", "purchase", "token-ghost"))
	if !errors.Is(err, impl.ErrTokenUnknown) {
		t.Fatalf("unknown token error = %v, want ErrTokenUnknown", err)
	}
	if stats := a.Stats(); stats.Rejected != 1 {
		t.Fatalf("rejected stats = %d, want 1", stats.Rejected)
	}
}

func TestRedeemRejectsReplayedToken(t *testing.T) {
	a := newArbiter(0)
	token := mustIssue(t, a, "session-a", "form-a", "purchase")
	if err := a.Redeem(boundRequest("session-a", "form-a", "purchase", token)); err != nil {
		t.Fatalf("first Redeem failed: %v", err)
	}
	if err := a.Redeem(boundRequest("session-a", "form-a", "purchase", token)); !errors.Is(err, impl.ErrTokenRedeemed) {
		t.Fatalf("second Redeem error = %v, want ErrTokenRedeemed", err)
	}
}

func TestRedeemRejectsCrossSessionToken(t *testing.T) {
	a := newArbiter(0)
	token := mustIssue(t, a, "session-a", "form-a", "purchase")
	err := a.Redeem(boundRequest("session-b", "form-a", "purchase", token))
	if !errors.Is(err, impl.ErrBindingMismatch) {
		t.Fatalf("cross-session error = %v, want ErrBindingMismatch", err)
	}
	if record, ok := a.Lookup(token); !ok || record.Redeemed {
		t.Fatalf("record after rejected cross-session submit = %+v/%v, want unredeemed", record, ok)
	}
	if err := a.Redeem(boundRequest("session-a", "form-a", "purchase", token)); err != nil {
		t.Fatalf("Redeem in the owning session failed: %v", err)
	}
}

func TestRedeemRejectsFormMismatch(t *testing.T) {
	a := newArbiter(0)
	token := mustIssue(t, a, "session-a", "form-a", "purchase")
	if err := a.Redeem(boundRequest("session-a", "form-b", "purchase", token)); !errors.Is(err, impl.ErrBindingMismatch) {
		t.Fatalf("form mismatch error = %v, want ErrBindingMismatch", err)
	}
	if record, ok := a.Lookup(token); !ok || record.Redeemed {
		t.Fatalf("record after form mismatch = %+v/%v, want unredeemed", record, ok)
	}
}

func TestRedeemAcceptsSensitiveOperationWithToken(t *testing.T) {
	a := newArbiter(0)
	token := mustIssue(t, a, "session-a", "form-a", "credential-change")
	ctx := boundRequest("session-a", "form-a", "credential-change", token)
	ctx.Sensitive = true
	if err := a.Redeem(ctx); err != nil {
		t.Fatalf("sensitive Redeem with token failed: %v", err)
	}
	record, ok := a.Lookup(token)
	if !ok || !record.Redeemed {
		t.Fatalf("sensitive record = %+v/%v, want redeemed", record, ok)
	}
}

func TestSafeMethodWithoutTokenIsAccepted(t *testing.T) {
	a := newArbiter(0)
	before := a.Stats()
	if err := a.Redeem(impl.RequestContext{Method: " get ", SessionID: "session-a"}); err != nil {
		t.Fatalf("safe method Redeem failed: %v", err)
	}
	if err := a.Validate(impl.RequestContext{Method: "HEAD", SessionID: "session-a"}); err != nil {
		t.Fatalf("safe method Validate failed: %v", err)
	}
	if a.Stats() != before {
		t.Fatalf("stats after safe methods = %+v, want %+v", a.Stats(), before)
	}
}

func TestOriginFallbackAcceptsAllowedSameSite(t *testing.T) {
	a := newArbiter(0)
	ctx := impl.RequestContext{
		Method:    "POST",
		SessionID: "session-a",
		FormID:    "form-a",
		Operation: "purchase",
		Origin:    "https://app.example",
		SameSite:  true,
	}
	if err := a.Redeem(ctx); err != nil {
		t.Fatalf("origin fallback failed: %v", err)
	}
	stats := a.Stats()
	if stats.Fallbacks != 1 || stats.Rejected != 0 {
		t.Fatalf("stats after fallback = %+v, want one fallback and no rejection", stats)
	}
}

func TestOriginFallbackRejectsDisallowedOrigin(t *testing.T) {
	a := newArbiter(0)
	ctx := impl.RequestContext{
		Method:    "POST",
		SessionID: "session-a",
		FormID:    "form-a",
		Operation: "purchase",
		Origin:    "https://evil.example",
		SameSite:  true,
	}
	if err := a.Redeem(ctx); !errors.Is(err, impl.ErrOriginRejected) {
		t.Fatalf("disallowed origin error = %v, want ErrOriginRejected", err)
	}
	stats := a.Stats()
	if stats.Fallbacks != 0 || stats.Rejected != 1 {
		t.Fatalf("stats after rejected origin = %+v, want one rejection and no fallback", stats)
	}
}

func TestConcurrentRedeemOnlyOneSucceeds(t *testing.T) {
	a := newArbiter(0)
	token := mustIssue(t, a, "session-a", "form-a", "purchase")
	ctx := boundRequest("session-a", "form-a", "purchase", token)
	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- a.Redeem(ctx)
		}()
	}
	wg.Wait()
	close(errs)
	success := 0
	replay := 0
	for err := range errs {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrTokenRedeemed):
			replay++
		default:
			t.Fatalf("concurrent redeem error = %v, want ErrTokenRedeemed", err)
		}
	}
	if success != 1 || replay != workers-1 {
		t.Fatalf("concurrent outcomes = %d success/%d replay, want 1/%d", success, replay, workers-1)
	}
	if stats := a.Stats(); stats.Redeemed != 1 {
		t.Fatalf("redeemed stats = %d, want 1", stats.Redeemed)
	}
}

func TestRevokeSessionInvalidatesTokens(t *testing.T) {
	a := newArbiter(0)
	first := mustIssue(t, a, "session-a", "form-a", "purchase")
	second := mustIssue(t, a, "session-a", "form-b", "purchase")
	if removed := a.RevokeSession("session-a"); removed != 2 {
		t.Fatalf("RevokeSession = %d, want 2", removed)
	}
	if _, ok := a.Lookup(first); ok {
		t.Fatal("revoked token still resolves")
	}
	if _, ok := a.Lookup(second); ok {
		t.Fatal("second revoked token still resolves")
	}
	if a.ActiveTokens("session-a") != 0 {
		t.Fatalf("active tokens after revoke = %d, want 0", a.ActiveTokens("session-a"))
	}
	if err := a.Redeem(boundRequest("session-a", "form-a", "purchase", first)); !errors.Is(err, impl.ErrTokenUnknown) {
		t.Fatalf("redeem after revoke error = %v, want ErrTokenUnknown", err)
	}
	if removed := a.RevokeSession("session-missing"); removed != 0 {
		t.Fatalf("unknown session revoke = %d, want 0", removed)
	}
}

func TestSnapshotRestorePreservesArbiter(t *testing.T) {
	a := newArbiter(0)
	redeemed := mustIssue(t, a, "session-a", "form-a", "purchase")
	if err := a.Redeem(boundRequest("session-a", "form-a", "purchase", redeemed)); err != nil {
		t.Fatalf("Redeem failed: %v", err)
	}
	active := mustIssue(t, a, "session-a", "form-b", "purchase")
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newArbiter(1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config().MaxTokensPerSession != a.Config().MaxTokensPerSession {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), a.Config())
	}
	record, ok := restored.Lookup(redeemed)
	if !ok || !record.Redeemed {
		t.Fatalf("restored redeemed record = %+v/%v, want redeemed", record, ok)
	}
	record, ok = restored.Lookup(active)
	if !ok || record.Redeemed {
		t.Fatalf("restored active record = %+v/%v, want unredeemed", record, ok)
	}
	if restored.Stats() != a.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), a.Stats())
	}
	fresh, err := restored.Issue(impl.TokenBinding{SessionID: "session-a", FormID: "form-c", Operation: "purchase"})
	if err != nil {
		t.Fatalf("Issue after restore failed: %v", err)
	}
	if fresh == redeemed || fresh == active {
		t.Fatalf("issued token %q after restore reuses an existing token", fresh)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	a := newArbiter(0)
	token := mustIssue(t, a, "session-a", "form-a", "purchase")
	before := a.Stats()
	if err := a.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil Restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := a.Lookup(token); !ok {
		t.Fatal("token lost after bad restore")
	}
	if a.Stats() != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", a.Stats(), before)
	}
}
