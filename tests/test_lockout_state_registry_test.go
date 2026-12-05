package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-auth-20"
)

func newLockout(cfg impl.LockoutConfig) *impl.LockoutStateRegistry {
	return impl.NewLockoutStateRegistry(cfg)
}

func mustFailure(t *testing.T, r *impl.LockoutStateRegistry, subjectID, sourceID string) impl.FailureVerdict {
	t.Helper()
	verdict, err := r.RecordFailure(subjectID, sourceID)
	if err != nil {
		t.Fatalf("RecordFailure(%q, %q) failed: %v", subjectID, sourceID, err)
	}
	return verdict
}

func TestRecordFailureValidatesInput(t *testing.T) {
	r := newLockout(impl.LockoutConfig{SubjectThreshold: 3, SourceThreshold: 3, MaxTrackedSubjects: 10, MaxTrackedSources: 10})
	if _, err := r.RecordFailure(" ", "source-1"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank subject error = %v, want ErrInvalidRequest", err)
	}
	if _, err := r.RecordFailure("subject-1", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank source error = %v, want ErrInvalidRequest", err)
	}
	if _, ok := r.Counts("subject-1", "source-1"); ok {
		t.Fatal("Counts reported an untracked pair")
	}
	stats := r.Stats()
	if stats.Subjects != 0 || stats.Sources != 0 || stats.SubjectLocks != 0 || stats.SourceLocks != 0 {
		t.Fatalf("stats after rejected failures = %+v, want an empty registry", stats)
	}
}

func TestRecordFailureTracksBothDimensions(t *testing.T) {
	r := newLockout(impl.LockoutConfig{SubjectThreshold: 5, SourceThreshold: 5, MaxTrackedSubjects: 10, MaxTrackedSources: 10})
	first := mustFailure(t, r, "subject-1", "source-1")
	if first.SubjectCount != 1 || first.SourceCount != 1 || first.SubjectLocked || first.SourceLocked {
		t.Fatalf("first verdict = %+v, want 1/1 unlocked", first)
	}
	second := mustFailure(t, r, "subject-2", "source-1")
	if second.SubjectCount != 1 || second.SourceCount != 2 || second.SubjectLocked || second.SourceLocked {
		t.Fatalf("second verdict = %+v, want subject 1 and source 2", second)
	}
	one, ok := r.Counts("subject-1", "source-1")
	if !ok || one.SubjectCount != 1 || one.SourceCount != 2 {
		t.Fatalf("Counts(subject-1, source-1) = %+v/%v, want 1/2", one, ok)
	}
	two, ok := r.Counts("subject-2", "source-1")
	if !ok || two.SubjectCount != 1 || two.SourceCount != 2 {
		t.Fatalf("Counts(subject-2, source-1) = %+v/%v, want 1/2", two, ok)
	}
	if _, ok := r.Counts("subject-ghost", "source-ghost"); ok {
		t.Fatal("Counts reported an unknown pair as tracked")
	}
}

func TestRecordFailureLocksSubject(t *testing.T) {
	r := newLockout(impl.LockoutConfig{SubjectThreshold: 2, SourceThreshold: 5, MaxTrackedSubjects: 10, MaxTrackedSources: 10})
	mustFailure(t, r, "subject-1", "source-1")
	verdict := mustFailure(t, r, "subject-1", "source-1")
	if !verdict.SubjectLocked || verdict.SourceLocked || verdict.SubjectCount != 2 || verdict.SourceCount != 2 {
		t.Fatalf("verdict = %+v, want a subject lock at 2/2", verdict)
	}
	decision, err := r.CheckAccess("subject-1", "source-1")
	if err != nil {
		t.Fatalf("CheckAccess failed: %v", err)
	}
	if decision.Allowed || !decision.SubjectLocked || decision.SourceLocked {
		t.Fatalf("decision = %+v, want a denied subject lock", decision)
	}
	if decision.SubjectRemaining != 0 || decision.SourceRemaining != 3 {
		t.Fatalf("remaining = %d/%d, want 0/3", decision.SubjectRemaining, decision.SourceRemaining)
	}
	stats := r.Stats()
	if stats.SubjectLocks != 1 || stats.SourceLocks != 0 {
		t.Fatalf("stats = %+v, want one subject lock", stats)
	}
}

