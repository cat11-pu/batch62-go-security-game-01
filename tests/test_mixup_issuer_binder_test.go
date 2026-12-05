package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch62-go-safety-auth-01"
)

var mixupNow = time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)

func newMixupBinder(maxPending int) *impl.MixupIssuerBinder {
	b := impl.NewMixupIssuerBinder(impl.MixupConfig{
		MaxPendingPerIssuer: maxPending,
		TransactionTTL:      10 * time.Minute,
	})
	b.SetNow(mixupNow)
	return b
}

func mustIssuer(t *testing.T, b *impl.MixupIssuerBinder, issuer string) {
	t.Helper()
	if err := b.RegisterIssuer(issuer, issuer+"/authorize", issuer+"/token"); err != nil {
		t.Fatalf("RegisterIssuer(%q) failed: %v", issuer, err)
	}
}

func mustLogin(t *testing.T, b *impl.MixupIssuerBinder, issuer string) impl.LoginTransaction {
	t.Helper()
	tx, err := b.BeginLogin(issuer)
	if err != nil {
		t.Fatalf("BeginLogin(%q) failed: %v", issuer, err)
	}
	return tx
}

func mustCallback(t *testing.T, b *impl.MixupIssuerBinder, state, issuer, code string) impl.CallbackReceipt {
	t.Helper()
	receipt, err := b.HandleCallback(state, issuer, code)
	if err != nil {
		t.Fatalf("HandleCallback(%q, %q, %q) failed: %v", state, issuer, code, err)
	}
	return receipt
}

func TestRegisterIssuerValidatesAndRejectsDuplicates(t *testing.T) {
	b := newMixupBinder(4)
	if err := b.RegisterIssuer("", "https://a/authorize", "https://a/token"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank issuer error = %v, want ErrInvalidRequest", err)
	}
	if err := b.RegisterIssuer("https://a", "", "https://a/token"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank authorization endpoint error = %v, want ErrInvalidRequest", err)
	}
	if err := b.RegisterIssuer("https://a", "https://a/authorize", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank token endpoint error = %v, want ErrInvalidRequest", err)
	}
	mustIssuer(t, b, "https://a")
	if err := b.RegisterIssuer("https://a", "https://a/other", "https://a/other-token"); !errors.Is(err, impl.ErrIssuerExists) {
		t.Fatalf("duplicate issuer error = %v, want ErrIssuerExists", err)
	}
	info, ok := b.Issuer("https://a")
	if !ok {
		t.Fatal("Issuer did not find the registered issuer")
	}
	if info.AuthorizationEndpoint != "https://a/authorize" || info.TokenEndpoint != "https://a/token" {
		t.Fatalf("issuer info = %+v, want the first endpoints", info)
	}
	if stats := b.Stats(); stats.Issuers != 1 {
		t.Fatalf("issuers = %d, want 1", stats.Issuers)
	}
}

func TestBeginLoginCreatesInitiatedTransaction(t *testing.T) {
	b := newMixupBinder(4)
	mustIssuer(t, b, "https://issuer-a")
	first := mustLogin(t, b, "https://issuer-a")
	if first.State == "" || first.Nonce == "" {
		t.Fatalf("transaction = %+v, want state and nonce", first)
	}
	if first.Issuer != "https://issuer-a" || first.Status != "initiated" {
		t.Fatalf("transaction = %+v, want initiated issuer-a", first)
	}
	wantExpiry := mixupNow.Add(10 * time.Minute)
	if !first.CreatedAt.Equal(mixupNow) || !first.ExpiresAt.Equal(wantExpiry) {
		t.Fatalf("transaction times = %v/%v, want %v/%v", first.CreatedAt, first.ExpiresAt, mixupNow, wantExpiry)
	}
	second := mustLogin(t, b, "https://issuer-a")
	if second.State == first.State || second.Nonce == first.Nonce {
		t.Fatalf("second transaction reused state %q or nonce %q", second.State, second.Nonce)
	}
	got, ok := b.LookupTransaction(first.State)
	if !ok || got.State != first.State || got.Status != "initiated" {
		t.Fatalf("LookupTransaction = %+v/%v, want %+v", got, ok, first)
	}
	if stats := b.Stats(); stats.Issuers != 1 || stats.Pending != 2 {
		t.Fatalf("stats = %+v, want one issuer and two pending", stats)
	}
}

