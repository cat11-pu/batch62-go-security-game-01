package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-net-12"
)

func newCertArbiter(maxRevoked, maxSessions int) *impl.SshUserCertArbiter {
	return impl.NewSshUserCertArbiter(impl.SshCertConfig{
		MaxRevokedPerIssuer:     maxRevoked,
		MaxSessionsPerPrincipal: maxSessions,
	})
}

func mustRegisterIssuer(t *testing.T, a *impl.SshUserCertArbiter, issuerID string, generation int, principals ...string) impl.SshIssuer {
	t.Helper()
	issuer, err := a.RegisterIssuer(issuerID, generation, principals)
	if err != nil {
		t.Fatalf("RegisterIssuer(%q, %d) failed: %v", issuerID, generation, err)
	}
	return issuer
}

func sshTestCert(issuerID string, generation, serial int, principal string) impl.SshCert {
	return impl.SshCert{
		IssuerID:   issuerID,
		Generation: generation,
		Serial:     serial,
		Principal:  principal,
		ValidFrom:  140,
		ValidUntil: 160,
		CriticalOptions: map[string]string{
			"force-command":  "/usr/local/status",
			"source-address": "10.1.1.5",
		},
	}
}

func sshTestRequest() impl.SshSessionRequest {
	return impl.SshSessionRequest{SourceAddress: "10.1.1.5"}
}

func TestRegisterIssuerValidatesAndAdvancesGeneration(t *testing.T) {
	a := newCertArbiter(2, 2)
	if got := a.Config(); got.MaxRevokedPerIssuer != 2 || got.MaxSessionsPerPrincipal != 2 {
		t.Fatalf("Config = %+v, want the constructed limits", got)
	}
	bad := []struct {
		issuerID   string
		generation int
		principals []string
	}{
		{"", 1, []string{"alice"}},
		{"issuer-a", 0, []string{"alice"}},
		{"issuer-a", 1, nil},
		{"issuer-a", 1, []string{""}},
	}
	for _, tc := range bad {
		if _, err := a.RegisterIssuer(tc.issuerID, tc.generation, tc.principals); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("RegisterIssuer(%q, %d, %v) error = %v, want ErrInvalidRequest", tc.issuerID, tc.generation, tc.principals, err)
		}
	}
	first := mustRegisterIssuer(t, a, "issuer-a", 1, "alice")
	if first.IssuerID != "issuer-a" || first.Generation != 1 || first.Retired || first.Principals != 1 {
		t.Fatalf("first issuer = %+v, want generation 1 with alice", first)
	}
	if _, err := a.RegisterIssuer("issuer-a", 1, []string{"alice"}); !errors.Is(err, impl.ErrIssuerExists) {
		t.Fatalf("duplicate generation error = %v, want ErrIssuerExists", err)
	}
	second := mustRegisterIssuer(t, a, "issuer-a", 2, "alice", "bob")
	if second.Generation != 2 || second.Principals != 2 || second.Retired {
		t.Fatalf("second generation = %+v, want generation 2 with two principals", second)
	}
	if _, err := a.RegisterIssuer("issuer-a", 1, []string{"alice"}); !errors.Is(err, impl.ErrGenerationRegression) {
		t.Fatalf("older generation error = %v, want ErrGenerationRegression", err)
	}
	current, ok := a.IssuerInfo("issuer-a")
	if !ok || current.Generation != 2 || current.Principals != 2 {
		t.Fatalf("IssuerInfo = %+v/%v, want generation 2", current, ok)
	}
	if _, ok := a.IssuerInfo("issuer-missing"); ok {
		t.Fatal("IssuerInfo reported an issuer that was never registered")
	}
	if got := a.Stats().Issuers; got != 1 {
		t.Fatalf("Issuers = %d, want 1", got)
	}
}

