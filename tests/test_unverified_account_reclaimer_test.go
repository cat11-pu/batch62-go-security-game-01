package task

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	impl "gsb/batch62-go-safety-auth-15"
)

var accountNow = time.Date(2026, 10, 6, 13, 0, 0, 0, time.UTC)

func newReclaimer(cfg impl.ReclaimConfig) *impl.UnverifiedAccountReclaimer {
	r := impl.NewUnverifiedAccountReclaimer(cfg)
	r.SetNow(accountNow)
	return r
}

func reclaimConfig() impl.ReclaimConfig {
	return impl.ReclaimConfig{
		DormantAfter:            24 * time.Hour,
		VerificationTTL:         time.Hour,
		MaxSessionsPerAccount:   2,
		MaxPendingVerifications: 4,
	}
}

func mustRegister(t *testing.T, r *impl.UnverifiedAccountReclaimer, email string) impl.Account {
	t.Helper()
	account, err := r.Register(email)
	if err != nil {
		t.Fatalf("Register(%q) failed: %v", email, err)
	}
	return account
}

func mustVerifyAccount(t *testing.T, r *impl.UnverifiedAccountReclaimer, account impl.Account) impl.Account {
	t.Helper()
	verification, err := r.IssueVerification(account.Email)
	if err != nil {
		t.Fatalf("IssueVerification(%q) failed: %v", account.Email, err)
	}
	verified, err := r.VerifyEmail(account.AccountID, verification.VerificationID, verification.Code)
	if err != nil {
		t.Fatalf("VerifyEmail(%q) failed: %v", account.AccountID, err)
	}
	return verified
}

func TestRegisterNormalizesEmailAndValidates(t *testing.T) {
	r := newReclaimer(reclaimConfig())
	account := mustRegister(t, r, "  Alice@Example.COM. ")
	if account.Email != "alice@example.com" {
		t.Fatalf("Email = %q, want alice@example.com", account.Email)
	}
	if account.State != impl.AccountUnverified || account.Generation != 1 || account.AccountID == "" {
		t.Fatalf("account = %+v, want unverified generation 1", account)
	}
	if !account.CreatedAt.Equal(accountNow) {
		t.Fatalf("CreatedAt = %v, want %v", account.CreatedAt, accountNow)
	}
	for _, email := range []string{"", "nope", "@example.com", "alice@"} {
		if _, err := r.Register(email); !errors.Is(err, impl.ErrInvalidEmail) {
			t.Fatalf("Register(%q) error = %v, want ErrInvalidEmail", email, err)
		}
	}
}

func TestVerifiedEmailBlocksNewRegistration(t *testing.T) {
	r := newReclaimer(reclaimConfig())
	account := mustRegister(t, r, "owner@example.com")
	verified := mustVerifyAccount(t, r, account)
	if verified.State != impl.AccountVerified || verified.Generation != 2 {
		t.Fatalf("verified account = %+v, want verified generation 2", verified)
	}
	if _, err := r.Register(" OWNER@example.com. "); !errors.Is(err, impl.ErrEmailTaken) {
		t.Fatalf("duplicate verified email error = %v, want ErrEmailTaken", err)
	}
	if _, ok := r.LookupAccount("acct-ghost"); ok {
		t.Fatal("LookupAccount found an unknown account")
	}
}