func TestBeginLoginRejectsUnknownIssuerAndBudget(t *testing.T) {
	b := newMixupBinder(1)
	if _, err := b.BeginLogin("https://missing"); !errors.Is(err, impl.ErrIssuerUnknown) {
		t.Fatalf("unknown issuer error = %v, want ErrIssuerUnknown", err)
	}
	mustIssuer(t, b, "https://issuer-a")
	mustLogin(t, b, "https://issuer-a")
	if _, err := b.BeginLogin("https://issuer-a"); !errors.Is(err, impl.ErrTransactionBudget) {
		t.Fatalf("over budget error = %v, want ErrTransactionBudget", err)
	}
	if stats := b.Stats(); stats.Pending != 1 {
		t.Fatalf("pending = %d, want 1", stats.Pending)
	}
}

func TestCallbackRejectsUnknownStateAndBlankInput(t *testing.T) {
	b := newMixupBinder(4)
	mustIssuer(t, b, "https://issuer-a")
	if _, err := b.HandleCallback("state-missing", "https://issuer-a", "code-1"); !errors.Is(err, impl.ErrStateUnknown) {
		t.Fatalf("unknown state error = %v, want ErrStateUnknown", err)
	}
	tx := mustLogin(t, b, "https://issuer-a")
	if _, err := b.HandleCallback("", "https://issuer-a", "code-1"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank state error = %v, want ErrInvalidRequest", err)
	}
	if _, err := b.HandleCallback(tx.State, "https://issuer-a", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank code error = %v, want ErrInvalidRequest", err)
	}
	got, ok := b.LookupTransaction(tx.State)
	if !ok || got.Status != "initiated" {
		t.Fatalf("transaction after rejected callbacks = %+v/%v, want initiated", got, ok)
	}
}

func TestCallbackAcceptsMatchingIssuer(t *testing.T) {
	b := newMixupBinder(4)
	mustIssuer(t, b, "https://issuer-a")
	tx := mustLogin(t, b, "https://issuer-a")
	receipt := mustCallback(t, b, tx.State, "https://issuer-a", "code-1")
	if receipt.State != tx.State || receipt.Issuer != "https://issuer-a" {
		t.Fatalf("receipt = %+v, want state %q and issuer-a", receipt, tx.State)
	}
	if receipt.TokenEndpoint != "https://issuer-a/token" || receipt.Code != "code-1" {
		t.Fatalf("receipt = %+v, want issuer-a token endpoint and code-1", receipt)
	}
	got, ok := b.LookupTransaction(tx.State)
	if !ok || got.Status != "callback" {
		t.Fatalf("transaction = %+v/%v, want callback", got, ok)
	}
	if stats := b.Stats(); stats.Pending != 1 || stats.Sessions != 0 {
		t.Fatalf("stats = %+v, want one pending and no session", stats)
	}
}

func TestCallbackRejectsIssuerMismatchAndInvalidates(t *testing.T) {
	b := newMixupBinder(4)
	mustIssuer(t, b, "https://issuer-a")
	mustIssuer(t, b, "https://issuer-b")
	tx := mustLogin(t, b, "https://issuer-a")
	if _, err := b.HandleCallback(tx.State, "https://issuer-b", "code-1"); !errors.Is(err, impl.ErrIssuerMismatch) {
		t.Fatalf("issuer mismatch error = %v, want ErrIssuerMismatch", err)
	}
	if _, err := b.HandleCallback(tx.State, "https://issuer-a", "code-1"); !errors.Is(err, impl.ErrTransactionInvalid) {
		t.Fatalf("revived transaction error = %v, want ErrTransactionInvalid", err)
	}
	got, ok := b.LookupTransaction(tx.State)
	if !ok || got.Status != "invalidated" {
		t.Fatalf("transaction = %+v/%v, want invalidated", got, ok)
	}
	if stats := b.Stats(); stats.Invalidated != 1 || stats.Pending != 0 {
		t.Fatalf("stats = %+v, want one invalidated and no pending", stats)
	}
}

func TestCallbackConsumesStateOnce(t *testing.T) {
	b := newMixupBinder(4)
	mustIssuer(t, b, "https://issuer-a")
	tx := mustLogin(t, b, "https://issuer-a")
	first := mustCallback(t, b, tx.State, "https://issuer-a", "code-1")
	if first.State != tx.State {
		t.Fatalf("receipt state = %q, want %q", first.State, tx.State)
	}
	if _, err := b.HandleCallback(tx.State, "https://issuer-a", "code-2"); !errors.Is(err, impl.ErrCallbackConsumed) {
		t.Fatalf("duplicate callback error = %v, want ErrCallbackConsumed", err)
	}
	got, ok := b.LookupTransaction(tx.State)
	if !ok || got.Status != "callback" {
		t.Fatalf("transaction = %+v/%v, want callback", got, ok)
	}
	if stats := b.Stats(); stats.Pending != 1 {
		t.Fatalf("pending = %d, want 1", stats.Pending)
	}
}

