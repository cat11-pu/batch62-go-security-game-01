package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch62-go-safety-auth-14"
)

var tenantNow = time.Date(2026, 10, 6, 12, 0, 0, 0, time.UTC)

func newSwitcher(cfg impl.TenantConfig) *impl.TenantSessionSwitcher {
	s := impl.NewTenantSessionSwitcher(cfg)
	s.SetNow(tenantNow)
	return s
}

func tenantConfig() impl.TenantConfig {
	return impl.TenantConfig{MaxSessionsPerSubject: 3, MaxSwitchHistory: 5}
}

func mustGrant(t *testing.T, s *impl.TenantSessionSwitcher, tenantID, subjectID string, assurance int) {
	t.Helper()
	if err := s.GrantAccess(tenantID, subjectID, assurance); err != nil {
		t.Fatalf("GrantAccess(%q, %q) failed: %v", tenantID, subjectID, err)
	}
}

func mustOpen(t *testing.T, s *impl.TenantSessionSwitcher, tenantID, subjectID string, assurance int) impl.TenantSession {
	t.Helper()
	session, err := s.OpenSession(tenantID, subjectID, assurance)
	if err != nil {
		t.Fatalf("OpenSession(%q, %q) failed: %v", tenantID, subjectID, err)
	}
	return session
}

func TestGrantAccessValidationAndDuplicates(t *testing.T) {
	s := newSwitcher(tenantConfig())
	if err := s.GrantAccess(" ", "sub-1", 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank tenant error = %v, want ErrInvalidRequest", err)
	}
	if err := s.GrantAccess("t-a", " ", 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank subject error = %v, want ErrInvalidRequest", err)
	}
	for _, assurance := range []int{-1, 4} {
		if err := s.GrantAccess("t-a", "sub-1", assurance); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("assurance %d error = %v, want ErrInvalidRequest", assurance, err)
		}
	}
	mustGrant(t, s, "t-a", "sub-1", 2)
	if err := s.GrantAccess("t-a", "sub-1", 2); !errors.Is(err, impl.ErrAccessExists) {
		t.Fatalf("duplicate access error = %v, want ErrAccessExists", err)
	}
	access, ok := s.AccessFor("t-a", "sub-1")
	if !ok || access.RequiredAssurance != 2 {
		t.Fatalf("AccessFor = %+v/%v, want required assurance 2", access, ok)
	}
}

func TestRevokeAccessKeepsExistingSessions(t *testing.T) {
	s := newSwitcher(tenantConfig())
	if err := s.RevokeAccess("t-a", "sub-1"); !errors.Is(err, impl.ErrAccessUnknown) {
		t.Fatalf("revoke unknown access error = %v, want ErrAccessUnknown", err)
	}
	mustGrant(t, s, "t-a", "sub-1", 1)
	session := mustOpen(t, s, "t-a", "sub-1", 2)
	if err := s.RevokeAccess("t-a", "sub-1"); err != nil {
		t.Fatalf("RevokeAccess failed: %v", err)
	}
	if err := s.RevokeAccess("t-a", "sub-1"); !errors.Is(err, impl.ErrAccessUnknown) {
		t.Fatalf("second revoke error = %v, want ErrAccessUnknown", err)
	}
	current, err := s.Validate(session.SessionID)
	if err != nil || current.Restricted || current.TenantID != "t-a" {
		t.Fatalf("Validate after revoke = %+v/%v, want active unrestricted session", current, err)
	}
	if _, err := s.OpenSession("t-a", "sub-1", 2); !errors.Is(err, impl.ErrAccessMissing) {
		t.Fatalf("open after revoke error = %v, want ErrAccessMissing", err)
	}
}

func TestOpenSessionRequiresAccessAndAssurance(t *testing.T) {
	s := newSwitcher(tenantConfig())
	if _, err := s.OpenSession("t-a", "sub-1", 2); !errors.Is(err, impl.ErrAccessMissing) {
		t.Fatalf("open without access error = %v, want ErrAccessMissing", err)
	}
	if _, err := s.OpenSession(" ", "sub-1", 2); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank tenant error = %v, want ErrInvalidRequest", err)
	}
	if _, err := s.OpenSession("t-a", "sub-1", 4); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("bad assurance error = %v, want ErrInvalidRequest", err)
	}
	mustGrant(t, s, "t-a", "sub-1", 2)
	if _, err := s.OpenSession("t-a", "sub-1", 1); !errors.Is(err, impl.ErrAssuranceTooLow) {
		t.Fatalf("low assurance error = %v, want ErrAssuranceTooLow", err)
	}
	session := mustOpen(t, s, "t-a", "sub-1", 3)
	if session.SessionID == "" || session.TenantID != "t-a" || session.Assurance != 3 || session.Restricted {
		t.Fatalf("session = %+v, want a fresh unrestricted session", session)
	}
	if !session.IssuedAt.Equal(tenantNow) {
		t.Fatalf("IssuedAt = %v, want %v", session.IssuedAt, tenantNow)
	}
}

