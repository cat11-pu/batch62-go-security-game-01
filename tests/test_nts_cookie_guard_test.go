package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-net-07"
)

var ntsAuth = impl.ServerAuth{KeyID: "server-key", Proof: "server-proof"}

func newNts(max int) *impl.NtsCookieGuard {
	return impl.NewNtsCookieGuard(impl.NtsConfig{MaxCookies: max})
}

func ntsCookie(id string, sequence uint64) impl.Cookie {
	return impl.Cookie{ID: id, Sequence: sequence}
}

func mustNtsBegin(t *testing.T, g *impl.NtsCookieGuard, associationID string) {
	t.Helper()
	if err := g.BeginKeyExchange(associationID); err != nil {
		t.Fatalf("BeginKeyExchange(%q) failed: %v", associationID, err)
	}
}

func mustNtsComplete(t *testing.T, g *impl.NtsCookieGuard, associationID string, cookies ...impl.Cookie) {
	t.Helper()
	if err := g.CompleteKeyExchange(associationID, ntsAuth, cookies); err != nil {
		t.Fatalf("CompleteKeyExchange(%q) failed: %v", associationID, err)
	}
}

func TestBeginKeyExchangeValidatesAndResets(t *testing.T) {
	g := newNts(4)
	if err := g.BeginKeyExchange(" "); !errors.Is(err, impl.ErrInvalidAssociation) {
		t.Fatalf("blank association error = %v, want ErrInvalidAssociation", err)
	}
	mustNtsBegin(t, g, "assoc-1")
	if state := g.AssociationState(); state != impl.NtsNegotiating {
		t.Fatalf("state = %q, want %q", state, impl.NtsNegotiating)
	}
	mustNtsComplete(t, g, "assoc-1", ntsCookie("cookie-a", 1), ntsCookie("cookie-b", 2))
	if state := g.AssociationState(); state != impl.NtsAssociated {
		t.Fatalf("state = %q, want %q", state, impl.NtsAssociated)
	}
	if count := g.CookieCount(); count != 2 {
		t.Fatalf("cookie count = %d, want 2", count)
	}
	mustNtsBegin(t, g, "assoc-2")
	if count := g.CookieCount(); count != 0 {
		t.Fatalf("cookie count after renegotiation = %d, want 0", count)
	}
	if state := g.AssociationState(); state != impl.NtsNegotiating {
		t.Fatalf("state after renegotiation = %q, want %q", state, impl.NtsNegotiating)
	}
}

func TestCompleteRequiresNegotiatingAssociation(t *testing.T) {
	g := newNts(4)
	if err := g.CompleteKeyExchange("assoc-1", ntsAuth, []impl.Cookie{ntsCookie("cookie-a", 1)}); !errors.Is(err, impl.ErrNotNegotiating) {
		t.Fatalf("complete without begin error = %v, want ErrNotNegotiating", err)
	}
	mustNtsBegin(t, g, "assoc-1")
	if err := g.CompleteKeyExchange("assoc-2", ntsAuth, []impl.Cookie{ntsCookie("cookie-a", 1)}); !errors.Is(err, impl.ErrNotNegotiating) {
		t.Fatalf("mismatched association error = %v, want ErrNotNegotiating", err)
	}
	if state := g.AssociationState(); state != impl.NtsNegotiating {
		t.Fatalf("state = %q, want %q", state, impl.NtsNegotiating)
	}
	if count := g.CookieCount(); count != 0 {
		t.Fatalf("cookie count = %d, want 0", count)
	}
}

func TestCompleteRequiresServerAuth(t *testing.T) {
	g := newNts(4)
	mustNtsBegin(t, g, "assoc-1")
	if err := g.CompleteKeyExchange("assoc-1", impl.ServerAuth{Proof: "server-proof"}, []impl.Cookie{ntsCookie("cookie-a", 1)}); !errors.Is(err, impl.ErrServerAuth) {
		t.Fatalf("blank key id error = %v, want ErrServerAuth", err)
	}
	if err := g.CompleteKeyExchange("assoc-1", impl.ServerAuth{KeyID: "server-key"}, []impl.Cookie{ntsCookie("cookie-a", 1)}); !errors.Is(err, impl.ErrServerAuth) {
		t.Fatalf("blank proof error = %v, want ErrServerAuth", err)
	}
	if state := g.AssociationState(); state != impl.NtsNegotiating {
		t.Fatalf("state = %q, want %q", state, impl.NtsNegotiating)
	}
	mustNtsComplete(t, g, "assoc-1", ntsCookie("cookie-a", 1))
	if state := g.AssociationState(); state != impl.NtsAssociated {
		t.Fatalf("state = %q, want %q", state, impl.NtsAssociated)
	}
}

