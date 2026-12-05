package task

import (
	"bytes"
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch62-go-safety-auth-04"
)

var cookieNow = time.Date(2026, 11, 22, 11, 0, 0, 0, time.UTC)

func newCookieAssembler(maxBytes, maxFragments int) *impl.SessionCookieAssembler {
	a := impl.NewSessionCookieAssembler(impl.CookieConfig{
		MaxFragmentBytes: maxBytes,
		MaxFragments:     maxFragments,
		AssemblyTTL:      3 * time.Minute,
		Secret:           []byte("cookie-secret-01"),
	})
	a.SetNow(cookieNow)
	return a
}

func mustSeal(t *testing.T, a *impl.SessionCookieAssembler, sessionID string, payload []byte) []impl.CookieFragment {
	t.Helper()
	frags, err := a.Seal(sessionID, payload)
	if err != nil {
		t.Fatalf("Seal(%q) failed: %v", sessionID, err)
	}
	return frags
}

func addFragment(t *testing.T, a *impl.SessionCookieAssembler, frag impl.CookieFragment) {
	t.Helper()
	if err := a.AddCookie(frag.SessionID, frag.Index, frag.Total, frag.Payload, frag.MAC); err != nil {
		t.Fatalf("AddCookie(%q, %d/%d) failed: %v", frag.SessionID, frag.Index, frag.Total, err)
	}
}

func TestSealSplitsByMaxFragmentBytes(t *testing.T) {
	a := newCookieAssembler(8, 0)
	payload := []byte("0123456789abcdefghij")
	frags := mustSeal(t, a, "session-a", payload)
	if len(frags) != 3 {
		t.Fatalf("fragments = %d, want 3", len(frags))
	}
	joined := make([]byte, 0, len(payload))
	for i, frag := range frags {
		if frag.SessionID != "session-a" || frag.Index != i || frag.Total != 3 {
			t.Fatalf("fragment %d = %+v, want session-a index %d of 3", i, frag, i)
		}
		if len(frag.Payload) == 0 || len(frag.Payload) > 8 {
			t.Fatalf("fragment %d payload length = %d, want 1..8", i, len(frag.Payload))
		}
		if len(frag.MAC) == 0 {
			t.Fatalf("fragment %d has an empty integrity mark", i)
		}
		joined = append(joined, frag.Payload...)
	}
	if !bytes.Equal(joined, payload) {
		t.Fatalf("joined payload = %q, want %q", joined, payload)
	}
}