func TestSessionBudgetAndRevocation(t *testing.T) {
	cfg := tenantConfig()
	cfg.MaxSessionsPerSubject = 2
	s := newSwitcher(cfg)
	mustGrant(t, s, "t-a", "sub-1", 1)
	first := mustOpen(t, s, "t-a", "sub-1", 2)
	second := mustOpen(t, s, "t-a", "sub-1", 2)
	if _, err := s.OpenSession("t-a", "sub-1", 2); !errors.Is(err, impl.ErrSessionBudget) {
		t.Fatalf("third session error = %v, want ErrSessionBudget", err)
	}
	if err := s.RevokeSession(first.SessionID); err != nil {
		t.Fatalf("RevokeSession failed: %v", err)
	}
	if _, err := s.Validate(first.SessionID); !errors.Is(err, impl.ErrSessionInvalid) {
		t.Fatalf("validate revoked session error = %v, want ErrSessionInvalid", err)
	}
	if err := s.RevokeSession(first.SessionID); !errors.Is(err, impl.ErrSessionInvalid) {
		t.Fatalf("second revoke error = %v, want ErrSessionInvalid", err)
	}
	third := mustOpen(t, s, "t-a", "sub-1", 2)
	if third.SessionID == second.SessionID || third.SessionID == first.SessionID {
		t.Fatalf("new session reused id %q", third.SessionID)
	}
}

func TestValidateAndSessionIdentifiers(t *testing.T) {
	s := newSwitcher(tenantConfig())
	if _, err := s.Validate("session-ghost"); !errors.Is(err, impl.ErrSessionInvalid) {
		t.Fatalf("unknown session error = %v, want ErrSessionInvalid", err)
	}
	mustGrant(t, s, "t-a", "sub-1", 1)
	first := mustOpen(t, s, "t-a", "sub-1", 1)
	second := mustOpen(t, s, "t-a", "sub-1", 1)
	if first.SessionID == second.SessionID || first.SessionID == "" || second.SessionID == "" {
		t.Fatalf("session ids = %q/%q, want distinct non-empty ids", first.SessionID, second.SessionID)
	}
	current, err := s.Validate(second.SessionID)
	if err != nil || current.SessionID != second.SessionID {
		t.Fatalf("Validate = %+v/%v, want %q", current, err, second.SessionID)
	}
	if sessions := s.Sessions("sub-1"); len(sessions) != 2 {
		t.Fatalf("Sessions = %d, want 2", len(sessions))
	}
}

func TestSwitchRetiresSourceAndCreatesTargetSession(t *testing.T) {
	s := newSwitcher(tenantConfig())
	mustGrant(t, s, "t-a", "sub-1", 1)
	mustGrant(t, s, "t-b", "sub-1", 1)
	source := mustOpen(t, s, "t-a", "sub-1", 2)
	result, err := s.Switch(source.SessionID, "t-b")
	if err != nil {
		t.Fatalf("Switch failed: %v", err)
	}
	if result.Session.SessionID == "" || result.Session.SessionID == source.SessionID {
		t.Fatalf("new session id = %q, want a fresh id", result.Session.SessionID)
	}
	if result.Session.TenantID != "t-b" || result.Session.Assurance != 2 || result.Session.Restricted {
		t.Fatalf("new session = %+v, want t-b with assurance 2", result.Session)
	}
	if result.PreviousSessionID != source.SessionID {
		t.Fatalf("PreviousSessionID = %q, want %q", result.PreviousSessionID, source.SessionID)
	}
	if _, err := s.Validate(source.SessionID); !errors.Is(err, impl.ErrSessionInvalid) {
		t.Fatalf("validate source after switch error = %v, want ErrSessionInvalid", err)
	}
	stats := s.Stats()
	if stats.Switches != 1 || stats.ActiveSessions != 1 || stats.Invalidated != 1 {
		t.Fatalf("stats = %+v, want one switch, one active and one invalidated session", stats)
	}
}