func TestCompleteEnforcesCookieBudget(t *testing.T) {
	g := newNts(2)
	mustNtsBegin(t, g, "assoc-1")
	if err := g.CompleteKeyExchange("assoc-1", ntsAuth, nil); !errors.Is(err, impl.ErrNoCookies) {
		t.Fatalf("empty cookie set error = %v, want ErrNoCookies", err)
	}
	tooMany := []impl.Cookie{ntsCookie("cookie-a", 1), ntsCookie("cookie-b", 2), ntsCookie("cookie-c", 3)}
	if err := g.CompleteKeyExchange("assoc-1", ntsAuth, tooMany); !errors.Is(err, impl.ErrCookieBudget) {
		t.Fatalf("over-budget cookie set error = %v, want ErrCookieBudget", err)
	}
	if state := g.AssociationState(); state != impl.NtsNegotiating {
		t.Fatalf("state = %q, want %q", state, impl.NtsNegotiating)
	}
	if count := g.CookieCount(); count != 0 {
		t.Fatalf("cookie count = %d, want 0", count)
	}
	mustNtsComplete(t, g, "assoc-1", ntsCookie("cookie-a", 1), ntsCookie("cookie-b", 2))
	if count := g.CookieCount(); count != 2 {
		t.Fatalf("cookie count = %d, want 2", count)
	}
}

func TestCompleteRejectsDuplicateCookies(t *testing.T) {
	g := newNts(4)
	mustNtsBegin(t, g, "assoc-1")
	duplicates := []impl.Cookie{ntsCookie("cookie-a", 1), ntsCookie("cookie-a", 2)}
	if err := g.CompleteKeyExchange("assoc-1", ntsAuth, duplicates); !errors.Is(err, impl.ErrCookieDuplicate) {
		t.Fatalf("duplicate cookie error = %v, want ErrCookieDuplicate", err)
	}
	if state := g.AssociationState(); state != impl.NtsNegotiating {
		t.Fatalf("state = %q, want %q", state, impl.NtsNegotiating)
	}
	if count := g.CookieCount(); count != 0 {
		t.Fatalf("cookie count = %d, want 0", count)
	}
}

func TestRotateCookiesReplenishes(t *testing.T) {
	g := newNts(2)
	mustNtsBegin(t, g, "assoc-1")
	mustNtsComplete(t, g, "assoc-1", ntsCookie("cookie-a", 1))
	if err := g.RotateCookies([]impl.Cookie{ntsCookie("cookie-b", 2)}); err != nil {
		t.Fatalf("RotateCookies failed: %v", err)
	}
	if count := g.CookieCount(); count != 2 {
		t.Fatalf("cookie count = %d, want 2", count)
	}
	if err := g.RotateCookies([]impl.Cookie{ntsCookie("cookie-c", 3)}); !errors.Is(err, impl.ErrCookieBudget) {
		t.Fatalf("over-budget rotation error = %v, want ErrCookieBudget", err)
	}
	if count := g.CookieCount(); count != 2 {
		t.Fatalf("cookie count after rejected rotation = %d, want 2", count)
	}
	pending := g.PendingCookies()
	if len(pending) != 2 || pending[0] != "cookie-a" || pending[1] != "cookie-b" {
		t.Fatalf("pending cookies = %v, want [cookie-a cookie-b]", pending)
	}
}

func TestRotateRejectsDuplicateAndEmptyCookies(t *testing.T) {
	g := newNts(3)
	mustNtsBegin(t, g, "assoc-1")
	mustNtsComplete(t, g, "assoc-1", ntsCookie("cookie-a", 1), ntsCookie("cookie-b", 2))
	if err := g.RotateCookies([]impl.Cookie{ntsCookie("cookie-a", 3)}); !errors.Is(err, impl.ErrCookieDuplicate) {
		t.Fatalf("duplicate rotation error = %v, want ErrCookieDuplicate", err)
	}
	if err := g.RotateCookies(nil); !errors.Is(err, impl.ErrNoCookies) {
		t.Fatalf("empty rotation error = %v, want ErrNoCookies", err)
	}
	if count := g.CookieCount(); count != 2 {
		t.Fatalf("cookie count after failed rotations = %d, want 2", count)
	}
	if err := g.RotateCookies([]impl.Cookie{ntsCookie("cookie-c", 3)}); err != nil {
		t.Fatalf("valid rotation failed: %v", err)
	}
	if count := g.CookieCount(); count != 3 {
		t.Fatalf("cookie count after valid rotation = %d, want 3", count)
	}
}