func TestRecordFailureLocksSource(t *testing.T) {
	r := newLockout(impl.LockoutConfig{SubjectThreshold: 5, SourceThreshold: 2, MaxTrackedSubjects: 10, MaxTrackedSources: 10})
	mustFailure(t, r, "subject-1", "source-1")
	verdict := mustFailure(t, r, "subject-2", "source-1")
	if verdict.SubjectLocked || !verdict.SourceLocked || verdict.SubjectCount != 1 || verdict.SourceCount != 2 {
		t.Fatalf("verdict = %+v, want a source lock at subject 1 and source 2", verdict)
	}
	counts, ok := r.Counts("subject-2", "source-1")
	if !ok || counts.SubjectCount != 1 || counts.SourceCount != 2 || counts.SubjectLocked || !counts.SourceLocked {
		t.Fatalf("counts = %+v/%v, want subject 1 and locked source 2", counts, ok)
	}
	stats := r.Stats()
	if stats.SubjectLocks != 0 || stats.SourceLocks != 1 {
		t.Fatalf("stats = %+v, want one source lock", stats)
	}
}

func TestCheckAccessAllowsBelowThreshold(t *testing.T) {
	r := newLockout(impl.LockoutConfig{SubjectThreshold: 3, SourceThreshold: 3, MaxTrackedSubjects: 10, MaxTrackedSources: 10})
	mustFailure(t, r, "subject-1", "source-1")
	decision, err := r.CheckAccess("subject-1", "source-1")
	if err != nil {
		t.Fatalf("CheckAccess failed: %v", err)
	}
	if !decision.Allowed || decision.SubjectLocked || decision.SourceLocked {
		t.Fatalf("decision = %+v, want an allowed pair", decision)
	}
	if decision.SubjectRemaining != 2 || decision.SourceRemaining != 2 {
		t.Fatalf("remaining = %d/%d, want 2/2", decision.SubjectRemaining, decision.SourceRemaining)
	}
	unknown, err := r.CheckAccess("subject-ghost", "source-ghost")
	if err != nil || !unknown.Allowed {
		t.Fatalf("unknown pair decision = %+v/%v, want allowed", unknown, err)
	}
	if _, err := r.CheckAccess(" ", "source-1"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank subject access error = %v, want ErrInvalidRequest", err)
	}
}

func TestCheckAccessDeniesLockedSubject(t *testing.T) {
	r := newLockout(impl.LockoutConfig{SubjectThreshold: 1, SourceThreshold: 5, MaxTrackedSubjects: 10, MaxTrackedSources: 10})
	mustFailure(t, r, "subject-1", "source-1")
	decision, err := r.CheckAccess("subject-1", "source-2")
	if err != nil {
		t.Fatalf("CheckAccess failed: %v", err)
	}
	if decision.Allowed || !decision.SubjectLocked || decision.SourceLocked {
		t.Fatalf("cross-source decision = %+v, want the subject lock to deny every source", decision)
	}
}