func TestSwitchDoesNotLowerAssurance(t *testing.T) {
	s := newSwitcher(tenantConfig())
	mustGrant(t, s, "t-a", "sub-1", 1)
	mustGrant(t, s, "t-b", "sub-1", 1)
	source := mustOpen(t, s, "t-a", "sub-1", 3)
	result, err := s.Switch(source.SessionID, "t-b")
	if err != nil {
		t.Fatalf("Switch failed: %v", err)
	}
	if result.Session.Assurance != 3 {
		t.Fatalf("assurance after switch = %d, want 3", result.Session.Assurance)
	}
}

func TestSwitchMissingTargetAccessKeepsRestrictedSource(t *testing.T) {
	s := newSwitcher(tenantConfig())
	mustGrant(t, s, "t-a", "sub-1", 1)
	source := mustOpen(t, s, "t-a", "sub-1", 2)
	if _, err := s.Switch(source.SessionID, "t-c"); !errors.Is(err, impl.ErrAccessMissing) {
		t.Fatalf("switch without access error = %v, want ErrAccessMissing", err)
	}
	current, err := s.Validate(source.SessionID)
	if err != nil || !current.Restricted || current.TenantID != "t-a" {
		t.Fatalf("source after failed switch = %+v/%v, want restricted t-a session", current, err)
	}
	if stats := s.Stats(); stats.Switches != 0 || stats.ActiveSessions != 1 || stats.Restricted != 1 {
		t.Fatalf("stats = %+v, want one restricted active session and no switch", stats)
	}
}

func TestRestrictedSessionCannotSwitchAgain(t *testing.T) {
	s := newSwitcher(tenantConfig())
	mustGrant(t, s, "t-a", "sub-1", 1)
	source := mustOpen(t, s, "t-a", "sub-1", 2)
	if _, err := s.Switch(source.SessionID, "t-c"); !errors.Is(err, impl.ErrAccessMissing) {
		t.Fatalf("first failed switch error = %v, want ErrAccessMissing", err)
	}
	if _, err := s.Switch(source.SessionID, "t-a"); !errors.Is(err, impl.ErrSessionRestricted) {
		t.Fatalf("restricted switch error = %v, want ErrSessionRestricted", err)
	}
	current, err := s.Validate(source.SessionID)
	if err != nil || !current.Restricted {
		t.Fatalf("validate restricted session = %+v/%v, want restricted", current, err)
	}
}

func TestSwitchTwiceWithSameSourceFails(t *testing.T) {
	s := newSwitcher(tenantConfig())
	mustGrant(t, s, "t-a", "sub-1", 1)
	mustGrant(t, s, "t-b", "sub-1", 1)
	source := mustOpen(t, s, "t-a", "sub-1", 2)
	if _, err := s.Switch(source.SessionID, "t-b"); err != nil {
		t.Fatalf("first switch failed: %v", err)
	}
	if _, err := s.Switch(source.SessionID, "t-b"); !errors.Is(err, impl.ErrSessionInvalid) {
		t.Fatalf("second switch error = %v, want ErrSessionInvalid", err)
	}
	if stats := s.Stats(); stats.Switches != 1 {
		t.Fatalf("Switches = %d, want 1", stats.Switches)
	}
}

func TestSwitchAtSessionBudgetSucceeds(t *testing.T) {
	cfg := tenantConfig()
	cfg.MaxSessionsPerSubject = 1
	s := newSwitcher(cfg)
	mustGrant(t, s, "t-a", "sub-1", 1)
	mustGrant(t, s, "t-b", "sub-1", 1)
	source := mustOpen(t, s, "t-a", "sub-1", 2)
	if _, err := s.Switch(source.SessionID, "t-b"); err != nil {
		t.Fatalf("switch at budget failed: %v", err)
	}
	if _, err := s.OpenSession("t-a", "sub-1", 2); !errors.Is(err, impl.ErrSessionBudget) {
		t.Fatalf("open at budget error = %v, want ErrSessionBudget", err)
	}
	if stats := s.Stats(); stats.ActiveSessions != 1 {
		t.Fatalf("ActiveSessions = %d, want 1", stats.ActiveSessions)
	}
}