func TestSealRejectsBadInputAndBudget(t *testing.T) {
	noSecret := impl.NewSessionCookieAssembler(impl.CookieConfig{MaxFragmentBytes: 8})
	if _, err := noSecret.Seal("session-a", []byte("abc")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("missing secret error = %v, want ErrInvalidRequest", err)
	}
	a := newCookieAssembler(8, 0)
	if _, err := a.Seal("", []byte("abc")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank session error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.Seal("session-a", nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("nil payload error = %v, want ErrInvalidRequest", err)
	}
	small := newCookieAssembler(8, 2)
	if _, err := small.Seal("session-a", make([]byte, 20)); !errors.Is(err, impl.ErrFragmentBudget) {
		t.Fatalf("over budget error = %v, want ErrFragmentBudget", err)
	}
}

func TestAddCookieRejectsTamperedFragment(t *testing.T) {
	a := newCookieAssembler(8, 0)
	frags := mustSeal(t, a, "session-a", []byte("0123456789abcdefghij"))

	badPayload := frags[0]
	badPayload.Payload = append([]byte(nil), frags[0].Payload...)
	badPayload.Payload[0] ^= 0xff
	if err := a.AddCookie(badPayload.SessionID, badPayload.Index, badPayload.Total, badPayload.Payload, badPayload.MAC); !errors.Is(err, impl.ErrFragmentIntegrity) {
		t.Fatalf("tampered payload error = %v, want ErrFragmentIntegrity", err)
	}

	badMAC := frags[0]
	badMAC.MAC = append([]byte(nil), frags[0].MAC...)
	badMAC.MAC[0] ^= 0xff
	if err := a.AddCookie(badMAC.SessionID, badMAC.Index, badMAC.Total, badMAC.Payload, badMAC.MAC); !errors.Is(err, impl.ErrFragmentIntegrity) {
		t.Fatalf("tampered integrity mark error = %v, want ErrFragmentIntegrity", err)
	}
	if stats := a.Stats(); stats.Pending != 0 || stats.Fragments != 0 {
		t.Fatalf("stats after tampered fragments = %+v, want nothing stored", stats)
	}
}

func TestAddCookieRejectsBadIndexAndTotal(t *testing.T) {
	a := newCookieAssembler(8, 0)
	frags := mustSeal(t, a, "session-a", []byte("0123456789abcdefghij"))
	frag := frags[0]
	if err := a.AddCookie(frag.SessionID, -1, frag.Total, frag.Payload, frag.MAC); !errors.Is(err, impl.ErrFragmentIndex) {
		t.Fatalf("negative index error = %v, want ErrFragmentIndex", err)
	}
	if err := a.AddCookie(frag.SessionID, frag.Total, frag.Total, frag.Payload, frag.MAC); !errors.Is(err, impl.ErrFragmentIndex) {
		t.Fatalf("index at total error = %v, want ErrFragmentIndex", err)
	}
	if err := a.AddCookie(frag.SessionID, frag.Index, 0, frag.Payload, frag.MAC); !errors.Is(err, impl.ErrFragmentIndex) {
		t.Fatalf("zero total error = %v, want ErrFragmentIndex", err)
	}
	if stats := a.Stats(); stats.Pending != 0 || stats.Fragments != 0 {
		t.Fatalf("stats after bad indices = %+v, want nothing stored", stats)
	}
}

func TestAddCookieRejectsTotalMismatch(t *testing.T) {
	a := newCookieAssembler(8, 0)
	short := mustSeal(t, a, "session-a", []byte("0123456789"))
	long := mustSeal(t, a, "session-a", []byte("0123456789abcdefghijklmnopqrst"))
	if short[0].Total == long[0].Total {
		t.Fatalf("sealed totals = %d/%d, want different totals", short[0].Total, long[0].Total)
	}
	addFragment(t, a, short[0])
	if err := a.AddCookie(long[0].SessionID, long[0].Index, long[0].Total, long[0].Payload, long[0].MAC); !errors.Is(err, impl.ErrTotalMismatch) {
		t.Fatalf("total mismatch error = %v, want ErrTotalMismatch", err)
	}
	if stats := a.Stats(); stats.Pending != 0 || stats.Fragments != 0 || stats.Rejected != 1 {
		t.Fatalf("stats after total mismatch = %+v, want the group discarded", stats)
	}
}

func TestAddCookieRejectsDuplicateIndex(t *testing.T) {
	a := newCookieAssembler(8, 0)
	frags := mustSeal(t, a, "session-a", []byte("0123456789abcdefghij"))
	addFragment(t, a, frags[0])
	if err := a.AddCookie(frags[0].SessionID, frags[0].Index, frags[0].Total, frags[0].Payload, frags[0].MAC); !errors.Is(err, impl.ErrFragmentDuplicate) {
		t.Fatalf("duplicate index error = %v, want ErrFragmentDuplicate", err)
	}
	if stats := a.Stats(); stats.Pending != 0 || stats.Fragments != 0 || stats.Rejected != 1 {
		t.Fatalf("stats after duplicate = %+v, want the group discarded", stats)
	}
	if _, err := a.Assemble("session-a"); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("assemble after duplicate error = %v, want ErrSessionUnknown", err)
	}
}

func TestAddCookieValidatesSessionAndIntegrityMark(t *testing.T) {
	a := newCookieAssembler(8, 0)
	frags := mustSeal(t, a, "session-a", []byte("0123456789abcdefghij"))
	frag := frags[0]
	if err := a.AddCookie("", frag.Index, frag.Total, frag.Payload, frag.MAC); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank session error = %v, want ErrInvalidRequest", err)
	}
	if err := a.AddCookie(frag.SessionID, frag.Index, frag.Total, frag.Payload, nil); !errors.Is(err, impl.ErrFragmentIntegrity) {
		t.Fatalf("missing integrity mark error = %v, want ErrFragmentIntegrity", err)
	}
	if stats := a.Stats(); stats.Pending != 0 || stats.Fragments != 0 {
		t.Fatalf("stats after rejected adds = %+v, want nothing stored", stats)
	}
}