func TestRetireIssuerBlocksNewAdmissions(t *testing.T) {
	a := newCertArbiter(2, 3)
	if _, err := a.RetireIssuer("issuer-missing"); !errors.Is(err, impl.ErrIssuerUnknown) {
		t.Fatalf("unknown issuer retirement error = %v, want ErrIssuerUnknown", err)
	}
	mustRegisterIssuer(t, a, "issuer-a", 1, "alice")
	generation, err := a.RetireIssuer("issuer-a")
	if err != nil || generation != 1 {
		t.Fatalf("RetireIssuer = %d/%v, want generation 1", generation, err)
	}
	info, ok := a.IssuerInfo("issuer-a")
	if !ok || !info.Retired {
		t.Fatalf("IssuerInfo after retirement = %+v/%v, want retired", info, ok)
	}
	if _, err := a.RetireIssuer("issuer-a"); !errors.Is(err, impl.ErrIssuerRetired) {
		t.Fatalf("second retirement error = %v, want ErrIssuerRetired", err)
	}
	if _, err := a.Admit(sshTestCert("issuer-a", 1, 3, "alice"), sshTestRequest(), 150); !errors.Is(err, impl.ErrIssuerRetired) {
		t.Fatalf("admission after retirement error = %v, want ErrIssuerRetired", err)
	}
	stats := a.Stats()
	if stats.RetiredIssuers != 1 || stats.Rejections != 1 || stats.Admissions != 0 {
		t.Fatalf("stats = %+v, want one retired issuer and one rejection", stats)
	}
}

func TestRevokeSerialBudgetAndGenerationIsolation(t *testing.T) {
	a := newCertArbiter(2, 3)
	mustRegisterIssuer(t, a, "issuer-a", 1, "alice")
	mustRegisterIssuer(t, a, "issuer-a", 2, "alice")
	if err := a.RevokeSerial("issuer-a", 1, 7); err != nil {
		t.Fatalf("first revocation failed: %v", err)
	}
	if !a.IsRevoked("issuer-a", 1, 7) {
		t.Fatal("serial 7 is not revoked in generation 1")
	}
	if err := a.RevokeSerial("issuer-a", 1, 7); err != nil {
		t.Fatalf("repeated revocation failed: %v", err)
	}
	if err := a.RevokeSerial("issuer-a", 1, 8); err != nil {
		t.Fatalf("second revocation failed: %v", err)
	}
	if err := a.RevokeSerial("issuer-a", 1, 9); !errors.Is(err, impl.ErrRevocationBudget) {
		t.Fatalf("over-budget revocation error = %v, want ErrRevocationBudget", err)
	}
	if a.IsRevoked("issuer-a", 1, 9) {
		t.Fatal("over-budget serial was recorded")
	}
	if err := a.RevokeSerial("issuer-a", 2, 8); err != nil {
		t.Fatalf("generation 2 revocation failed: %v", err)
	}
	if !a.IsRevoked("issuer-a", 2, 8) || !a.IsRevoked("issuer-a", 1, 8) {
		t.Fatal("each generation should keep its own revoked serial")
	}
	if err := a.RevokeSerial("issuer-missing", 1, 1); !errors.Is(err, impl.ErrIssuerUnknown) {
		t.Fatalf("unknown issuer revocation error = %v, want ErrIssuerUnknown", err)
	}
	if err := a.RevokeSerial("issuer-a", 9, 1); !errors.Is(err, impl.ErrGenerationMismatch) {
		t.Fatalf("unknown generation revocation error = %v, want ErrGenerationMismatch", err)
	}
	if err := a.RevokeSerial("issuer-a", 1, 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero serial error = %v, want ErrInvalidRequest", err)
	}
	if got := a.Stats().Revocations; got != 3 {
		t.Fatalf("Revocations = %d, want 3", got)
	}
}

func TestAdmitHappyPathFixesOptions(t *testing.T) {
	a := newCertArbiter(2, 3)
	mustRegisterIssuer(t, a, "issuer-a", 1, "alice")
	admission, err := a.Admit(sshTestCert("issuer-a", 1, 3, "alice"), sshTestRequest(), 150)
	if err != nil {
		t.Fatalf("Admit failed: %v", err)
	}
	if admission.SessionID == "" || !admission.Active {
		t.Fatalf("admission = %+v, want an active session with an identifier", admission)
	}
	if admission.IssuerID != "issuer-a" || admission.Generation != 1 || admission.Serial != 3 {
		t.Fatalf("admission certificate identity = %+v, want issuer-a generation 1 serial 3", admission)
	}
	if admission.Principal != "alice" || admission.SourceAddress != "10.1.1.5" || admission.ForcedCommand != "/usr/local/status" {
		t.Fatalf("admission facts = %+v, want alice from 10.1.1.5 forced to status", admission)
	}
	if admission.CreatedAt != 150 {
		t.Fatalf("CreatedAt = %d, want 150", admission.CreatedAt)
	}
	stored, ok := a.LookupSession(admission.SessionID)
	if !ok || stored != admission {
		t.Fatalf("LookupSession = %+v/%v, want %+v", stored, ok, admission)
	}
	if got := a.ActiveSessions("alice"); got != 1 {
		t.Fatalf("ActiveSessions = %d, want 1", got)
	}
	if stats := a.Stats(); stats.Admissions != 1 || stats.ActiveSessions != 1 || stats.Rejections != 0 {
		t.Fatalf("stats = %+v, want one admission", stats)
	}
}