func TestAuthenticateSuccessClearsSubjectOnly(t *testing.T) {
	r := newLockout(impl.LockoutConfig{SubjectThreshold: 5, SourceThreshold: 5, MaxTrackedSubjects: 10, MaxTrackedSources: 10})
	mustFailure(t, r, "subject-1", "source-1")
	mustFailure(t, r, "subject-1", "source-1")
	if err := r.AuthenticateSuccess("subject-1", "source-1"); err != nil {
		t.Fatalf("AuthenticateSuccess failed: %v", err)
	}
	counts, ok := r.Counts("subject-1", "source-1")
	if !ok || counts.SubjectCount != 0 || counts.SourceCount != 2 {
		t.Fatalf("counts after success = %+v/%v, want subject 0 and source 2", counts, ok)
	}
	decision, err := r.CheckAccess("subject-1", "source-1")
	if err != nil || !decision.Allowed {
		t.Fatalf("access after success = %+v/%v, want allowed", decision, err)
	}
	if err := r.AuthenticateSuccess(" ", "source-1"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank success error = %v, want ErrInvalidRequest", err)
	}
}

func TestAuthenticateSuccessRejectsLockedSubject(t *testing.T) {
	r := newLockout(impl.LockoutConfig{SubjectThreshold: 1, SourceThreshold: 5, MaxTrackedSubjects: 10, MaxTrackedSources: 10})
	mustFailure(t, r, "subject-1", "source-1")
	if err := r.AuthenticateSuccess("subject-1", "source-1"); !errors.Is(err, impl.ErrSubjectLocked) {
		t.Fatalf("locked subject success error = %v, want ErrSubjectLocked", err)
	}
	counts, ok := r.Counts("subject-1", "source-1")
	if !ok || counts.SubjectCount != 1 || counts.SourceCount != 1 || !counts.SubjectLocked {
		t.Fatalf("counts after rejected success = %+v/%v, want the locked 1/1 pair", counts, ok)
	}
}

func TestIssueUnlockCredentialRequiresLockAndSingleActive(t *testing.T) {
	r := newLockout(impl.LockoutConfig{SubjectThreshold: 1, SourceThreshold: 5, MaxTrackedSubjects: 10, MaxTrackedSources: 10})
	if _, err := r.IssueUnlockCredential("subject-1"); !errors.Is(err, impl.ErrNotLocked) {
		t.Fatalf("unlocked credential error = %v, want ErrNotLocked", err)
	}
	mustFailure(t, r, "subject-1", "source-1")
	credential, err := r.IssueUnlockCredential("subject-1")
	if err != nil || credential == "" {
		t.Fatalf("IssueUnlockCredential = %q/%v, want a credential", credential, err)
	}
	if _, err := r.IssueUnlockCredential("subject-1"); !errors.Is(err, impl.ErrUnlockPending) {
		t.Fatalf("second credential error = %v, want ErrUnlockPending", err)
	}
	if _, err := r.IssueUnlockCredential(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank subject credential error = %v, want ErrInvalidRequest", err)
	}
	stats := r.Stats()
	if stats.ActiveUnlocks != 1 {
		t.Fatalf("active unlocks = %d, want 1", stats.ActiveUnlocks)
	}
}

func TestUnlockSubjectConsumesCredentialOnce(t *testing.T) {
	r := newLockout(impl.LockoutConfig{SubjectThreshold: 1, SourceThreshold: 5, MaxTrackedSubjects: 10, MaxTrackedSources: 10})
	mustFailure(t, r, "subject-1", "source-1")
	if err := r.UnlockSubject("subject-1", "unlock-ghost"); !errors.Is(err, impl.ErrUnlockInvalid) {
		t.Fatalf("unknown credential error = %v, want ErrUnlockInvalid", err)
	}
	credential, err := r.IssueUnlockCredential("subject-1")
	if err != nil {
		t.Fatalf("IssueUnlockCredential failed: %v", err)
	}
	if err := r.UnlockSubject("subject-1", credential); err != nil {
		t.Fatalf("UnlockSubject failed: %v", err)
	}
	counts, ok := r.Counts("subject-1", "source-1")
	if !ok || counts.SubjectCount != 0 || counts.SubjectLocked || counts.SourceCount != 1 || counts.SourceLocked {
		t.Fatalf("counts after unlock = %+v/%v, want subject 0 and source 1", counts, ok)
	}
	decision, err := r.CheckAccess("subject-1", "source-1")
	if err != nil || !decision.Allowed {
		t.Fatalf("access after unlock = %+v/%v, want allowed", decision, err)
	}
	if err := r.UnlockSubject("subject-1", credential); !errors.Is(err, impl.ErrUnlockConsumed) {
		t.Fatalf("second unlock error = %v, want ErrUnlockConsumed", err)
	}
	stats := r.Stats()
	if stats.SubjectLocks != 0 || stats.ActiveUnlocks != 0 {
		t.Fatalf("stats after unlock = %+v, want no subject lock and no active credential", stats)
	}
}

