package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-sys-09"
)

func newCronWarden(maxEntries, maxEnv int) *impl.CronEntryWarden {
	return impl.NewCronEntryWarden(impl.CronConfig{MaxEntriesPerUser: maxEntries, MaxEnvBytesPerUser: maxEnv})
}

func cronPrincipal(groups ...string) impl.Principal {
	return impl.Principal{Name: "alice", Groups: groups}
}

func cronFile(entries ...string) impl.JobFile {
	file := impl.JobFile{Path: "/etc/jobs/alice", Owner: "alice", Env: []string{"A=1"}}
	for _, name := range entries {
		file.Entries = append(file.Entries, impl.JobEntry{Schedule: name, Command: "/bin/run"})
	}
	return file
}

func mustInstall(t *testing.T, w *impl.CronEntryWarden, file impl.JobFile) impl.JobTable {
	t.Helper()
	table, err := w.Install(cronPrincipal("ops"), file)
	if err != nil {
		t.Fatalf("Install failed: %v", err)
	}
	return table
}

func TestSetPolicyValidation(t *testing.T) {
	w := newCronWarden(4, 64)
	if err := w.SetPolicy([]string{" "}, nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank allowed group error = %v, want ErrInvalidRequest", err)
	}
	if err := w.SetPolicy(nil, []string{""}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank denied group error = %v, want ErrInvalidRequest", err)
	}
	if err := w.SetPolicy([]string{"ops", "ops"}, nil); err != nil {
		t.Fatalf("duplicate allowed group failed: %v", err)
	}
	if err := w.SetPolicy([]string{"ops"}, []string{"dev"}); err != nil {
		t.Fatalf("valid policy failed: %v", err)
	}
}

func TestInstallValidatesFields(t *testing.T) {
	w := newCronWarden(4, 64)
	if _, err := w.Install(impl.Principal{}, cronFile("A")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank principal error = %v, want ErrInvalidRequest", err)
	}
	file := cronFile("A")
	file.Path = ""
	if _, err := w.Install(cronPrincipal("ops"), file); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank path error = %v, want ErrInvalidRequest", err)
	}
	file = cronFile("A")
	file.Entries[0].Command = ""
	if _, err := w.Install(cronPrincipal("ops"), file); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank command error = %v, want ErrInvalidRequest", err)
	}
	if stats := w.Stats(); stats.Users != 0 || stats.Rejected != 3 {
		t.Fatalf("stats after invalid installs = %+v, want three rejections and no users", stats)
	}
}

func TestInstallRequiresOwnershipAndSafeFile(t *testing.T) {
	w := newCronWarden(4, 64)
	file := cronFile("A")
	file.Owner = "bob"
	if _, err := w.Install(cronPrincipal("ops"), file); !errors.Is(err, impl.ErrFileNotOwned) {
		t.Fatalf("foreign file error = %v, want ErrFileNotOwned", err)
	}
	file = cronFile("A")
	file.GroupWritable = true
	if _, err := w.Install(cronPrincipal("ops"), file); !errors.Is(err, impl.ErrFileInsecure) {
		t.Fatalf("group-writable file error = %v, want ErrFileInsecure", err)
	}
	file = cronFile("A")
	file.OtherWritable = true
	if _, err := w.Install(cronPrincipal("ops"), file); !errors.Is(err, impl.ErrFileInsecure) {
		t.Fatalf("other-writable file error = %v, want ErrFileInsecure", err)
	}
	if _, ok := w.Table("alice"); ok {
		t.Fatal("rejected files created a job table")
	}
	table := mustInstall(t, w, cronFile("A"))
	if table.Generation != 1 || len(table.Entries) != 1 {
		t.Fatalf("table = %+v, want generation 1 with one entry", table)
	}
}

func TestInstallAdmissionPolicy(t *testing.T) {
	w := newCronWarden(4, 64)
	if err := w.SetPolicy([]string{"ops"}, []string{"dev"}); err != nil {
		t.Fatalf("SetPolicy failed: %v", err)
	}
	if _, err := w.Install(cronPrincipal("ops"), cronFile("A")); err != nil {
		t.Fatalf("allowed user failed: %v", err)
	}
	if _, err := w.Install(cronPrincipal("dev"), cronFile("A")); !errors.Is(err, impl.ErrGroupDenied) {
		t.Fatalf("denied group error = %v, want ErrGroupDenied", err)
	}
	if _, err := w.Install(cronPrincipal("qa"), cronFile("A")); !errors.Is(err, impl.ErrUserNotAllowed) {
		t.Fatalf("unlisted group error = %v, want ErrUserNotAllowed", err)
	}
	open := newCronWarden(4, 64)
	if _, err := open.Install(cronPrincipal("qa"), cronFile("A")); err != nil {
		t.Fatalf("empty policy rejected an unlisted group: %v", err)
	}
}