func TestExchangeBindsIssuerTokenEndpoint(t *testing.T) {
	b := newMixupBinder(4)
	mustIssuer(t, b, "https://issuer-a")
	tx := mustLogin(t, b, "https://issuer-a")
	receipt := mustCallback(t, b, tx.State, "https://issuer-a", "code-1")
	session, err := b.Exchange(receipt)
	if err != nil {
		t.Fatalf("Exchange failed: %v", err)
	}
	if session.SessionID == "" || session.Issuer != "https://issuer-a" || session.TokenEndpoint != "https://issuer-a/token" {
		t.Fatalf("session = %+v, want issuer-a token endpoint", session)
	}
	if !session.BoundAt.Equal(mixupNow) {
		t.Fatalf("session bound at = %v, want %v", session.BoundAt, mixupNow)
	}
	got, ok := b.LookupTransaction(tx.State)
	if !ok || got.Status != "bound" {
		t.Fatalf("transaction = %+v/%v, want bound", got, ok)
	}
	if stats := b.Stats(); stats.Pending != 0 || stats.Sessions != 1 {
		t.Fatalf("stats = %+v, want no pending and one session", stats)
	}
}

func TestExchangeRejectsForgedReceipt(t *testing.T) {
	b := newMixupBinder(4)
	mustIssuer(t, b, "https://issuer-a")
	mustIssuer(t, b, "https://issuer-b")
	tx := mustLogin(t, b, "https://issuer-a")
	receipt := mustCallback(t, b, tx.State, "https://issuer-a", "code-1")
	forgedIssuer := receipt
	forgedIssuer.Issuer = "https://issuer-b"
	if _, err := b.Exchange(forgedIssuer); !errors.Is(err, impl.ErrIssuerMismatch) {
		t.Fatalf("forged issuer error = %v, want ErrIssuerMismatch", err)
	}
	forgedEndpoint := receipt
	forgedEndpoint.TokenEndpoint = "https://issuer-b/token"
	if _, err := b.Exchange(forgedEndpoint); !errors.Is(err, impl.ErrIssuerMismatch) {
		t.Fatalf("forged endpoint error = %v, want ErrIssuerMismatch", err)
	}
	forgedCode := receipt
	forgedCode.Code = "code-other"
	if _, err := b.Exchange(forgedCode); !errors.Is(err, impl.ErrIssuerMismatch) {
		t.Fatalf("forged code error = %v, want ErrIssuerMismatch", err)
	}
	session, err := b.Exchange(receipt)
	if err != nil || session.TokenEndpoint != "https://issuer-a/token" {
		t.Fatalf("valid exchange after forged receipts = %+v/%v", session, err)
	}
}

func TestExchangeConsumesTransactionOnce(t *testing.T) {
	b := newMixupBinder(4)
	mustIssuer(t, b, "https://issuer-a")
	tx := mustLogin(t, b, "https://issuer-a")
	receipt := mustCallback(t, b, tx.State, "https://issuer-a", "code-1")
	if _, err := b.Exchange(receipt); err != nil {
		t.Fatalf("first Exchange failed: %v", err)
	}
	if _, err := b.Exchange(receipt); !errors.Is(err, impl.ErrExchangeConsumed) {
		t.Fatalf("second Exchange error = %v, want ErrExchangeConsumed", err)
	}
	if stats := b.Stats(); stats.Sessions != 1 || stats.Pending != 0 {
		t.Fatalf("stats = %+v, want one session and no pending", stats)
	}
}

func TestInvalidateFreesPendingBudget(t *testing.T) {
	b := newMixupBinder(1)
	mustIssuer(t, b, "https://issuer-a")
	tx := mustLogin(t, b, "https://issuer-a")
	if err := b.Invalidate(tx.State); err != nil {
		t.Fatalf("Invalidate failed: %v", err)
	}
	if stats := b.Stats(); stats.Invalidated != 1 || stats.Pending != 0 {
		t.Fatalf("stats = %+v, want one invalidated and no pending", stats)
	}
	next := mustLogin(t, b, "https://issuer-a")
	if next.State == tx.State {
		t.Fatalf("new transaction reused invalidated state %q", next.State)
	}
	if err := b.Invalidate(tx.State); !errors.Is(err, impl.ErrTransactionInvalid) {
		t.Fatalf("second Invalidate error = %v, want ErrTransactionInvalid", err)
	}
	if err := b.Invalidate("state-missing"); !errors.Is(err, impl.ErrStateUnknown) {
		t.Fatalf("unknown Invalidate error = %v, want ErrStateUnknown", err)
	}
}