func TestCredentialAttachAndVerification(t *testing.T) {
	r := newReclaimer(reclaimConfig())
	if err := r.AddCredential("acct-ghost", "cred-1", "secret-1"); !errors.Is(err, impl.ErrAccountNotFound) {
		t.Fatalf("unknown account error = %v, want ErrAccountNotFound", err)
	}
	account := mustRegister(t, r, "owner@example.com")
	if err := r.AddCredential(account.AccountID, " ", "secret-1"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank credential error = %v, want ErrInvalidRequest", err)
	}
	if err := r.AddCredential(account.AccountID, "cred-1", "secret-1"); err != nil {
		t.Fatalf("AddCredential failed: %v", err)
	}
	if err := r.AddCredential(account.AccountID, "cred-1", "secret-2"); !errors.Is(err, impl.ErrCredentialExists) {
		t.Fatalf("duplicate credential error = %v, want ErrCredentialExists", err)
	}
	if err := r.VerifyCredential(account.AccountID, "cred-1", "secret-1"); err != nil {
		t.Fatalf("VerifyCredential failed: %v", err)
	}
	if err := r.VerifyCredential(account.AccountID, "cred-1", "wrong"); !errors.Is(err, impl.ErrCredentialInvalid) {
		t.Fatalf("wrong secret error = %v, want ErrCredentialInvalid", err)
	}
	if err := r.VerifyCredential(account.AccountID, "cred-ghost", "secret-1"); !errors.Is(err, impl.ErrCredentialInvalid) {
		t.Fatalf("unknown credential error = %v, want ErrCredentialInvalid", err)
	}
}

func TestDormantAccountRejectsMutations(t *testing.T) {
	r := newReclaimer(reclaimConfig())
	account := mustRegister(t, r, "owner@example.com")
	if err := r.AddCredential(account.AccountID, "cred-1", "secret-1"); err != nil {
		t.Fatalf("AddCredential failed: %v", err)
	}
	r.SetNow(accountNow.Add(25 * time.Hour))
	if n := r.Sweep(); n != 1 {
		t.Fatalf("Sweep = %d, want 1", n)
	}
	current, ok := r.LookupAccount(account.AccountID)
	if !ok || current.State != impl.AccountDormant {
		t.Fatalf("account = %+v/%v, want dormant", current, ok)
	}
	if err := r.AddCredential(account.AccountID, "cred-2", "secret-2"); !errors.Is(err, impl.ErrAccountDormant) {
		t.Fatalf("AddCredential error = %v, want ErrAccountDormant", err)
	}
	if err := r.VerifyCredential(account.AccountID, "cred-1", "secret-1"); !errors.Is(err, impl.ErrAccountDormant) {
		t.Fatalf("VerifyCredential error = %v, want ErrAccountDormant", err)
	}
	if err := r.AddRecoveryChannel(account.AccountID, "ch-1", "backup@example.com"); !errors.Is(err, impl.ErrAccountDormant) {
		t.Fatalf("AddRecoveryChannel error = %v, want ErrAccountDormant", err)
	}
	if _, err := r.OpenSession(account.AccountID); !errors.Is(err, impl.ErrAccountDormant) {
		t.Fatalf("OpenSession error = %v, want ErrAccountDormant", err)
	}
	if _, err := r.RecoveryChannels(account.AccountID); !errors.Is(err, impl.ErrAccountDormant) {
		t.Fatalf("RecoveryChannels error = %v, want ErrAccountDormant", err)
	}
}

func TestRecoveryChannelAttach(t *testing.T) {
	r := newReclaimer(reclaimConfig())
	if err := r.AddRecoveryChannel("acct-ghost", "ch-1", "backup@example.com"); !errors.Is(err, impl.ErrAccountNotFound) {
		t.Fatalf("unknown account error = %v, want ErrAccountNotFound", err)
	}
	account := mustRegister(t, r, "owner@example.com")
	if err := r.AddRecoveryChannel(account.AccountID, " ", "backup@example.com"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank channel error = %v, want ErrInvalidRequest", err)
	}
	if err := r.AddRecoveryChannel(account.AccountID, "ch-1", "backup@example.com"); err != nil {
		t.Fatalf("AddRecoveryChannel failed: %v", err)
	}
	if err := r.AddRecoveryChannel(account.AccountID, "ch-1", "other@example.com"); !errors.Is(err, impl.ErrChannelExists) {
		t.Fatalf("duplicate channel error = %v, want ErrChannelExists", err)
	}
	channels, err := r.RecoveryChannels(account.AccountID)
	if err != nil || len(channels) != 1 || channels[0].Destination != "backup@example.com" {
		t.Fatalf("RecoveryChannels = %+v/%v, want one channel", channels, err)
	}
	if stats := r.Stats(); stats.Channels != 1 {
		t.Fatalf("Channels = %d, want 1", stats.Channels)
	}
}