func TestClearSourceResetsCounters(t *testing.T) {
	r := newLockout(impl.LockoutConfig{SubjectThreshold: 5, SourceThreshold: 1, MaxTrackedSubjects: 10, MaxTrackedSources: 10})
	mustFailure(t, r, "subject-1", "source-1")
	if err := r.ClearSource("source-1"); err != nil {
		t.Fatalf("ClearSource failed: %v", err)
	}
	counts, ok := r.Counts("subject-1", "source-1")
	if !ok || counts.SourceCount != 0 || counts.SourceLocked || counts.SubjectCount != 1 {
		t.Fatalf("counts after clear = %+v/%v, want source 0 and subject 1", counts, ok)
	}
	if decision, err := r.CheckAccess("subject-1", "source-1"); err != nil || !decision.Allowed {
		t.Fatalf("access after clear = %+v/%v, want allowed", decision, err)
	}
	if err := r.ClearSource("source-1"); err != nil {
		t.Fatalf("repeat ClearSource failed: %v", err)
	}
	if err := r.ClearSource("source-ghost"); !errors.Is(err, impl.ErrSourceUnknown) {
		t.Fatalf("unknown source clear error = %v, want ErrSourceUnknown", err)
	}
	if err := r.ClearSource(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank source clear error = %v, want ErrInvalidRequest", err)
	}
}

func TestTrackingBudgetCapsNewDimensions(t *testing.T) {
	r := newLockout(impl.LockoutConfig{SubjectThreshold: 5, SourceThreshold: 5, MaxTrackedSubjects: 1, MaxTrackedSources: 1})
	mustFailure(t, r, "subject-1", "source-1")
	if _, err := r.RecordFailure("subject-2", "source-1"); !errors.Is(err, impl.ErrTrackingBudget) {
		t.Fatalf("new subject error = %v, want ErrTrackingBudget", err)
	}
	if _, err := r.RecordFailure("subject-1", "source-2"); !errors.Is(err, impl.ErrTrackingBudget) {
		t.Fatalf("new source error = %v, want ErrTrackingBudget", err)
	}
	counts, ok := r.Counts("subject-1", "source-1")
	if !ok || counts.SubjectCount != 1 || counts.SourceCount != 1 {
		t.Fatalf("counts after budget rejections = %+v/%v, want 1/1", counts, ok)
	}
	stats := r.Stats()
	if stats.Subjects != 1 || stats.Sources != 1 {
		t.Fatalf("stats = %+v, want one subject and one source", stats)
	}
}

func TestSetThresholdsValidatesAndKeepsCounts(t *testing.T) {
	r := newLockout(impl.LockoutConfig{SubjectThreshold: 5, SourceThreshold: 5, MaxTrackedSubjects: 10, MaxTrackedSources: 10})
	mustFailure(t, r, "subject-1", "source-1")
	if err := r.SetThresholds(0, 5); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero subject threshold error = %v, want ErrInvalidRequest", err)
	}
	if err := r.SetThresholds(5, -1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative source threshold error = %v, want ErrInvalidRequest", err)
	}
	if err := r.SetThresholds(10, 10); err != nil {
		t.Fatalf("SetThresholds failed: %v", err)
	}
	cfg := r.Config()
	if cfg.SubjectThreshold != 10 || cfg.SourceThreshold != 10 {
		t.Fatalf("config = %+v, want thresholds 10/10", cfg)
	}
	counts, ok := r.Counts("subject-1", "source-1")
	if !ok || counts.SubjectCount != 1 || counts.SourceCount != 1 || counts.SubjectLocked || counts.SourceLocked {
		t.Fatalf("counts after threshold change = %+v/%v, want the unchanged 1/1 pair", counts, ok)
	}
	decision, err := r.CheckAccess("subject-1", "source-1")
	if err != nil || !decision.Allowed || decision.SubjectRemaining != 9 || decision.SourceRemaining != 9 {
		t.Fatalf("decision after threshold change = %+v/%v, want 9/9 remaining", decision, err)
	}
}