func TestAdmitRejectsMissingCriticalOption(t *testing.T) {
	a := newCertArbiter(2, 3)
	mustRegisterIssuer(t, a, "issuer-a", 1, "alice")
	cases := []map[string]string{
		nil,
		{"force-command": "/usr/local/status"},
		{"source-address": "10.1.1.5"},
		{"force-command": "", "source-address": "10.1.1.5"},
	}
	for _, options := range cases {
		cert := sshTestCert("issuer-a", 1, 3, "alice")
		cert.CriticalOptions = options
		if _, err := a.Admit(cert, sshTestRequest(), 150); !errors.Is(err, impl.ErrMissingCriticalOption) {
			t.Fatalf("Admit with options %v error = %v, want ErrMissingCriticalOption", options, err)
		}
	}
	if got := a.ActiveSessions("alice"); got != 0 {
		t.Fatalf("ActiveSessions = %d, want no session", got)
	}
	if got := a.Stats().Rejections; got != len(cases) {
		t.Fatalf("Rejections = %d, want %d", got, len(cases))
	}
}

func TestAdmitRejectsPrincipalNotAllowed(t *testing.T) {
	a := newCertArbiter(2, 3)
	mustRegisterIssuer(t, a, "issuer-a", 1, "alice")
	if _, err := a.Admit(sshTestCert("issuer-a", 1, 3, "bob"), sshTestRequest(), 150); !errors.Is(err, impl.ErrPrincipalNotAllowed) {
		t.Fatalf("unknown principal error = %v, want ErrPrincipalNotAllowed", err)
	}
	if _, ok := a.LookupSession("session-1"); ok {
		t.Fatal("a rejected certificate created a session")
	}
	if got := a.Stats().Rejections; got != 1 {
		t.Fatalf("Rejections = %d, want 1", got)
	}
}

func TestAdmitRejectsInvalidValidityWindow(t *testing.T) {
	a := newCertArbiter(2, 3)
	mustRegisterIssuer(t, a, "issuer-a", 1, "alice")
	broken := sshTestCert("issuer-a", 1, 3, "alice")
	broken.ValidFrom = 160
	broken.ValidUntil = 140
	if _, err := a.Admit(broken, sshTestRequest(), 150); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("inverted validity error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.Admit(sshTestCert("issuer-a", 1, 3, "alice"), sshTestRequest(), 139); !errors.Is(err, impl.ErrCertNotYetValid) {
		t.Fatalf("early admission error = %v, want ErrCertNotYetValid", err)
	}
	if _, err := a.Admit(sshTestCert("issuer-a", 1, 3, "alice"), sshTestRequest(), 161); !errors.Is(err, impl.ErrCertExpired) {
		t.Fatalf("late admission error = %v, want ErrCertExpired", err)
	}
	if _, err := a.Admit(sshTestCert("issuer-a", 1, 3, "alice"), sshTestRequest(), 150); err != nil {
		t.Fatalf("valid admission failed: %v", err)
	}
}

func TestAdmitRejectsRevokedSerial(t *testing.T) {
	a := newCertArbiter(4, 3)
	mustRegisterIssuer(t, a, "issuer-a", 1, "alice")
	if err := a.RevokeSerial("issuer-a", 1, 7); err != nil {
		t.Fatalf("RevokeSerial failed: %v", err)
	}
	if _, err := a.Admit(sshTestCert("issuer-a", 1, 7, "alice"), sshTestRequest(), 150); !errors.Is(err, impl.ErrSerialRevoked) {
		t.Fatalf("revoked serial error = %v, want ErrSerialRevoked", err)
	}
	if _, err := a.Admit(sshTestCert("issuer-a", 1, 8, "alice"), sshTestRequest(), 150); err != nil {
		t.Fatalf("fresh serial admission failed: %v", err)
	}
	stats := a.Stats()
	if stats.Rejections != 1 || stats.Admissions != 1 {
		t.Fatalf("stats = %+v, want one rejection and one admission", stats)
	}
}