func TestAssembleReturnsActiveSession(t *testing.T) {
	a := newCookieAssembler(8, 0)
	payload := []byte("0123456789abcdefghij")
	frags := mustSeal(t, a, "session-a", payload)
	addFragment(t, a, frags[2])
	addFragment(t, a, frags[0])
	addFragment(t, a, frags[1])
	state, err := a.Assemble("session-a")
	if err != nil {
		t.Fatalf("Assemble failed: %v", err)
	}
	if !state.Active || state.SessionID != "session-a" || state.Fragments != 3 {
		t.Fatalf("state = %+v, want an active three-fragment session", state)
	}
	if !bytes.Equal(state.Payload, payload) {
		t.Fatalf("assembled payload = %q, want %q", state.Payload, payload)
	}
	if !state.CreatedAt.Equal(cookieNow) {
		t.Fatalf("assembled at = %v, want %v", state.CreatedAt, cookieNow)
	}
	looked, ok := a.Lookup("session-a")
	if !ok || !bytes.Equal(looked.Payload, payload) {
		t.Fatalf("Lookup = %+v/%v, want the active session", looked, ok)
	}
	if stats := a.Stats(); stats.Sessions != 1 || stats.Pending != 0 {
		t.Fatalf("stats = %+v, want one session and no pending", stats)
	}
}

func TestAssembleIsIdempotent(t *testing.T) {
	a := newCookieAssembler(8, 0)
	frags := mustSeal(t, a, "session-a", []byte("0123456789abcdefghij"))
	for _, frag := range frags {
		addFragment(t, a, frag)
	}
	first, err := a.Assemble("session-a")
	if err != nil {
		t.Fatalf("first Assemble failed: %v", err)
	}
	second, err := a.Assemble("session-a")
	if err != nil {
		t.Fatalf("second Assemble failed: %v", err)
	}
	if !bytes.Equal(second.Payload, first.Payload) || second.Fragments != first.Fragments || !second.CreatedAt.Equal(first.CreatedAt) {
		t.Fatalf("second assemble = %+v, want %+v", second, first)
	}
	if stats := a.Stats(); stats.Sessions != 1 || stats.Pending != 0 {
		t.Fatalf("stats = %+v, want one session", stats)
	}
}

func TestAssembleAndDropUnknownSession(t *testing.T) {
	a := newCookieAssembler(8, 0)
	if _, err := a.Assemble("session-missing"); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("assemble unknown error = %v, want ErrSessionUnknown", err)
	}
	if err := a.Drop("session-missing"); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("drop unknown error = %v, want ErrSessionUnknown", err)
	}
	if _, ok := a.Lookup("session-missing"); ok {
		t.Fatal("Lookup reported an unknown session")
	}
}

func TestDropPendingDiscardsFragments(t *testing.T) {
	a := newCookieAssembler(8, 0)
	frags := mustSeal(t, a, "session-a", []byte("0123456789abcdefghij"))
	addFragment(t, a, frags[0])
	addFragment(t, a, frags[1])
	if err := a.Drop("session-a"); err != nil {
		t.Fatalf("Drop failed: %v", err)
	}
	if stats := a.Stats(); stats.Pending != 0 || stats.Fragments != 0 {
		t.Fatalf("stats after drop = %+v, want no pending fragments", stats)
	}
	for _, frag := range frags {
		addFragment(t, a, frag)
	}
	if _, err := a.Assemble("session-a"); err != nil {
		t.Fatalf("assemble after resealing failed: %v", err)
	}
}

func TestAssemblyExpires(t *testing.T) {
	a := newCookieAssembler(8, 0)
	frags := mustSeal(t, a, "session-a", []byte("0123456789abcdefghij"))
	addFragment(t, a, frags[0])
	addFragment(t, a, frags[1])
	a.SetNow(cookieNow.Add(4 * time.Minute))
	if _, err := a.Assemble("session-a"); !errors.Is(err, impl.ErrAssemblyExpired) {
		t.Fatalf("expired assembly error = %v, want ErrAssemblyExpired", err)
	}
	if stats := a.Stats(); stats.Expired != 1 || stats.Pending != 0 || stats.Fragments != 0 {
		t.Fatalf("stats after expiry = %+v, want one expired assembly", stats)
	}
	if _, ok := a.Lookup("session-a"); ok {
		t.Fatal("expired assembly reported an active session")
	}
}