func TestConcurrentFailuresAreAtomic(t *testing.T) {
	r := newLockout(impl.LockoutConfig{SubjectThreshold: 100, SourceThreshold: 100, MaxTrackedSubjects: 0, MaxTrackedSources: 0})
	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := r.RecordFailure("subject-1", "source-1")
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent failure error = %v, want nil", err)
		}
	}
	counts, ok := r.Counts("subject-1", "source-1")
	if !ok || counts.SubjectCount != workers || counts.SourceCount != workers {
		t.Fatalf("counts after concurrency = %+v/%v, want %d/%d", counts, ok, workers, workers)
	}
}

func TestSnapshotRestorePreservesLockoutState(t *testing.T) {
	r := newLockout(impl.LockoutConfig{SubjectThreshold: 2, SourceThreshold: 2, MaxTrackedSubjects: 10, MaxTrackedSources: 10})
	mustFailure(t, r, "subject-1", "source-1")
	mustFailure(t, r, "subject-1", "source-1")
	credential, err := r.IssueUnlockCredential("subject-1")
	if err != nil {
		t.Fatalf("IssueUnlockCredential failed: %v", err)
	}
	mustFailure(t, r, "subject-2", "source-2")
	before := r.Stats()
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newLockout(impl.LockoutConfig{SubjectThreshold: 9, SourceThreshold: 9, MaxTrackedSubjects: 99, MaxTrackedSources: 99})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != r.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), r.Config())
	}
	if after := restored.Stats(); after != before {
		t.Fatalf("restored stats = %+v, want %+v", after, before)
	}
	locked, ok := restored.Counts("subject-1", "source-1")
	if !ok || locked.SubjectCount != 2 || locked.SourceCount != 2 || !locked.SubjectLocked || !locked.SourceLocked {
		t.Fatalf("restored locked pair = %+v/%v, want the 2/2 locked pair", locked, ok)
	}
	open, ok := restored.Counts("subject-2", "source-2")
	if !ok || open.SubjectCount != 1 || open.SourceCount != 1 || open.SubjectLocked || open.SourceLocked {
		t.Fatalf("restored open pair = %+v/%v, want the 1/1 unlocked pair", open, ok)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.UnlockSubject("subject-1", credential); err != nil {
		t.Fatalf("UnlockSubject after restore failed: %v", err)
	}
	unlocked, ok := restored.Counts("subject-1", "source-1")
	if !ok || unlocked.SubjectCount != 0 || unlocked.SubjectLocked || unlocked.SourceCount != 2 || !unlocked.SourceLocked {
		t.Fatalf("counts after restored unlock = %+v/%v, want subject 0 and the source lock kept", unlocked, ok)
	}
	if err := restored.UnlockSubject("subject-1", credential); !errors.Is(err, impl.ErrUnlockConsumed) {
		t.Fatalf("second unlock after restore error = %v, want ErrUnlockConsumed", err)
	}
	stats := restored.Stats()
	if stats.SubjectLocks != 0 || stats.SourceLocks != 1 || stats.ActiveUnlocks != 0 {
		t.Fatalf("stats after restored unlock = %+v, want one source lock and no active credential", stats)
	}
}