func TestSessionBudgetAndRevocation(t *testing.T) {
	cfg := reclaimConfig()
	cfg.MaxSessionsPerAccount = 2
	r := newReclaimer(cfg)
	account := mustRegister(t, r, "owner@example.com")
	first, err := r.OpenSession(account.AccountID)
	if err != nil {
		t.Fatalf("OpenSession failed: %v", err)
	}
	second, err := r.OpenSession(account.AccountID)
	if err != nil {
		t.Fatalf("second OpenSession failed: %v", err)
	}
	if first.SessionID == second.SessionID || first.SessionID == "" {
		t.Fatalf("session ids = %q/%q, want distinct non-empty ids", first.SessionID, second.SessionID)
	}
	if _, err := r.OpenSession(account.AccountID); !errors.Is(err, impl.ErrSessionBudget) {
		t.Fatalf("third session error = %v, want ErrSessionBudget", err)
	}
	if err := r.RevokeSession(first.SessionID); err != nil {
		t.Fatalf("RevokeSession failed: %v", err)
	}
	if _, err := r.ValidateSession(first.SessionID); !errors.Is(err, impl.ErrSessionInvalid) {
		t.Fatalf("validate revoked session error = %v, want ErrSessionInvalid", err)
	}
	if err := r.RevokeSession(first.SessionID); !errors.Is(err, impl.ErrSessionInvalid) {
		t.Fatalf("second revoke error = %v, want ErrSessionInvalid", err)
	}
	third, err := r.OpenSession(account.AccountID)
	if err != nil {
		t.Fatalf("OpenSession after revoke failed: %v", err)
	}
	if third.SessionID == first.SessionID || third.SessionID == second.SessionID {
		t.Fatalf("new session reused id %q", third.SessionID)
	}
}

func TestSweepDormancyBoundary(t *testing.T) {
	cfg := reclaimConfig()
	cfg.DormantAfter = time.Hour
	r := newReclaimer(cfg)
	account := mustRegister(t, r, "owner@example.com")
	r.SetNow(accountNow.Add(59 * time.Minute))
	if n := r.Sweep(); n != 0 {
		t.Fatalf("Sweep before boundary = %d, want 0", n)
	}
	r.SetNow(accountNow.Add(time.Hour))
	if n := r.Sweep(); n != 1 {
		t.Fatalf("Sweep at boundary = %d, want 1", n)
	}
	if n := r.Sweep(); n != 0 {
		t.Fatalf("repeated Sweep = %d, want 0", n)
	}
	current, ok := r.LookupAccount(account.AccountID)
	if !ok || current.State != impl.AccountDormant {
		t.Fatalf("account = %+v/%v, want dormant", current, ok)
	}
}

func TestIssueVerificationValidationAndBudget(t *testing.T) {
	r := newReclaimer(reclaimConfig())
	if _, err := r.IssueVerification("nobody@example.com"); !errors.Is(err, impl.ErrAccountNotFound) {
		t.Fatalf("unknown email error = %v, want ErrAccountNotFound", err)
	}
	if _, err := r.IssueVerification("bad-email"); !errors.Is(err, impl.ErrInvalidEmail) {
		t.Fatalf("invalid email error = %v, want ErrInvalidEmail", err)
	}
	cfg := reclaimConfig()
	cfg.MaxPendingVerifications = 1
	budgeted := newReclaimer(cfg)
	account := mustRegister(t, budgeted, "owner@example.com")
	verification, err := budgeted.IssueVerification(account.Email)
	if err != nil {
		t.Fatalf("IssueVerification failed: %v", err)
	}
	if verification.VerificationID == "" || verification.Code == "" || !verification.ExpiresAt.Equal(accountNow.Add(time.Hour)) {
		t.Fatalf("verification = %+v, want id, code and one hour deadline", verification)
	}
	if _, err := budgeted.IssueVerification(account.Email); !errors.Is(err, impl.ErrVerificationBudget) {
		t.Fatalf("second verification error = %v, want ErrVerificationBudget", err)
	}
	verifiedReclaimer := newReclaimer(reclaimConfig())
	verified := mustRegister(t, verifiedReclaimer, "taken@example.com")
	mustVerifyAccount(t, verifiedReclaimer, verified)
	if _, err := verifiedReclaimer.IssueVerification("taken@example.com"); !errors.Is(err, impl.ErrEmailTaken) {
		t.Fatalf("verification for verified email error = %v, want ErrEmailTaken", err)
	}
}

