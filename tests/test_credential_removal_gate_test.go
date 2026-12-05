package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-auth-18"
)

func newRemovalGate(max int) *impl.CredentialRemovalGate {
	return impl.NewCredentialRemovalGate(impl.GateConfig{MaxActiveGrants: max})
}

func mustAccount(t *testing.T, g *impl.CredentialRemovalGate, accountID string) {
	t.Helper()
	if err := g.CreateAccount(accountID); err != nil {
		t.Fatalf("CreateAccount(%q) failed: %v", accountID, err)
	}
}

func mustCredential(t *testing.T, g *impl.CredentialRemovalGate, accountID, credentialID string, kind impl.CredentialKind, verified bool) {
	t.Helper()
	if err := g.AddCredential(accountID, credentialID, kind, verified); err != nil {
		t.Fatalf("AddCredential(%q, %q) failed: %v", accountID, credentialID, err)
	}
}

func mustGrant(t *testing.T, g *impl.CredentialRemovalGate, accountID, credentialID string) string {
	t.Helper()
	grant, err := g.IssueReauthGrant(accountID, credentialID)
	if err != nil {
		t.Fatalf("IssueReauthGrant(%q, %q) failed: %v", accountID, credentialID, err)
	}
	return grant
}

func mustRemovalRequest(t *testing.T, g *impl.CredentialRemovalGate, accountID, requestID string, credentialIDs ...string) {
	t.Helper()
	if err := g.RequestRemoval(accountID, requestID, credentialIDs); err != nil {
		t.Fatalf("RequestRemoval(%q, %q) failed: %v", accountID, requestID, err)
	}
}

func sameRemovalResult(a, b impl.RemovalResult) bool {
	if a.RequestID != b.RequestID || a.AccountID != b.AccountID || a.Approved != b.Approved {
		return false
	}
	if a.Strong != b.Strong || a.Weak != b.Weak || a.VerifiedRecovery != b.VerifiedRecovery {
		return false
	}
	if len(a.Removed) != len(b.Removed) {
		return false
	}
	for i := range a.Removed {
		if a.Removed[i] != b.Removed[i] {
			return false
		}
	}
	return true
}

func TestCreateAccountValidatesAndRejectsDuplicates(t *testing.T) {
	g := newRemovalGate(2)
	if err := g.CreateAccount(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank account error = %v, want ErrInvalidRequest", err)
	}
	mustAccount(t, g, "acct-1")
	if err := g.CreateAccount("acct-1"); !errors.Is(err, impl.ErrAccountExists) {
		t.Fatalf("duplicate account error = %v, want ErrAccountExists", err)
	}
	if stats := g.Stats(); stats.Accounts != 1 {
		t.Fatalf("accounts = %d, want 1", stats.Accounts)
	}
}

func TestAddCredentialValidatesInput(t *testing.T) {
	g := newRemovalGate(2)
	if err := g.AddCredential("acct-ghost", "cred-1", impl.KindPasskey, false); !errors.Is(err, impl.ErrAccountNotFound) {
		t.Fatalf("unknown account error = %v, want ErrAccountNotFound", err)
	}
	mustAccount(t, g, "acct-1")
	if err := g.AddCredential("acct-1", " ", impl.KindPasskey, false); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank credential error = %v, want ErrInvalidRequest", err)
	}
	if err := g.AddCredential("acct-1", "cred-1", impl.CredentialKind("badge"), false); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("unknown kind error = %v, want ErrInvalidRequest", err)
	}
	mustCredential(t, g, "acct-1", "cred-1", impl.KindPasskey, false)
	if summary, err := g.AccountSummary("acct-1"); err != nil || summary.Credentials != 1 || summary.Strong != 1 {
		t.Fatalf("summary = %+v/%v, want one strong credential", summary, err)
	}
}

func TestAddCredentialRejectsDuplicatesPerAccount(t *testing.T) {
	g := newRemovalGate(2)
	mustAccount(t, g, "acct-1")
	mustAccount(t, g, "acct-2")
	mustCredential(t, g, "acct-1", "cred-1", impl.KindPasskey, false)
	if err := g.AddCredential("acct-1", "cred-1", impl.KindPassword, false); !errors.Is(err, impl.ErrCredentialExists) {
		t.Fatalf("duplicate credential error = %v, want ErrCredentialExists", err)
	}
	mustCredential(t, g, "acct-2", "cred-1", impl.KindSecurityKey, false)
	one, err := g.AccountSummary("acct-1")
	if err != nil || one.Credentials != 1 || one.Strong != 1 {
		t.Fatalf("acct-1 summary = %+v/%v, want one strong credential", one, err)
	}
	two, err := g.AccountSummary("acct-2")
	if err != nil || two.Credentials != 1 || two.Strong != 1 {
		t.Fatalf("acct-2 summary = %+v/%v, want one strong credential", two, err)
	}
}