func TestSwitchHistoryCapKeepsTombstones(t *testing.T) {
	cfg := tenantConfig()
	cfg.MaxSwitchHistory = 1
	cfg.MaxSessionsPerSubject = 4
	s := newSwitcher(cfg)
	mustGrant(t, s, "t-a", "sub-1", 1)
	mustGrant(t, s, "t-b", "sub-1", 1)
	first := mustOpen(t, s, "t-a", "sub-1", 2)
	second, err := s.Switch(first.SessionID, "t-b")
	if err != nil {
		t.Fatalf("first switch failed: %v", err)
	}
	third, err := s.Switch(second.Session.SessionID, "t-a")
	if err != nil {
		t.Fatalf("second switch failed: %v", err)
	}
	stats := s.Stats()
	if stats.History != 1 || stats.Switches != 2 {
		t.Fatalf("stats = %+v, want one history entry and two switches", stats)
	}
	for _, oldID := range []string{first.SessionID, second.Session.SessionID} {
		if _, err := s.Validate(oldID); !errors.Is(err, impl.ErrSessionInvalid) {
			t.Fatalf("validate retired session %q error = %v, want ErrSessionInvalid", oldID, err)
		}
	}
	if _, err := s.Validate(third.Session.SessionID); err != nil {
		t.Fatalf("validate current session failed: %v", err)
	}
}

func TestConcurrentSwitchSucceedsOnce(t *testing.T) {
	s := newSwitcher(tenantConfig())
	mustGrant(t, s, "t-a", "sub-1", 1)
	mustGrant(t, s, "t-b", "sub-1", 1)
	source := mustOpen(t, s, "t-a", "sub-1", 2)
	const workers = 16
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.Switch(source.SessionID, "t-b")
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	successes := 0
	for err := range errs {
		if err == nil {
			successes++
			continue
		}
		if !errors.Is(err, impl.ErrSessionInvalid) {
			t.Fatalf("losing switch error = %v, want ErrSessionInvalid", err)
		}
	}
	if successes != 1 {
		t.Fatalf("successful switches = %d, want 1", successes)
	}
	stats := s.Stats()
	if stats.Switches != 1 || stats.ActiveSessions != 1 || stats.Invalidated != 1 {
		t.Fatalf("stats = %+v, want one switch and one active session", stats)
	}
}

func TestSnapshotRestorePreservesSessionsAndTombstones(t *testing.T) {
	cfg := tenantConfig()
	cfg.MaxSessionsPerSubject = 4
	s := newSwitcher(cfg)
	mustGrant(t, s, "t-a", "sub-1", 1)
	mustGrant(t, s, "t-b", "sub-1", 1)
	restricted := mustOpen(t, s, "t-a", "sub-1", 2)
	if _, err := s.Switch(restricted.SessionID, "t-c"); !errors.Is(err, impl.ErrAccessMissing) {
		t.Fatalf("failed switch error = %v, want ErrAccessMissing", err)
	}
	plain := mustOpen(t, s, "t-a", "sub-1", 2)
	switched := mustOpen(t, s, "t-a", "sub-1", 3)
	result, err := s.Switch(switched.SessionID, "t-b")
	if err != nil {
		t.Fatalf("switch failed: %v", err)
	}
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewTenantSessionSwitcher(impl.TenantConfig{})
	restored.SetNow(tenantNow.Add(time.Hour))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != s.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), s.Config())
	}
	current, err := restored.Validate(restricted.SessionID)
	if err != nil || !current.Restricted {
		t.Fatalf("restored restricted session = %+v/%v, want restricted", current, err)
	}
	if _, err := restored.Validate(plain.SessionID); err != nil {
		t.Fatalf("restored plain session failed: %v", err)
	}
	if _, err := restored.Validate(switched.SessionID); !errors.Is(err, impl.ErrSessionInvalid) {
		t.Fatalf("restored retired session error = %v, want ErrSessionInvalid", err)
	}
	if _, err := restored.Validate(result.Session.SessionID); err != nil {
		t.Fatalf("restored target session failed: %v", err)
	}
	next := mustOpen(t, restored, "t-a", "sub-1", 2)
	seen := map[string]bool{restricted.SessionID: true, plain.SessionID: true, switched.SessionID: true, result.Session.SessionID: true}
	if seen[next.SessionID] {
		t.Fatalf("restored sequence reused session id %q", next.SessionID)
	}
	stats := restored.Stats()
	if stats.Switches != 1 || stats.Restricted != 1 {
		t.Fatalf("restored stats = %+v, want one switch and one restricted session", stats)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	s := newSwitcher(tenantConfig())
	mustGrant(t, s, "t-a", "sub-1", 1)
	mustGrant(t, s, "t-b", "sub-1", 1)
	source := mustOpen(t, s, "t-a", "sub-1", 2)
	if err := s.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := s.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if _, err := s.Validate(source.SessionID); err != nil {
		t.Fatalf("session after bad restore failed: %v", err)
	}
	if _, err := s.Switch(source.SessionID, "t-b"); err != nil {
		t.Fatalf("switch after bad restore failed: %v", err)
	}
	if stats := s.Stats(); stats.Switches != 1 {
		t.Fatalf("Switches = %d, want 1", stats.Switches)
	}
}