func TestVerifyEmailReclaimsCredentialsAndChannels(t *testing.T) {
	r := newReclaimer(reclaimConfig())
	account := mustRegister(t, r, "owner@example.com")
	if err := r.AddCredential(account.AccountID, "cred-old", "secret-old"); err != nil {
		t.Fatalf("AddCredential failed: %v", err)
	}
	if err := r.AddRecoveryChannel(account.AccountID, "ch-old", "backup@example.com"); err != nil {
		t.Fatalf("AddRecoveryChannel failed: %v", err)
	}
	verified := mustVerifyAccount(t, r, account)
	if verified.State != impl.AccountVerified || verified.Generation != 2 || !verified.VerifiedAt.Equal(accountNow) {
		t.Fatalf("verified account = %+v, want verified generation 2", verified)
	}
	if err := r.VerifyCredential(account.AccountID, "cred-old", "secret-old"); !errors.Is(err, impl.ErrCredentialInvalid) {
		t.Fatalf("old credential error = %v, want ErrCredentialInvalid", err)
	}
	channels, err := r.RecoveryChannels(account.AccountID)
	if err != nil || len(channels) != 0 {
		t.Fatalf("RecoveryChannels = %+v/%v, want none after reclaim", channels, err)
	}
	if err := r.AddCredential(account.AccountID, "cred-new", "secret-new"); err != nil {
		t.Fatalf("AddCredential after verify failed: %v", err)
	}
	if err := r.VerifyCredential(account.AccountID, "cred-new", "secret-new"); err != nil {
		t.Fatalf("new credential failed: %v", err)
	}
	if stats := r.Stats(); stats.Verified != 1 {
		t.Fatalf("Verified = %d, want 1", stats.Verified)
	}
}

func TestVerifyEmailRejectsWrongCode(t *testing.T) {
	r := newReclaimer(reclaimConfig())
	account := mustRegister(t, r, "owner@example.com")
	if err := r.AddCredential(account.AccountID, "cred-1", "secret-1"); err != nil {
		t.Fatalf("AddCredential failed: %v", err)
	}
	verification, err := r.IssueVerification(account.Email)
	if err != nil {
		t.Fatalf("IssueVerification failed: %v", err)
	}
	if _, err := r.VerifyEmail(account.AccountID, verification.VerificationID, "wrong-code"); !errors.Is(err, impl.ErrBadVerification) {
		t.Fatalf("wrong code error = %v, want ErrBadVerification", err)
	}
	current, ok := r.LookupAccount(account.AccountID)
	if !ok || current.State != impl.AccountUnverified {
		t.Fatalf("account = %+v/%v, want still unverified", current, ok)
	}
	if err := r.VerifyCredential(account.AccountID, "cred-1", "secret-1"); err != nil {
		t.Fatalf("credential was purged after a wrong code: %v", err)
	}
}