func TestAdmitRejectsAddressMismatchWithoutConsumingBudget(t *testing.T) {
	a := newCertArbiter(2, 1)
	mustRegisterIssuer(t, a, "issuer-a", 1, "alice")
	if _, err := a.Admit(sshTestCert("issuer-a", 1, 3, "alice"), impl.SshSessionRequest{SourceAddress: "10.1.1.9"}, 150); !errors.Is(err, impl.ErrAddressMismatch) {
		t.Fatalf("address mismatch error = %v, want ErrAddressMismatch", err)
	}
	if got := a.ActiveSessions("alice"); got != 0 {
		t.Fatalf("ActiveSessions after mismatch = %d, want 0", got)
	}
	if _, err := a.Admit(sshTestCert("issuer-a", 1, 3, "alice"), sshTestRequest(), 150); err != nil {
		t.Fatalf("admission after address mismatch failed: %v", err)
	}
	if _, err := a.Admit(sshTestCert("issuer-a", 1, 4, "alice"), sshTestRequest(), 150); !errors.Is(err, impl.ErrSessionBudget) {
		t.Fatalf("second session error = %v, want ErrSessionBudget", err)
	}
}

func TestSessionBudgetPerPrincipal(t *testing.T) {
	a := newCertArbiter(2, 1)
	mustRegisterIssuer(t, a, "issuer-a", 1, "alice")
	first, err := a.Admit(sshTestCert("issuer-a", 1, 3, "alice"), sshTestRequest(), 150)
	if err != nil {
		t.Fatalf("first admission failed: %v", err)
	}
	if _, err := a.Admit(sshTestCert("issuer-a", 1, 4, "alice"), sshTestRequest(), 150); !errors.Is(err, impl.ErrSessionBudget) {
		t.Fatalf("over-budget admission error = %v, want ErrSessionBudget", err)
	}
	if err := a.Terminate(first.SessionID); err != nil {
		t.Fatalf("Terminate failed: %v", err)
	}
	if got := a.ActiveSessions("alice"); got != 0 {
		t.Fatalf("ActiveSessions after termination = %d, want 0", got)
	}
	if _, err := a.Admit(sshTestCert("issuer-a", 1, 4, "alice"), sshTestRequest(), 150); err != nil {
		t.Fatalf("admission after termination failed: %v", err)
	}
	if err := a.Terminate("session-missing"); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("unknown session termination error = %v, want ErrSessionUnknown", err)
	}
	if err := a.Terminate(first.SessionID); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("second termination error = %v, want ErrSessionUnknown", err)
	}
	if stats := a.Stats(); stats.Admissions != 2 || stats.Terminated != 1 || stats.ActiveSessions != 1 {
		t.Fatalf("stats = %+v, want two admissions, one termination and one active", stats)
	}
}

func TestSessionSurvivesIssuerRetirement(t *testing.T) {
	a := newCertArbiter(2, 3)
	mustRegisterIssuer(t, a, "issuer-a", 1, "alice")
	admission, err := a.Admit(sshTestCert("issuer-a", 1, 3, "alice"), sshTestRequest(), 150)
	if err != nil {
		t.Fatalf("admission failed: %v", err)
	}
	if _, err := a.RetireIssuer("issuer-a"); err != nil {
		t.Fatalf("RetireIssuer failed: %v", err)
	}
	stored, ok := a.LookupSession(admission.SessionID)
	if !ok || !stored.Active || stored.ForcedCommand != admission.ForcedCommand || stored.Principal != "alice" {
		t.Fatalf("session after retirement = %+v/%v, want the unchanged active session", stored, ok)
	}
	if _, err := a.Admit(sshTestCert("issuer-a", 1, 4, "alice"), sshTestRequest(), 150); !errors.Is(err, impl.ErrIssuerRetired) {
		t.Fatalf("new admission after retirement error = %v, want ErrIssuerRetired", err)
	}
	if err := a.Terminate(admission.SessionID); err != nil {
		t.Fatalf("Terminate after retirement failed: %v", err)
	}
	if got := a.ActiveSessions("alice"); got != 0 {
		t.Fatalf("ActiveSessions = %d, want 0", got)
	}
}