func TestTimeRequestConsumesOneCookie(t *testing.T) {
	g := newNts(3)
	mustNtsBegin(t, g, "assoc-1")
	mustNtsComplete(t, g, "assoc-1", ntsCookie("cookie-a", 1), ntsCookie("cookie-b", 2))
	request, err := g.TimeRequest("assoc-1", "cookie-a", ntsAuth)
	if err != nil {
		t.Fatalf("TimeRequest failed: %v", err)
	}
	if !request.Sent || request.CookieID != "cookie-a" || request.Sequence != 1 || request.AssociationID != "assoc-1" {
		t.Fatalf("request = %+v, want sent request with cookie-a", request)
	}
	if count := g.CookieCount(); count != 1 {
		t.Fatalf("cookie count = %d, want 1", count)
	}
	pending := g.PendingCookies()
	if len(pending) != 1 || pending[0] != "cookie-b" {
		t.Fatalf("pending cookies = %v, want [cookie-b]", pending)
	}
	stats := g.Stats()
	if stats.RequestsSent != 1 || stats.CookiesConsumed != 1 || stats.CookiesHeld != 1 {
		t.Fatalf("stats = %+v, want one sent request and one consumed cookie", stats)
	}
}

func TestTimeRequestRejectsUnknownCookie(t *testing.T) {
	g := newNts(3)
	mustNtsBegin(t, g, "assoc-1")
	mustNtsComplete(t, g, "assoc-1", ntsCookie("cookie-a", 1))
	if _, err := g.TimeRequest("assoc-1", "cookie-ghost", ntsAuth); !errors.Is(err, impl.ErrCookieUnknown) {
		t.Fatalf("unknown cookie error = %v, want ErrCookieUnknown", err)
	}
	if count := g.CookieCount(); count != 1 {
		t.Fatalf("cookie count = %d, want 1", count)
	}
	if stats := g.Stats(); stats.RequestsSent != 0 {
		t.Fatalf("requests sent = %d, want 0", stats.RequestsSent)
	}
}

func TestTimeRequestRejectsReusedCookie(t *testing.T) {
	g := newNts(3)
	mustNtsBegin(t, g, "assoc-1")
	mustNtsComplete(t, g, "assoc-1", ntsCookie("cookie-a", 1), ntsCookie("cookie-b", 2))
	if _, err := g.TimeRequest("assoc-1", "cookie-a", ntsAuth); err != nil {
		t.Fatalf("first time request failed: %v", err)
	}
	if _, err := g.TimeRequest("assoc-1", "cookie-a", ntsAuth); !errors.Is(err, impl.ErrCookieReused) {
		t.Fatalf("reused cookie error = %v, want ErrCookieReused", err)
	}
	stats := g.Stats()
	if stats.RequestsSent != 1 || stats.RejectedReuse != 1 || stats.CookiesHeld != 1 {
		t.Fatalf("stats = %+v, want one request and one rejected reuse", stats)
	}
}

func TestTimeRequestRequiresServerAuth(t *testing.T) {
	g := newNts(3)
	mustNtsBegin(t, g, "assoc-1")
	mustNtsComplete(t, g, "assoc-1", ntsCookie("cookie-a", 1))
	if _, err := g.TimeRequest("assoc-1", "cookie-a", impl.ServerAuth{KeyID: "other-key", Proof: "server-proof"}); !errors.Is(err, impl.ErrServerAuth) {
		t.Fatalf("wrong key id error = %v, want ErrServerAuth", err)
	}
	if _, err := g.TimeRequest("assoc-1", "cookie-a", impl.ServerAuth{KeyID: "server-key", Proof: "other-proof"}); !errors.Is(err, impl.ErrServerAuth) {
		t.Fatalf("wrong proof error = %v, want ErrServerAuth", err)
	}
	if count := g.CookieCount(); count != 1 {
		t.Fatalf("cookie count = %d, want 1", count)
	}
	if stats := g.Stats(); stats.RequestsSent != 0 || stats.CookiesConsumed != 0 {
		t.Fatalf("stats after rejected auth = %+v, want no request and no consumption", stats)
	}
	if _, err := g.TimeRequest("assoc-1", "cookie-a", ntsAuth); err != nil {
		t.Fatalf("request after rejected auth failed: %v", err)
	}
}