func TestConcurrentCallbackAcceptsOnce(t *testing.T) {
	b := newMixupBinder(4)
	mustIssuer(t, b, "https://issuer-a")
	tx := mustLogin(t, b, "https://issuer-a")

	const workers = 16
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := b.HandleCallback(tx.State, "https://issuer-a", "code-1")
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
		if !errors.Is(err, impl.ErrCallbackConsumed) {
			t.Fatalf("concurrent callback error = %v, want nil or ErrCallbackConsumed", err)
		}
	}
	if successes != 1 {
		t.Fatalf("successful callbacks = %d, want 1", successes)
	}
	if stats := b.Stats(); stats.Pending != 1 {
		t.Fatalf("pending = %d, want 1", stats.Pending)
	}
}

func TestSnapshotRestorePreservesTransactions(t *testing.T) {
	b := newMixupBinder(4)
	mustIssuer(t, b, "https://issuer-a")
	first := mustLogin(t, b, "https://issuer-a")
	firstReceipt := mustCallback(t, b, first.State, "https://issuer-a", "code-1")
	second := mustLogin(t, b, "https://issuer-a")
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewMixupIssuerBinder(impl.MixupConfig{})
	restored.SetNow(mixupNow.Add(time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != b.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), b.Config())
	}
	got, ok := restored.LookupTransaction(first.State)
	if !ok || got.Status != "callback" {
		t.Fatalf("restored first transaction = %+v/%v, want callback", got, ok)
	}
	if _, err := restored.HandleCallback(first.State, "https://issuer-a", "code-2"); !errors.Is(err, impl.ErrCallbackConsumed) {
		t.Fatalf("replayed callback error = %v, want ErrCallbackConsumed", err)
	}
	session, err := restored.Exchange(firstReceipt)
	if err != nil || session.TokenEndpoint != "https://issuer-a/token" {
		t.Fatalf("exchange after restore = %+v/%v, want issuer-a endpoint", session, err)
	}
	if _, err := restored.Exchange(firstReceipt); !errors.Is(err, impl.ErrExchangeConsumed) {
		t.Fatalf("replayed exchange error = %v, want ErrExchangeConsumed", err)
	}
	restoredSecond, ok := restored.LookupTransaction(second.State)
	if !ok || restoredSecond.Status != "initiated" {
		t.Fatalf("restored second transaction = %+v/%v, want initiated", restoredSecond, ok)
	}
	receipt, err := restored.HandleCallback(second.State, "https://issuer-a", "code-3")
	if err != nil {
		t.Fatalf("callback after restore failed: %v", err)
	}
	if _, err := restored.Exchange(receipt); err != nil {
		t.Fatalf("second exchange after restore failed: %v", err)
	}
	next, err := restored.BeginLogin("https://issuer-a")
	if err != nil {
		t.Fatalf("BeginLogin after restore failed: %v", err)
	}
	if next.State == first.State || next.State == second.State {
		t.Fatalf("new transaction reused restored state %q", next.State)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	b := newMixupBinder(4)
	mustIssuer(t, b, "https://issuer-a")
	tx := mustLogin(t, b, "https://issuer-a")
	if err := b.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	if err := b.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil Restore error = %v, want ErrBadSnapshot", err)
	}
	got, ok := b.LookupTransaction(tx.State)
	if !ok || got.Status != "initiated" {
		t.Fatalf("transaction after bad restore = %+v/%v, want initiated", got, ok)
	}
	receipt := mustCallback(t, b, tx.State, "https://issuer-a", "code-1")
	if _, err := b.Exchange(receipt); err != nil {
		t.Fatalf("exchange after bad restore failed: %v", err)
	}
}

func TestStatsReflectTransactionLifecycle(t *testing.T) {
	b := newMixupBinder(4)
	mustIssuer(t, b, "https://issuer-a")
	mustIssuer(t, b, "https://issuer-b")
	bound := mustLogin(t, b, "https://issuer-a")
	boundReceipt := mustCallback(t, b, bound.State, "https://issuer-a", "code-1")
	if _, err := b.Exchange(boundReceipt); err != nil {
		t.Fatalf("Exchange failed: %v", err)
	}
	invalid := mustLogin(t, b, "https://issuer-b")
	if _, err := b.HandleCallback(invalid.State, "https://issuer-a", "code-2"); !errors.Is(err, impl.ErrIssuerMismatch) {
		t.Fatalf("issuer mismatch error = %v, want ErrIssuerMismatch", err)
	}
	pending := mustLogin(t, b, "https://issuer-a")
	stats := b.Stats()
	if stats.Issuers != 2 || stats.Pending != 1 || stats.Sessions != 1 || stats.Invalidated != 1 {
		t.Fatalf("stats = %+v, want 2 issuers, 1 pending, 1 session, 1 invalidated", stats)
	}
	if _, ok := b.LookupTransaction(pending.State); !ok {
		t.Fatal("pending transaction missing from lookup")
	}
}