func TestConcurrentAddAndAssemble(t *testing.T) {
	a := newCookieAssembler(8, 0)
	payload := []byte("0123456789abcdefghijklmnopqrst")
	frags := mustSeal(t, a, "session-a", payload)

	var addWG sync.WaitGroup
	addErrs := make(chan error, len(frags))
	for _, frag := range frags {
		frag := frag
		addWG.Add(1)
		go func() {
			defer addWG.Done()
			addErrs <- a.AddCookie(frag.SessionID, frag.Index, frag.Total, frag.Payload, frag.MAC)
		}()
	}
	addWG.Wait()
	close(addErrs)
	for err := range addErrs {
		if err != nil {
			t.Fatalf("concurrent AddCookie error = %v, want nil", err)
		}
	}

	const workers = 8
	var assembleWG sync.WaitGroup
	states := make(chan impl.SessionState, workers)
	assembleErrs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		assembleWG.Add(1)
		go func() {
			defer assembleWG.Done()
			state, err := a.Assemble("session-a")
			states <- state
			assembleErrs <- err
		}()
	}
	assembleWG.Wait()
	close(states)
	close(assembleErrs)
	for err := range assembleErrs {
		if err != nil {
			t.Fatalf("concurrent Assemble error = %v, want nil", err)
		}
	}
	for state := range states {
		if !bytes.Equal(state.Payload, payload) || !state.Active {
			t.Fatalf("concurrent state = %+v, want the active payload", state)
		}
	}
	if stats := a.Stats(); stats.Sessions != 1 || stats.Pending != 0 {
		t.Fatalf("stats after concurrent assembly = %+v, want one session", stats)
	}
}

func TestSnapshotRestorePreservesAssembly(t *testing.T) {
	a := newCookieAssembler(8, 0)
	activePayload := []byte("0123456789abcdefghij")
	activeFrags := mustSeal(t, a, "session-active", activePayload)
	for _, frag := range activeFrags {
		addFragment(t, a, frag)
	}
	if _, err := a.Assemble("session-active"); err != nil {
		t.Fatalf("active Assemble failed: %v", err)
	}
	pendingPayload := []byte("0123456789abcdefghijklmnopqrst")
	pendingFrags := mustSeal(t, a, "session-pending", pendingPayload)
	addFragment(t, a, pendingFrags[0])
	addFragment(t, a, pendingFrags[1])

	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewSessionCookieAssembler(impl.CookieConfig{})
	restored.SetNow(cookieNow.Add(time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config().MaxFragmentBytes != a.Config().MaxFragmentBytes || restored.Config().MaxFragments != a.Config().MaxFragments {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), a.Config())
	}
	active, ok := restored.Lookup("session-active")
	if !ok || !bytes.Equal(active.Payload, activePayload) {
		t.Fatalf("restored active session = %+v/%v, want the original payload", active, ok)
	}
	addFragment(t, restored, pendingFrags[2])
	addFragment(t, restored, pendingFrags[3])
	pending, err := restored.Assemble("session-pending")
	if err != nil {
		t.Fatalf("pending assemble after restore failed: %v", err)
	}
	if !bytes.Equal(pending.Payload, pendingPayload) || !pending.CreatedAt.Equal(cookieNow) {
		t.Fatalf("restored pending session = %+v, want the original payload and creation time", pending)
	}
	if _, err := restored.Assemble("session-active"); err != nil {
		t.Fatalf("active assemble after restore failed: %v", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	a := newCookieAssembler(8, 0)
	payload := []byte("0123456789abcdefghij")
	frags := mustSeal(t, a, "session-a", payload)
	for _, frag := range frags {
		addFragment(t, a, frag)
	}
	if _, err := a.Assemble("session-a"); err != nil {
		t.Fatalf("Assemble failed: %v", err)
	}
	if err := a.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil Restore error = %v, want ErrBadSnapshot", err)
	}
	state, ok := a.Lookup("session-a")
	if !ok || !bytes.Equal(state.Payload, payload) {
		t.Fatalf("session after bad restore = %+v/%v, want the original payload", state, ok)
	}
}