func TestInstallBudgetsRejectWholeTable(t *testing.T) {
	w := newCronWarden(2, 4)
	if _, err := w.Install(cronPrincipal("ops"), cronFile("A", "B", "C")); !errors.Is(err, impl.ErrEntryBudget) {
		t.Fatalf("entry budget error = %v, want ErrEntryBudget", err)
	}
	file := cronFile("A")
	file.Env = []string{"ABCDE"}
	if _, err := w.Install(cronPrincipal("ops"), file); !errors.Is(err, impl.ErrEnvBudget) {
		t.Fatalf("environment budget error = %v, want ErrEnvBudget", err)
	}
	if _, ok := w.Table("alice"); ok {
		t.Fatal("over-budget file created a job table")
	}
	exact := cronFile("A", "B")
	exact.Env = []string{"ABCD"}
	table, err := w.Install(cronPrincipal("ops"), exact)
	if err != nil {
		t.Fatalf("exact-budget install failed: %v", err)
	}
	if table.EnvBytes != 4 || len(table.Entries) != 2 {
		t.Fatalf("exact-budget table = %+v, want two entries and four environment bytes", table)
	}
}

func TestInstallGenerationsReplaceTable(t *testing.T) {
	w := newCronWarden(4, 64)
	first := mustInstall(t, w, cronFile("A"))
	if first.Generation != 1 {
		t.Fatalf("first generation = %d, want 1", first.Generation)
	}
	second := mustInstall(t, w, cronFile("B", "C"))
	if second.Generation != 2 {
		t.Fatalf("second generation = %d, want 2", second.Generation)
	}
	current, ok := w.Table("alice")
	if !ok || current.Generation != 2 || len(current.Entries) != 2 || current.Entries[0].Schedule != "B" {
		t.Fatalf("current table = %+v/%v, want generation 2 with the replacement entries", current, ok)
	}
	if stats := w.Stats(); stats.Users != 1 || stats.Entries != 2 {
		t.Fatalf("stats = %+v, want one user and two entries", stats)
	}
}

func TestRejectedInstallKeepsPreviousTable(t *testing.T) {
	w := newCronWarden(4, 64)
	first := mustInstall(t, w, cronFile("A"))
	file := cronFile("B")
	file.Owner = "bob"
	if _, err := w.Install(cronPrincipal("ops"), file); !errors.Is(err, impl.ErrFileNotOwned) {
		t.Fatalf("invalid replacement error = %v, want ErrFileNotOwned", err)
	}
	current, ok := w.Table("alice")
	if !ok || current.Generation != first.Generation || current.Entries[0].Schedule != "A" {
		t.Fatalf("table after rejected replacement = %+v/%v, want generation %d", current, ok, first.Generation)
	}
	if stats := w.Stats(); stats.Rejected != 1 {
		t.Fatalf("rejected count = %d, want 1", stats.Rejected)
	}
}

func TestTriggerRequiresTable(t *testing.T) {
	w := newCronWarden(4, 64)
	if _, err := w.Trigger("alice"); !errors.Is(err, impl.ErrTableNotFound) {
		t.Fatalf("trigger without table error = %v, want ErrTableNotFound", err)
	}
}

func TestTriggerSingleInstanceAndFinish(t *testing.T) {
	w := newCronWarden(4, 64)
	mustInstall(t, w, cronFile("A"))
	w.SetTick(10)
	first, err := w.Trigger("alice")
	if err != nil {
		t.Fatalf("first trigger failed: %v", err)
	}
	if !first.Ran || first.Generation != 1 {
		t.Fatalf("first trigger = %+v, want a running generation 1 instance", first)
	}
	w.SetTick(11)
	second, err := w.Trigger("alice")
	if err != nil {
		t.Fatalf("second trigger failed: %v", err)
	}
	if second.Ran || !second.Skipped {
		t.Fatalf("second trigger = %+v, want a skipped result", second)
	}
	if stats := w.Stats(); stats.Running != 1 || stats.Skipped != 1 {
		t.Fatalf("stats while running = %+v, want one running and one skip", stats)
	}
	if err := w.Finish("alice", 2); !errors.Is(err, impl.ErrGenerationMismatch) {
		t.Fatalf("wrong generation finish error = %v, want ErrGenerationMismatch", err)
	}
	if err := w.Finish("alice", 1); err != nil {
		t.Fatalf("Finish failed: %v", err)
	}
	w.SetTick(12)
	third, err := w.Trigger("alice")
	if err != nil || !third.Ran || third.Generation != 1 {
		t.Fatalf("trigger after finish = %+v/%v, want a running generation 1 instance", third, err)
	}
}