func TestAccountSummaryCountsStrengthMix(t *testing.T) {
	g := newRemovalGate(2)
	mustAccount(t, g, "acct-1")
	mustCredential(t, g, "acct-1", "passkey-1", impl.KindPasskey, false)
	mustCredential(t, g, "acct-1", "security-1", impl.KindSecurityKey, false)
	mustCredential(t, g, "acct-1", "password-1", impl.KindPassword, false)
	mustCredential(t, g, "acct-1", "recovery-1", impl.KindRecoveryCode, true)
	mustCredential(t, g, "acct-1", "recovery-2", impl.KindRecoveryCode, false)
	summary, err := g.AccountSummary("acct-1")
	if err != nil {
		t.Fatalf("AccountSummary failed: %v", err)
	}
	if summary.Credentials != 5 || summary.Strong != 2 || summary.Weak != 2 || summary.VerifiedRecovery != 1 {
		t.Fatalf("summary = %+v, want five credentials, two strong, two weak and one verified recovery", summary)
	}
	if _, err := g.AccountSummary("acct-ghost"); !errors.Is(err, impl.ErrAccountNotFound) {
		t.Fatalf("unknown account summary error = %v, want ErrAccountNotFound", err)
	}
}

func TestIssueReauthGrantRequiresStrongCredential(t *testing.T) {
	g := newRemovalGate(2)
	if _, err := g.IssueReauthGrant("acct-ghost", "cred-1"); !errors.Is(err, impl.ErrAccountNotFound) {
		t.Fatalf("unknown account grant error = %v, want ErrAccountNotFound", err)
	}
	mustAccount(t, g, "acct-1")
	mustCredential(t, g, "acct-1", "passkey-1", impl.KindPasskey, false)
	mustCredential(t, g, "acct-1", "password-1", impl.KindPassword, false)
	if _, err := g.IssueReauthGrant("acct-1", "cred-ghost"); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("unknown credential grant error = %v, want ErrCredentialNotFound", err)
	}
	if _, err := g.IssueReauthGrant("acct-1", "password-1"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("weak factor grant error = %v, want ErrInvalidRequest", err)
	}
	grant := mustGrant(t, g, "acct-1", "passkey-1")
	if grant == "" {
		t.Fatal("IssueReauthGrant returned an empty grant")
	}
	if stats := g.Stats(); stats.ActiveGrants != 1 {
		t.Fatalf("active grants = %d, want 1", stats.ActiveGrants)
	}
}

func TestIssueReauthGrantBudget(t *testing.T) {
	g := newRemovalGate(1)
	mustAccount(t, g, "acct-1")
	mustCredential(t, g, "acct-1", "passkey-1", impl.KindPasskey, false)
	mustCredential(t, g, "acct-1", "password-1", impl.KindPassword, false)
	grant := mustGrant(t, g, "acct-1", "passkey-1")
	if _, err := g.IssueReauthGrant("acct-1", "passkey-1"); !errors.Is(err, impl.ErrGrantBudget) {
		t.Fatalf("second grant error = %v, want ErrGrantBudget", err)
	}
	mustRemovalRequest(t, g, "acct-1", "rq-1", "password-1")
	if _, err := g.ApproveRemoval("rq-1", grant); err != nil {
		t.Fatalf("ApproveRemoval failed: %v", err)
	}
	if _, err := g.IssueReauthGrant("acct-1", "passkey-1"); err != nil {
		t.Fatalf("grant after consumption failed: %v", err)
	}
	if stats := g.Stats(); stats.ActiveGrants != 1 {
		t.Fatalf("active grants = %d, want 1", stats.ActiveGrants)
	}
}