func TestVerifyEmailRejectsExpiredAssertion(t *testing.T) {
	cfg := reclaimConfig()
	cfg.VerificationTTL = time.Hour
	r := newReclaimer(cfg)
	account := mustRegister(t, r, "owner@example.com")
	verification, err := r.IssueVerification(account.Email)
	if err != nil {
		t.Fatalf("IssueVerification failed: %v", err)
	}
	r.SetNow(accountNow.Add(time.Hour))
	if _, err := r.VerifyEmail(account.AccountID, verification.VerificationID, verification.Code); !errors.Is(err, impl.ErrVerificationExpired) {
		t.Fatalf("expired assertion error = %v, want ErrVerificationExpired", err)
	}
	current, ok := r.LookupAccount(account.AccountID)
	if !ok || current.State != impl.AccountUnverified {
		t.Fatalf("account = %+v/%v, want still unverified", current, ok)
	}
}

func TestVerifyEmailRejectsOtherMailbox(t *testing.T) {
	r := newReclaimer(reclaimConfig())
	first := mustRegister(t, r, "first@example.com")
	second := mustRegister(t, r, "second@example.com")
	verification, err := r.IssueVerification(first.Email)
	if err != nil {
		t.Fatalf("IssueVerification failed: %v", err)
	}
	if _, err := r.VerifyEmail(second.AccountID, verification.VerificationID, verification.Code); !errors.Is(err, impl.ErrEmailMismatch) {
		t.Fatalf("mismatched mailbox error = %v, want ErrEmailMismatch", err)
	}
	current, ok := r.LookupAccount(second.AccountID)
	if !ok || current.State != impl.AccountUnverified {
		t.Fatalf("second account = %+v/%v, want unverified", current, ok)
	}
}

func TestVerifyEmailIsSingleUseAndTerminal(t *testing.T) {
	r := newReclaimer(reclaimConfig())
	account := mustRegister(t, r, "owner@example.com")
	first, err := r.IssueVerification(account.Email)
	if err != nil {
		t.Fatalf("IssueVerification failed: %v", err)
	}
	second, err := r.IssueVerification(account.Email)
	if err != nil {
		t.Fatalf("second IssueVerification failed: %v", err)
	}
	if _, err := r.VerifyEmail(account.AccountID, first.VerificationID, first.Code); err != nil {
		t.Fatalf("VerifyEmail failed: %v", err)
	}
	if _, err := r.VerifyEmail(account.AccountID, first.VerificationID, first.Code); !errors.Is(err, impl.ErrVerificationUsed) {
		t.Fatalf("reused assertion error = %v, want ErrVerificationUsed", err)
	}
	if _, err := r.VerifyEmail(account.AccountID, second.VerificationID, second.Code); !errors.Is(err, impl.ErrAlreadyVerified) {
		t.Fatalf("fresh assertion on verified account error = %v, want ErrAlreadyVerified", err)
	}
	current, ok := r.LookupAccount(account.AccountID)
	if !ok || current.State != impl.AccountVerified || current.Generation != 2 {
		t.Fatalf("account = %+v/%v, want verified generation 2", current, ok)
	}
}

func TestConcurrentVerificationSucceedsOnce(t *testing.T) {
	r := newReclaimer(reclaimConfig())
	account := mustRegister(t, r, "owner@example.com")
	first, err := r.IssueVerification(account.Email)
	if err != nil {
		t.Fatalf("IssueVerification failed: %v", err)
	}
	second, err := r.IssueVerification(account.Email)
	if err != nil {
		t.Fatalf("second IssueVerification failed: %v", err)
	}
	const workers = 16
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		verification := first
		if i%2 == 1 {
			verification = second
		}
		wg.Add(1)
		go func(v impl.Verification) {
			defer wg.Done()
			_, err := r.VerifyEmail(account.AccountID, v.VerificationID, v.Code)
			errs <- err
		}(verification)
	}
	wg.Wait()
	close(errs)
	successes := 0
	for err := range errs {
		if err == nil {
			successes++
			continue
		}
		if !errors.Is(err, impl.ErrVerificationUsed) && !errors.Is(err, impl.ErrAlreadyVerified) {
			t.Fatalf("losing verification error = %v, want a terminal verification error", err)
		}
	}
	if successes != 1 {
		t.Fatalf("successful verifications = %d, want 1", successes)
	}
	current, ok := r.LookupAccount(account.AccountID)
	if !ok || current.State != impl.AccountVerified || current.Generation != 2 {
		t.Fatalf("account = %+v/%v, want verified generation 2", current, ok)
	}
	if stats := r.Stats(); stats.Verified != 1 {
		t.Fatalf("Verified = %d, want 1", stats.Verified)
	}
}