func TestRevokeAssociationClearsState(t *testing.T) {
	g := newNts(3)
	mustNtsBegin(t, g, "assoc-1")
	mustNtsComplete(t, g, "assoc-1", ntsCookie("cookie-a", 1))
	if err := g.RevokeAssociation(); err != nil {
		t.Fatalf("RevokeAssociation failed: %v", err)
	}
	if state := g.AssociationState(); state != impl.NtsUnassociated {
		t.Fatalf("state after revoke = %q, want %q", state, impl.NtsUnassociated)
	}
	if count := g.CookieCount(); count != 0 {
		t.Fatalf("cookie count after revoke = %d, want 0", count)
	}
	if _, err := g.TimeRequest("assoc-1", "cookie-a", ntsAuth); !errors.Is(err, impl.ErrNotAssociated) {
		t.Fatalf("request after revoke error = %v, want ErrNotAssociated", err)
	}
	mustNtsBegin(t, g, "assoc-2")
	mustNtsComplete(t, g, "assoc-2", ntsCookie("cookie-b", 1))
	if err := g.RevokeAssociation(); err != nil {
		t.Fatalf("second RevokeAssociation failed: %v", err)
	}
}

func TestConcurrentDistinctCookiesConsumeAtomically(t *testing.T) {
	g := newNts(8)
	mustNtsBegin(t, g, "assoc-1")
	cookies := make([]impl.Cookie, 8)
	for i := range cookies {
		cookies[i] = ntsCookie("cookie-"+string(rune('a'+i)), uint64(i+1))
	}
	mustNtsComplete(t, g, "assoc-1", cookies...)
	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		cookieID := cookies[i].ID
		wg.Add(1)
		go func() {
			defer wg.Done()
			request, err := g.TimeRequest("assoc-1", cookieID, ntsAuth)
			if err == nil && !request.Sent {
				err = errors.New("request not marked as sent")
			}
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent time request error = %v, want nil", err)
		}
	}
	if count := g.CookieCount(); count != 0 {
		t.Fatalf("cookie count = %d, want 0", count)
	}
	stats := g.Stats()
	if stats.RequestsSent != workers || stats.CookiesConsumed != workers {
		t.Fatalf("stats = %+v, want %d requests and %d consumed cookies", stats, workers, workers)
	}
}

func TestSnapshotRestorePreservesCookies(t *testing.T) {
	g := newNts(3)
	mustNtsBegin(t, g, "assoc-1")
	mustNtsComplete(t, g, "assoc-1", ntsCookie("cookie-a", 1), ntsCookie("cookie-b", 2), ntsCookie("cookie-c", 3))
	if _, err := g.TimeRequest("assoc-1", "cookie-a", ntsAuth); err != nil {
		t.Fatalf("time request before snapshot failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newNts(3)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	if state := restored.AssociationState(); state != impl.NtsAssociated {
		t.Fatalf("restored state = %q, want %q", state, impl.NtsAssociated)
	}
	pending := restored.PendingCookies()
	if len(pending) != 2 || pending[0] != "cookie-b" || pending[1] != "cookie-c" {
		t.Fatalf("restored pending cookies = %v, want [cookie-b cookie-c]", pending)
	}
	if _, err := restored.TimeRequest("assoc-1", "cookie-a", ntsAuth); !errors.Is(err, impl.ErrCookieReused) {
		t.Fatalf("consumed cookie after restore error = %v, want ErrCookieReused", err)
	}
	if _, err := restored.TimeRequest("assoc-1", "cookie-b", ntsAuth); err != nil {
		t.Fatalf("unused cookie after restore failed: %v", err)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	g := newNts(3)
	mustNtsBegin(t, g, "assoc-1")
	mustNtsComplete(t, g, "assoc-1", ntsCookie("cookie-a", 1), ntsCookie("cookie-b", 2), ntsCookie("cookie-c", 3))
	if _, err := g.TimeRequest("assoc-1", "cookie-a", ntsAuth); err != nil {
		t.Fatalf("time request before restore failed: %v", err)
	}
	if err := g.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if state := g.AssociationState(); state != impl.NtsAssociated {
		t.Fatalf("state after bad restore = %q, want %q", state, impl.NtsAssociated)
	}
	if count := g.CookieCount(); count != 2 {
		t.Fatalf("cookie count after bad restore = %d, want 2", count)
	}
	if _, err := g.TimeRequest("assoc-1", "cookie-a", ntsAuth); !errors.Is(err, impl.ErrCookieReused) {
		t.Fatalf("consumed cookie after bad restore error = %v, want ErrCookieReused", err)
	}
	if _, err := g.TimeRequest("assoc-1", "cookie-b", ntsAuth); err != nil {
		t.Fatalf("unused cookie after bad restore failed: %v", err)
	}
}