func TestRequestRemovalValidatesInput(t *testing.T) {
	g := newRemovalGate(2)
	if err := g.RequestRemoval("acct-ghost", "rq-1", []string{"cred-1"}); !errors.Is(err, impl.ErrAccountNotFound) {
		t.Fatalf("unknown account request error = %v, want ErrAccountNotFound", err)
	}
	mustAccount(t, g, "acct-1")
	mustCredential(t, g, "acct-1", "cred-1", impl.KindPassword, false)
	mustCredential(t, g, "acct-1", "cred-2", impl.KindPassword, false)
	if err := g.RequestRemoval("acct-1", " ", []string{"cred-1"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank request id error = %v, want ErrInvalidRequest", err)
	}
	if err := g.RequestRemoval("acct-1", "rq-1", nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty set error = %v, want ErrInvalidRequest", err)
	}
	if err := g.RequestRemoval("acct-1", "rq-1", []string{"cred-1", " "}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank member error = %v, want ErrInvalidRequest", err)
	}
	if err := g.RequestRemoval("acct-1", "rq-1", []string{"cred-1", "cred-1"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("duplicate member error = %v, want ErrInvalidRequest", err)
	}
	if err := g.RequestRemoval("acct-1", "rq-1", []string{"cred-ghost"}); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("unknown member error = %v, want ErrCredentialNotFound", err)
	}
	if _, ok := g.PendingRequest("rq-1"); ok {
		t.Fatal("a rejected request was recorded")
	}
}

func TestRequestRemovalIsIdempotentAndRejectsConflicts(t *testing.T) {
	g := newRemovalGate(2)
	mustAccount(t, g, "acct-1")
	mustCredential(t, g, "acct-1", "cred-1", impl.KindPassword, false)
	mustCredential(t, g, "acct-1", "cred-2", impl.KindPassword, false)
	mustRemovalRequest(t, g, "acct-1", "rq-1", "cred-1", "cred-2")
	if err := g.RequestRemoval("acct-1", "rq-1", []string{"cred-2", "cred-1"}); err != nil {
		t.Fatalf("idempotent request failed: %v", err)
	}
	if err := g.RequestRemoval("acct-1", "rq-1", []string{"cred-1"}); !errors.Is(err, impl.ErrRequestConflict) {
		t.Fatalf("conflicting request error = %v, want ErrRequestConflict", err)
	}
	mustRemovalRequest(t, g, "acct-1", "rq-2", "cred-1", "cred-2")
	request, ok := g.PendingRequest("rq-2")
	if !ok || request.AccountID != "acct-1" || len(request.CredentialIDs) != 2 {
		t.Fatalf("PendingRequest = %+v/%v, want the acct-1 two-credential request", request, ok)
	}
	if stats := g.Stats(); stats.PendingRemovals != 2 {
		t.Fatalf("pending removals = %d, want 2", stats.PendingRemovals)
	}
}

func TestApproveRemovalRequiresValidGrant(t *testing.T) {
	g := newRemovalGate(2)
	mustAccount(t, g, "acct-1")
	mustCredential(t, g, "acct-1", "passkey-1", impl.KindPasskey, false)
	mustCredential(t, g, "acct-1", "password-1", impl.KindPassword, false)
	mustRemovalRequest(t, g, "acct-1", "rq-1", "password-1")
	if _, err := g.ApproveRemoval("rq-1", "grant-ghost"); !errors.Is(err, impl.ErrGrantInvalid) {
		t.Fatalf("unknown grant error = %v, want ErrGrantInvalid", err)
	}
	summary, err := g.AccountSummary("acct-1")
	if err != nil || summary.Credentials != 2 || summary.Strong != 1 || summary.Weak != 1 {
		t.Fatalf("summary after rejected approval = %+v/%v, want the original mix", summary, err)
	}
	if _, ok := g.PendingRequest("rq-1"); !ok {
		t.Fatal("rejected approval dropped the pending request")
	}
	if stats := g.Stats(); stats.Rejected != 1 || stats.Approved != 0 {
		t.Fatalf("stats after rejected approval = %+v, want one rejection", stats)
	}
}

func TestApproveRemovalCommitsTheWholeRequest(t *testing.T) {
	g := newRemovalGate(2)
	mustAccount(t, g, "acct-1")
	mustCredential(t, g, "acct-1", "passkey-1", impl.KindPasskey, false)
	mustCredential(t, g, "acct-1", "password-1", impl.KindPassword, false)
	mustCredential(t, g, "acct-1", "recovery-1", impl.KindRecoveryCode, true)
	grant := mustGrant(t, g, "acct-1", "passkey-1")
	mustRemovalRequest(t, g, "acct-1", "rq-1", "password-1")
	result, err := g.ApproveRemoval("rq-1", grant)
	if err != nil {
		t.Fatalf("ApproveRemoval failed: %v", err)
	}
	if !result.Approved || result.RequestID != "rq-1" || result.AccountID != "acct-1" || len(result.Removed) != 1 || result.Removed[0] != "password-1" {
		t.Fatalf("result = %+v, want one approved password removal", result)
	}
	if result.Strong != 1 || result.Weak != 0 || result.VerifiedRecovery != 1 {
		t.Fatalf("result strength = %+v, want one strong and one recovery", result)
	}
	summary, err := g.AccountSummary("acct-1")
	if err != nil || summary.Credentials != 2 || summary.Strong != 1 || summary.Weak != 0 || summary.VerifiedRecovery != 1 {
		t.Fatalf("summary after approval = %+v/%v, want the reduced mix", summary, err)
	}
	if _, ok := g.PendingRequest("rq-1"); ok {
		t.Fatal("approved request is still pending")
	}
	stats := g.Stats()
	if stats.Approved != 1 || stats.PendingRemovals != 0 || stats.ActiveGrants != 0 {
		t.Fatalf("stats after approval = %+v, want one approval and no active grant", stats)
	}
}

func TestApproveRemovalRejectsRemovingLastStrongFactor(t *testing.T) {
	g := newRemovalGate(2)
	mustAccount(t, g, "acct-1")
	mustCredential(t, g, "acct-1", "passkey-1", impl.KindPasskey, false)
	mustCredential(t, g, "acct-1", "password-1", impl.KindPassword, false)
	grant := mustGrant(t, g, "acct-1", "passkey-1")
	mustRemovalRequest(t, g, "acct-1", "rq-1", "passkey-1")
	if _, err := g.ApproveRemoval("rq-1", grant); !errors.Is(err, impl.ErrLastFactor) {
		t.Fatalf("last strong factor error = %v, want ErrLastFactor", err)
	}
	summary, err := g.AccountSummary("acct-1")
	if err != nil || summary.Credentials != 2 || summary.Strong != 1 || summary.Weak != 1 {
		t.Fatalf("summary after rejection = %+v/%v, want the original mix", summary, err)
	}
	if _, ok := g.PendingRequest("rq-1"); !ok {
		t.Fatal("rejected request was dropped")
	}
	stats := g.Stats()
	if stats.Rejected != 1 || stats.ActiveGrants != 1 {
		t.Fatalf("stats after rejection = %+v, want one rejection and one unconsumed grant", stats)
	}
}

func TestApproveRemovalIsIdempotent(t *testing.T) {
	g := newRemovalGate(2)
	mustAccount(t, g, "acct-1")
	mustCredential(t, g, "acct-1", "passkey-1", impl.KindPasskey, false)
	mustCredential(t, g, "acct-1", "password-1", impl.KindPassword, false)
	grant := mustGrant(t, g, "acct-1", "passkey-1")
	mustRemovalRequest(t, g, "acct-1", "rq-1", "password-1")
	first, err := g.ApproveRemoval("rq-1", grant)
	if err != nil {
		t.Fatalf("first approval failed: %v", err)
	}
	second, err := g.ApproveRemoval("rq-1", grant)
	if err != nil {
		t.Fatalf("second approval failed: %v", err)
	}
	if !sameRemovalResult(first, second) {
		t.Fatalf("second result = %+v, want %+v", second, first)
	}
	if stats := g.Stats(); stats.Approved != 1 || stats.ActiveGrants != 0 {
		t.Fatalf("stats after repeat approval = %+v, want one approval", stats)
	}
}

func TestConcurrentRemovalsLeaveOneStrongFactor(t *testing.T) {
	g := newRemovalGate(4)
	mustAccount(t, g, "acct-1")
	mustCredential(t, g, "acct-1", "passkey-1", impl.KindPasskey, false)
	mustCredential(t, g, "acct-1", "security-1", impl.KindSecurityKey, false)
	grantA := mustGrant(t, g, "acct-1", "passkey-1")
	grantB := mustGrant(t, g, "acct-1", "security-1")
	mustRemovalRequest(t, g, "acct-1", "rq-a", "passkey-1")
	mustRemovalRequest(t, g, "acct-1", "rq-b", "security-1")

	type outcome struct {
		err error
	}
	var wg sync.WaitGroup
	results := make(chan outcome, 2)
	for _, job := range []struct {
		requestID string
		grant     string
	}{{"rq-a", grantA}, {"rq-b", grantB}} {
		wg.Add(1)
		go func(requestID, grant string) {
			defer wg.Done()
			_, err := g.ApproveRemoval(requestID, grant)
			results <- outcome{err: err}
		}(job.requestID, job.grant)
	}
	wg.Wait()
	close(results)
	success := 0
	rejected := 0
	for result := range results {
		switch {
		case result.err == nil:
			success++
		case errors.Is(result.err, impl.ErrLastFactor):
			rejected++
		default:
			t.Fatalf("concurrent approval error = %v, want nil or ErrLastFactor", result.err)
		}
	}
	if success != 1 || rejected != 1 {
		t.Fatalf("success/rejected = %d/%d, want 1/1", success, rejected)
	}
	summary, err := g.AccountSummary("acct-1")
	if err != nil || summary.Credentials != 1 || summary.Strong != 1 {
		t.Fatalf("summary after concurrent approvals = %+v/%v, want one strong credential", summary, err)
	}
	stats := g.Stats()
	if stats.Approved != 1 || stats.Rejected != 1 {
		t.Fatalf("stats after concurrent approvals = %+v, want one approval and one rejection", stats)
	}
}

func TestRevokeRequestDropsPending(t *testing.T) {
	g := newRemovalGate(2)
	mustAccount(t, g, "acct-1")
	mustCredential(t, g, "acct-1", "passkey-1", impl.KindPasskey, false)
	mustCredential(t, g, "acct-1", "password-1", impl.KindPassword, false)
	grant := mustGrant(t, g, "acct-1", "passkey-1")
	mustRemovalRequest(t, g, "acct-1", "rq-1", "password-1")
	if err := g.RevokeRequest("rq-1"); err != nil {
		t.Fatalf("RevokeRequest failed: %v", err)
	}
	if _, ok := g.PendingRequest("rq-1"); ok {
		t.Fatal("revoked request is still pending")
	}
	if _, err := g.ApproveRemoval("rq-1", grant); !errors.Is(err, impl.ErrRequestNotFound) {
		t.Fatalf("approval after revoke error = %v, want ErrRequestNotFound", err)
	}
	if err := g.RevokeRequest("rq-1"); !errors.Is(err, impl.ErrRequestNotFound) {
		t.Fatalf("second revoke error = %v, want ErrRequestNotFound", err)
	}
	if stats := g.Stats(); stats.PendingRemovals != 0 {
		t.Fatalf("pending removals = %d, want 0", stats.PendingRemovals)
	}
}

func TestSnapshotRestorePreservesGateState(t *testing.T) {
	g := newRemovalGate(4)
	mustAccount(t, g, "acct-1")
	mustCredential(t, g, "acct-1", "passkey-1", impl.KindPasskey, false)
	mustCredential(t, g, "acct-1", "password-1", impl.KindPassword, false)
	mustCredential(t, g, "acct-1", "recovery-1", impl.KindRecoveryCode, true)
	mustAccount(t, g, "acct-2")
	mustCredential(t, g, "acct-2", "security-2", impl.KindSecurityKey, false)
	mustCredential(t, g, "acct-2", "password-2", impl.KindPassword, false)

	pendingGrant := mustGrant(t, g, "acct-1", "passkey-1")
	mustRemovalRequest(t, g, "acct-1", "rq-pending", "password-1")
	doneGrant := mustGrant(t, g, "acct-2", "security-2")
	mustRemovalRequest(t, g, "acct-2", "rq-done", "password-2")
	done, err := g.ApproveRemoval("rq-done", doneGrant)
	if err != nil {
		t.Fatalf("ApproveRemoval failed: %v", err)
	}
	before := g.Stats()
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newRemovalGate(9)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), g.Config())
	}
	if after := restored.Stats(); after != before {
		t.Fatalf("restored stats = %+v, want %+v", after, before)
	}
	if _, ok := restored.PendingRequest("rq-pending"); !ok {
		t.Fatal("restored gate lost the pending request")
	}
	if _, err := restored.ApproveRemoval("rq-pending", pendingGrant); err != nil {
		t.Fatalf("approving restored pending request failed: %v", err)
	}
	replayed, err := restored.ApproveRemoval("rq-done", doneGrant)
	if err != nil {
		t.Fatalf("replaying restored approval failed: %v", err)
	}
	if !sameRemovalResult(replayed, done) {
		t.Fatalf("replayed result = %+v, want %+v", replayed, done)
	}
	afterApprove := restored.Stats()
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if again := restored.Stats(); again != afterApprove {
		t.Fatalf("stats after bad restore = %+v, want %+v", again, afterApprove)
	}
	summary, err := restored.AccountSummary("acct-1")
	if err != nil || summary.Strong != 1 || summary.Credentials != 2 {
		t.Fatalf("summary after bad restore = %+v/%v, want the committed mix", summary, err)
	}
}