func TestSnapshotRestorePreservesAccountsAndAssertions(t *testing.T) {
	cfg := reclaimConfig()
	cfg.DormantAfter = time.Hour
	r := newReclaimer(cfg)
	verifiedAccount := mustRegister(t, r, "owner@example.com")
	if err := r.AddCredential(verifiedAccount.AccountID, "cred-old", "old-secret-0001"); err != nil {
		t.Fatalf("AddCredential failed: %v", err)
	}
	mustVerifyAccount(t, r, verifiedAccount)
	if err := r.AddCredential(verifiedAccount.AccountID, "cred-new", "new-secret-0001"); err != nil {
		t.Fatalf("AddCredential after verify failed: %v", err)
	}
	if err := r.AddRecoveryChannel(verifiedAccount.AccountID, "ch-new", "backup@example.com"); err != nil {
		t.Fatalf("AddRecoveryChannel failed: %v", err)
	}
	dormant := mustRegister(t, r, "dormant@example.com")
	r.SetNow(accountNow.Add(2 * time.Hour))
	if n := r.Sweep(); n != 1 {
		t.Fatalf("Sweep = %d, want 1", n)
	}
	pending, err := r.IssueVerification(dormant.Email)
	if err != nil {
		t.Fatalf("IssueVerification for dormant account failed: %v", err)
	}
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if strings.Contains(string(data), "new-secret-0001") {
		t.Fatal("snapshot contains a plaintext credential secret")
	}
	restored := impl.NewUnverifiedAccountReclaimer(impl.ReclaimConfig{})
	restored.SetNow(accountNow.Add(2 * time.Hour))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != r.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), r.Config())
	}
	current, ok := restored.LookupAccount(verifiedAccount.AccountID)
	if !ok || current.State != impl.AccountVerified || current.Generation != 2 {
		t.Fatalf("restored verified account = %+v/%v, want verified generation 2", current, ok)
	}
	if err := restored.VerifyCredential(verifiedAccount.AccountID, "cred-new", "new-secret-0001"); err != nil {
		t.Fatalf("restored credential failed: %v", err)
	}
	channels, err := restored.RecoveryChannels(verifiedAccount.AccountID)
	if err != nil || len(channels) != 1 {
		t.Fatalf("restored channels = %+v/%v, want one channel", channels, err)
	}
	dormantCurrent, ok := restored.LookupAccount(dormant.AccountID)
	if !ok || dormantCurrent.State != impl.AccountDormant {
		t.Fatalf("restored dormant account = %+v/%v, want dormant", dormantCurrent, ok)
	}
	verifiedLater, err := restored.VerifyEmail(dormant.AccountID, pending.VerificationID, pending.Code)
	if err != nil || verifiedLater.State != impl.AccountVerified || verifiedLater.Generation != 2 {
		t.Fatalf("verify after restore = %+v/%v, want verified generation 2", verifiedLater, err)
	}
	fresh := mustRegister(t, restored, "fresh@example.com")
	if fresh.AccountID == verifiedAccount.AccountID || fresh.AccountID == dormant.AccountID {
		t.Fatalf("restored sequence reused account id %q", fresh.AccountID)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if current, ok := restored.LookupAccount(fresh.AccountID); !ok || current.State != impl.AccountUnverified {
		t.Fatalf("fresh account after malformed restore = %+v/%v, want unverified", current, ok)
	}
}