func TestFinishValidation(t *testing.T) {
	w := newCronWarden(4, 64)
	if err := w.Finish("alice", 1); !errors.Is(err, impl.ErrTableNotFound) {
		t.Fatalf("finish unknown user error = %v, want ErrTableNotFound", err)
	}
	mustInstall(t, w, cronFile("A"))
	if err := w.Finish("alice", 1); !errors.Is(err, impl.ErrNotRunning) {
		t.Fatalf("finish idle user error = %v, want ErrNotRunning", err)
	}
}

func TestInstallWhileRunningUsesLoadedEntries(t *testing.T) {
	w := newCronWarden(4, 64)
	mustInstall(t, w, cronFile("A"))
	w.SetTick(10)
	run, err := w.Trigger("alice")
	if err != nil || !run.Ran {
		t.Fatalf("trigger before replacement = %+v/%v, want a running instance", run, err)
	}
	replaced := mustInstall(t, w, cronFile("B"))
	if replaced.Generation != 2 {
		t.Fatalf("replacement generation = %d, want 2", replaced.Generation)
	}
	w.SetTick(11)
	skipped, err := w.Trigger("alice")
	if err != nil || !skipped.Skipped {
		t.Fatalf("trigger during old instance = %+v/%v, want a skip", skipped, err)
	}
	if err := w.Finish("alice", 1); err != nil {
		t.Fatalf("finish old generation failed: %v", err)
	}
	w.SetTick(12)
	next, err := w.Trigger("alice")
	if err != nil || !next.Ran || next.Generation != 2 {
		t.Fatalf("trigger after old instance = %+v/%v, want generation 2", next, err)
	}
}

func TestConcurrentTriggerSingleInstance(t *testing.T) {
	w := newCronWarden(4, 64)
	mustInstall(t, w, cronFile("A"))
	w.SetTick(10)
	const workers = 24
	var wg sync.WaitGroup
	results := make(chan impl.TriggerResult, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := w.Trigger("alice")
			results <- result
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent trigger error = %v, want nil", err)
		}
	}
	ran := 0
	skipped := 0
	for result := range results {
		if result.Ran {
			ran++
		}
		if result.Skipped {
			skipped++
		}
	}
	if ran != 1 || skipped != workers-1 {
		t.Fatalf("concurrent trigger results = %d ran/%d skipped, want 1/%d", ran, skipped, workers-1)
	}
	if stats := w.Stats(); stats.Running != 1 || stats.Skipped != workers-1 {
		t.Fatalf("stats after concurrent triggers = %+v, want one running instance", stats)
	}
}

func TestConcurrentInstallKeepsTableWhole(t *testing.T) {
	w := newCronWarden(4, 64)
	mustInstall(t, w, cronFile("base"))
	const workers = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		name := "A"
		if i%2 == 1 {
			name = "B"
		}
		wg.Add(1)
		go func(entry string) {
			defer wg.Done()
			_, err := w.Install(cronPrincipal("ops"), cronFile(entry))
			errs <- err
		}(name)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent install error = %v, want nil", err)
		}
	}
	current, ok := w.Table("alice")
	if !ok || current.Generation != workers+1 {
		t.Fatalf("table after concurrent installs = %+v/%v, want generation %d", current, ok, workers+1)
	}
	if len(current.Entries) != 1 {
		t.Fatalf("entry count after concurrent installs = %d, want 1", len(current.Entries))
	}
	if current.Entries[0].Schedule != "A" && current.Entries[0].Schedule != "B" {
		t.Fatalf("table entry = %q, want a whole A or B table", current.Entries[0].Schedule)
	}
}

func TestSnapshotRestorePreservesRunningState(t *testing.T) {
	w := newCronWarden(4, 64)
	mustInstall(t, w, cronFile("A"))
	w.SetTick(5)
	if _, err := w.Trigger("alice"); err != nil {
		t.Fatalf("Trigger failed: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newCronWarden(4, 64)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if table, ok := restored.Table("alice"); !ok || table.Generation != 1 {
		t.Fatalf("restored table = %+v/%v, want generation 1", table, ok)
	}
	restored.SetTick(6)
	skipped, err := restored.Trigger("alice")
	if err != nil || !skipped.Skipped {
		t.Fatalf("trigger after restore = %+v/%v, want the running instance preserved", skipped, err)
	}
	if err := restored.Finish("alice", 1); err != nil {
		t.Fatalf("Finish after restore failed: %v", err)
	}
	restored.SetTick(7)
	ran, err := restored.Trigger("alice")
	if err != nil || !ran.Ran {
		t.Fatalf("trigger after finishing restored instance = %+v/%v, want a run", ran, err)
	}
	replaced, err := restored.Install(cronPrincipal("ops"), cronFile("B"))
	if err != nil || replaced.Generation != 2 {
		t.Fatalf("install after restore = %+v/%v, want generation 2", replaced, err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	w := newCronWarden(4, 64)
	mustInstall(t, w, cronFile("A"))
	if err := w.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := w.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := w.Table("alice"); !ok {
		t.Fatal("bad restore removed the job table")
	}
}