func TestConcurrentAdmitRespectsBudget(t *testing.T) {
	a := newCertArbiter(4, 3)
	mustRegisterIssuer(t, a, "issuer-a", 1, "alice")
	cert := sshTestCert("issuer-a", 1, 3, "alice")
	const workers = 32
	var wg sync.WaitGroup
	results := make(chan impl.SshAdmission, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			admission, err := a.Admit(cert, sshTestRequest(), 150)
			results <- admission
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	admitted := 0
	rejected := 0
	ids := map[string]bool{}
	for admission := range results {
		if admission.SessionID != "" {
			admitted++
			ids[admission.SessionID] = true
		}
	}
	for err := range errs {
		switch {
		case err == nil:
		case errors.Is(err, impl.ErrSessionBudget):
			rejected++
		default:
			t.Fatalf("concurrent admit error = %v, want nil or ErrSessionBudget", err)
		}
	}
	if admitted != 3 || rejected != workers-3 {
		t.Fatalf("admitted/rejected = %d/%d, want 3/%d", admitted, rejected, workers-3)
	}
	if len(ids) != 3 {
		t.Fatalf("session identifiers = %v, want three distinct identifiers", ids)
	}
	stats := a.Stats()
	if stats.Admissions != 3 || stats.Rejections != workers-3 || stats.ActiveSessions != 3 {
		t.Fatalf("stats = %+v, want three admissions and three active sessions", stats)
	}
	if got := a.ActiveSessions("alice"); got != 3 {
		t.Fatalf("ActiveSessions = %d, want 3", got)
	}
}

func TestSnapshotRestorePreservesState(t *testing.T) {
	a := newCertArbiter(4, 3)
	mustRegisterIssuer(t, a, "issuer-a", 1, "alice")
	if err := a.RevokeSerial("issuer-a", 1, 7); err != nil {
		t.Fatalf("RevokeSerial failed: %v", err)
	}
	admission, err := a.Admit(sshTestCert("issuer-a", 1, 3, "alice"), sshTestRequest(), 150)
	if err != nil {
		t.Fatalf("admission failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newCertArbiter(1, 1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != a.Config() {
		t.Fatalf("restored Config = %+v, want %+v", restored.Config(), a.Config())
	}
	before, beforeOK := a.IssuerInfo("issuer-a")
	after, afterOK := restored.IssuerInfo("issuer-a")
	if !beforeOK || !afterOK || before != after {
		t.Fatalf("restored issuer = %+v/%v, want %+v/%v", after, afterOK, before, beforeOK)
	}
	if !restored.IsRevoked("issuer-a", 1, 7) {
		t.Fatal("revocation set was lost in the snapshot")
	}
	stored, ok := restored.LookupSession(admission.SessionID)
	if !ok || stored != admission {
		t.Fatalf("restored session = %+v/%v, want %+v", stored, ok, admission)
	}
	if restored.Stats() != a.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), a.Stats())
	}
	second, err := restored.Admit(sshTestCert("issuer-a", 1, 4, "alice"), sshTestRequest(), 150)
	if err != nil {
		t.Fatalf("admission after restore failed: %v", err)
	}
	if second.SessionID == admission.SessionID {
		t.Fatalf("restored arbiter reused session identifier %q", second.SessionID)
	}
}

func TestRotatedGenerationIsReadOnly(t *testing.T) {
	a := newCertArbiter(2, 3)
	mustRegisterIssuer(t, a, "issuer-a", 1, "alice")
	mustRegisterIssuer(t, a, "issuer-a", 2, "alice", "bob")
	if _, err := a.Admit(sshTestCert("issuer-a", 1, 3, "alice"), sshTestRequest(), 150); !errors.Is(err, impl.ErrGenerationMismatch) {
		t.Fatalf("old generation admission error = %v, want ErrGenerationMismatch", err)
	}
	if _, err := a.Admit(sshTestCert("issuer-a", 2, 3, "bob"), sshTestRequest(), 150); err != nil {
		t.Fatalf("current generation admission failed: %v", err)
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	a := newCertArbiter(2, 3)
	mustRegisterIssuer(t, a, "issuer-a", 1, "alice")
	admission, err := a.Admit(sshTestCert("issuer-a", 1, 3, "alice"), sshTestRequest(), 150)
	if err != nil {
		t.Fatalf("admission failed: %v", err)
	}
	for _, payload := range [][]byte{nil, []byte("not-a-snapshot"), []byte("{}")} {
		if err := a.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", payload, err)
		}
	}
	if info, ok := a.IssuerInfo("issuer-a"); !ok || info.Generation != 1 {
		t.Fatalf("issuer after bad restore = %+v/%v, want generation 1", info, ok)
	}
	if stored, ok := a.LookupSession(admission.SessionID); !ok || !stored.Active {
		t.Fatalf("session after bad restore = %+v/%v, want the active session", stored, ok)
	}
	if _, err := a.Admit(sshTestCert("issuer-a", 1, 4, "alice"), sshTestRequest(), 150); err != nil {
		t.Fatalf("admission after bad restore failed: %v", err)
	}
}
