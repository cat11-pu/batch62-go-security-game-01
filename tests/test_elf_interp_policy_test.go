package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-sys-06"
)

func newPolicy(maxSearchPaths int, subdirs ...string) *impl.ElfInterpPolicy {
	return impl.NewElfInterpPolicy(impl.ElfPolicyConfig{
		MaxSearchPaths: maxSearchPaths,
		OriginSubdirs:  append([]string(nil), subdirs...),
	})
}

func mustTrust(t *testing.T, p *impl.ElfInterpPolicy, path string) int {
	t.Helper()
	generation, err := p.AddTrustedInterp(path)
	if err != nil {
		t.Fatalf("AddTrustedInterp(%q) failed: %v", path, err)
	}
	return generation
}

func mustMount(t *testing.T, p *impl.ElfInterpPolicy, path string, writable bool) {
	t.Helper()
	if err := p.Mount(path, writable); err != nil {
		t.Fatalf("Mount(%q) failed: %v", path, err)
	}
}

func elfInfo(path, interp string, runpath []string, privileged bool) impl.ExecutableInfo {
	return impl.ExecutableInfo{
		Path:       path,
		Interp:     interp,
		RUNPATH:    append([]string(nil), runpath...),
		Privileged: privileged,
	}
}

func mustPlan(t *testing.T, p *impl.ElfInterpPolicy, info impl.ExecutableInfo, env map[string]string) impl.LoadPlan {
	t.Helper()
	plan, err := p.Plan(info, env)
	if err != nil {
		t.Fatalf("Plan(%q) failed: %v", info.Path, err)
	}
	return plan
}

func TestTrustLifecycleBumpsGeneration(t *testing.T) {
	p := newPolicy(8, "lib")
	if p.TrustGeneration() != 1 {
		t.Fatalf("initial trust generation = %d, want 1", p.TrustGeneration())
	}
	if generation := mustTrust(t, p, "/opt/app/ld.so"); generation != 2 {
		t.Fatalf("add generation = %d, want 2", generation)
	}
	if generation := mustTrust(t, p, "/opt/app/ld.so"); generation != 2 {
		t.Fatalf("duplicate add generation = %d, want 2", generation)
	}
	if generation, err := p.RemoveTrustedInterp("/opt/app/ld.so"); err != nil || generation != 3 {
		t.Fatalf("remove = %d/%v, want generation 3", generation, err)
	}
	if _, err := p.RemoveTrustedInterp("/opt/app/ld.so"); !errors.Is(err, impl.ErrInterpUntrusted) {
		t.Fatalf("second remove error = %v, want ErrInterpUntrusted", err)
	}
	if stats := p.Stats(); stats.Trusted != 0 {
		t.Fatalf("stats = %+v, want no trusted interpreters", stats)
	}
}

func TestPlanRejectsUntrustedInterp(t *testing.T) {
	p := newPolicy(8, "lib")
	mustMount(t, p, "/", false)
	_, err := p.Plan(elfInfo("/opt/app/bin/app", "/opt/app/ld.so", []string{"$ORIGIN/lib"}, false), nil)
	if !errors.Is(err, impl.ErrInterpUntrusted) {
		t.Fatalf("Plan error = %v, want ErrInterpUntrusted", err)
	}
	if stats := p.Stats(); stats.Plans != 0 {
		t.Fatalf("stats = %+v, want no plans", stats)
	}
}

func TestPlanRejectsWritableInterpMount(t *testing.T) {
	p := newPolicy(8, "lib")
	mustTrust(t, p, "/opt/app/ld.so")
	mustMount(t, p, "/", false)
	mustMount(t, p, "/opt/app", true)
	info := elfInfo("/opt/app/bin/app", "/opt/app/ld.so", []string{"$ORIGIN/lib"}, false)
	if _, err := p.Plan(info, nil); !errors.Is(err, impl.ErrInterpOnWritableMount) {
		t.Fatalf("Plan error = %v, want ErrInterpOnWritableMount", err)
	}
	mustMount(t, p, "/opt/app", false)
	if _, err := p.Plan(info, nil); err != nil {
		t.Fatalf("Plan after remount failed: %v", err)
	}
}

func TestPlanRejectsUnknownMount(t *testing.T) {
	p := newPolicy(8, "lib")
	mustTrust(t, p, "/opt/app/ld.so")
	_, err := p.Plan(elfInfo("/opt/app/bin/app", "/opt/app/ld.so", nil, false), nil)
	if !errors.Is(err, impl.ErrMountUnknown) {
		t.Fatalf("Plan error = %v, want ErrMountUnknown", err)
	}
}

func TestOriginExpansionWithinAllowedSubdirs(t *testing.T) {
	p := newPolicy(8, "lib")
	mustTrust(t, p, "/opt/app/ld.so")
	mustMount(t, p, "/", false)
	plan := mustPlan(t, p, elfInfo("/opt/app/bin/app", "/opt/app/ld.so", []string{"$ORIGIN/lib"}, false), nil)
	if !reflect.DeepEqual(plan.SearchPaths, []string{"/opt/app/bin/lib"}) {
		t.Fatalf("search paths = %v, want [/opt/app/bin/lib]", plan.SearchPaths)
	}
	if len(plan.Dropped) != 0 {
		t.Fatalf("dropped = %v, want none", plan.Dropped)
	}
	if plan.TrustGeneration != p.TrustGeneration() {
		t.Fatalf("plan generation = %d, want %d", plan.TrustGeneration, p.TrustGeneration())
	}
}

func TestOriginEscapeIsDropped(t *testing.T) {
	p := newPolicy(8, "lib")
	mustTrust(t, p, "/opt/app/ld.so")
	mustMount(t, p, "/", false)
	runpath := []string{"$ORIGIN/lib", "$ORIGIN/../etc", "$ORIGIN/../../tmp"}
	plan := mustPlan(t, p, elfInfo("/opt/app/bin/app", "/opt/app/ld.so", runpath, false), nil)
	if !reflect.DeepEqual(plan.SearchPaths, []string{"/opt/app/bin/lib"}) {
		t.Fatalf("search paths = %v, want only the allowed origin path", plan.SearchPaths)
	}
	if !reflect.DeepEqual(plan.Dropped, []string{"/opt/app/etc", "/opt/tmp"}) {
		t.Fatalf("dropped = %v, want [/opt/app/etc /opt/tmp]", plan.Dropped)
	}
	for _, path := range plan.SearchPaths {
		if path == "/usr/lib" || path == "/lib" {
			t.Fatalf("plan fell back to system directory %q", path)
		}
	}
}

func TestSearchOrderAndDedupe(t *testing.T) {
	p := newPolicy(8, "lib")
	mustTrust(t, p, "/opt/app/ld.so")
	mustMount(t, p, "/", false)
	plan := mustPlan(t, p,
		elfInfo("/opt/app/bin/app", "/opt/app/ld.so", []string{"/a", "/b", "/a"}, false),
		map[string]string{"LD_LIBRARY_PATH": "/c:/b"},
	)
	if !reflect.DeepEqual(plan.SearchPaths, []string{"/a", "/b", "/c"}) {
		t.Fatalf("search paths = %v, want [/a /b /c]", plan.SearchPaths)
	}
}

func TestPrivilegedDropsEnvPaths(t *testing.T) {
	p := newPolicy(8, "lib")
	mustTrust(t, p, "/opt/app/ld.so")
	mustMount(t, p, "/", false)
	env := map[string]string{"LD_LIBRARY_PATH": "/tmp/evil"}
	privileged := mustPlan(t, p, elfInfo("/opt/app/bin/app", "/opt/app/ld.so", []string{"/a"}, true), env)
	if !reflect.DeepEqual(privileged.SearchPaths, []string{"/a"}) {
		t.Fatalf("privileged search paths = %v, want [/a]", privileged.SearchPaths)
	}
	ordinary := mustPlan(t, p, elfInfo("/opt/app/bin/app", "/opt/app/ld.so", []string{"/a"}, false), env)
	if !reflect.DeepEqual(ordinary.SearchPaths, []string{"/a", "/tmp/evil"}) {
		t.Fatalf("ordinary search paths = %v, want [/a /tmp/evil]", ordinary.SearchPaths)
	}
}

func TestSearchPathLimit(t *testing.T) {
	p := newPolicy(2, "lib")
	mustTrust(t, p, "/opt/app/ld.so")
	mustMount(t, p, "/", false)
	_, err := p.Plan(elfInfo("/opt/app/bin/app", "/opt/app/ld.so", []string{"/a", "/b", "/c"}, false), nil)
	if !errors.Is(err, impl.ErrSearchLimit) {
		t.Fatalf("Plan error = %v, want ErrSearchLimit", err)
	}
	if stats := p.Stats(); stats.Plans != 0 {
		t.Fatalf("stats = %+v, want no plans", stats)
	}
}

func TestExecutePlannedLoad(t *testing.T) {
	p := newPolicy(8, "lib")
	mustTrust(t, p, "/opt/app/ld.so")
	mustMount(t, p, "/", false)
	plan := mustPlan(t, p, elfInfo("/opt/app/bin/app", "/opt/app/ld.so", []string{"$ORIGIN/lib"}, false), nil)
	if err := p.Execute(plan.PlanID); err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if err := p.Execute("plan-ghost"); !errors.Is(err, impl.ErrPlanUnknown) {
		t.Fatalf("unknown plan error = %v, want ErrPlanUnknown", err)
	}
}

func TestLongestMountPrefixWins(t *testing.T) {
	p := newPolicy(8, "lib")
	mustTrust(t, p, "/opt/app/ld.so")
	mustTrust(t, p, "/usr/lib/ld.so")
	mustMount(t, p, "/", true)
	mustMount(t, p, "/opt/app", false)
	if _, err := p.Plan(elfInfo("/opt/app/bin/app", "/opt/app/ld.so", nil, false), nil); err != nil {
		t.Fatalf("Plan under read-only mount failed: %v", err)
	}
	_, err := p.Plan(elfInfo("/usr/bin/tool", "/usr/lib/ld.so", nil, false), nil)
	if !errors.Is(err, impl.ErrInterpOnWritableMount) {
		t.Fatalf("Plan under writable mount error = %v, want ErrInterpOnWritableMount", err)
	}
}

func TestBadPathValidation(t *testing.T) {
	p := newPolicy(8, "lib")
	if _, err := p.AddTrustedInterp("relative/ld.so"); !errors.Is(err, impl.ErrBadPath) {
		t.Fatalf("relative trust error = %v, want ErrBadPath", err)
	}
	if err := p.Mount("mnt", false); !errors.Is(err, impl.ErrBadPath) {
		t.Fatalf("relative mount error = %v, want ErrBadPath", err)
	}
	if _, err := p.Plan(elfInfo("app", "/opt/app/ld.so", nil, false), nil); !errors.Is(err, impl.ErrBadPath) {
		t.Fatalf("relative executable error = %v, want ErrBadPath", err)
	}
	if _, err := p.Plan(elfInfo("/opt/app/bin/app", "", nil, false), nil); !errors.Is(err, impl.ErrBadPath) {
		t.Fatalf("empty interpreter error = %v, want ErrBadPath", err)
	}
}

func TestSnapshotRestorePreservesPolicy(t *testing.T) {
	p := newPolicy(8, "lib")
	mustTrust(t, p, "/opt/app/ld.so")
	mustMount(t, p, "/", false)
	plan := mustPlan(t, p, elfInfo("/opt/app/bin/app", "/opt/app/ld.so", []string{"$ORIGIN/lib"}, false), nil)
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewElfInterpPolicy(p.Config())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.TrustGeneration() != p.TrustGeneration() {
		t.Fatalf("restored generation = %d, want %d", restored.TrustGeneration(), p.TrustGeneration())
	}
	if err := restored.Execute(plan.PlanID); err != nil {
		t.Fatalf("Execute after restore failed: %v", err)
	}
	again := mustPlan(t, restored, elfInfo("/opt/app/bin/app", "/opt/app/ld.so", []string{"$ORIGIN/lib"}, false), nil)
	if !reflect.DeepEqual(again.SearchPaths, plan.SearchPaths) {
		t.Fatalf("search paths after restore = %v, want %v", again.SearchPaths, plan.SearchPaths)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	p := newPolicy(8, "lib")
	mustTrust(t, p, "/opt/app/ld.so")
	mustMount(t, p, "/", false)
	plan := mustPlan(t, p, elfInfo("/opt/app/bin/app", "/opt/app/ld.so", []string{"$ORIGIN/lib"}, false), nil)
	for _, payload := range [][]byte{nil, []byte("broken-policy")} {
		if err := p.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", payload, err)
		}
	}
	if err := p.Execute(plan.PlanID); err != nil {
		t.Fatalf("Execute after bad restore failed: %v", err)
	}
	if p.TrustGeneration() != plan.TrustGeneration {
		t.Fatalf("trust generation after bad restore = %d, want %d", p.TrustGeneration(), plan.TrustGeneration)
	}
}

func TestConcurrentPlansShareGeneration(t *testing.T) {
	p := newPolicy(8, "lib")
	mustTrust(t, p, "/opt/app/ld.so")
	mustMount(t, p, "/", false)
	info := elfInfo("/opt/app/bin/app", "/opt/app/ld.so", []string{"$ORIGIN/lib"}, false)
	const workers = 16
	var wg sync.WaitGroup
	plans := make(chan impl.LoadPlan, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			plan, err := p.Plan(info, nil)
			if err != nil {
				errs <- err
				return
			}
			plans <- plan
		}()
	}
	wg.Wait()
	close(plans)
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent Plan failed: %v", err)
	}
	count := 0
	for plan := range plans {
		count++
		if plan.TrustGeneration != p.TrustGeneration() {
			t.Fatalf("plan generation = %d, want %d", plan.TrustGeneration, p.TrustGeneration())
		}
		if !reflect.DeepEqual(plan.SearchPaths, []string{"/opt/app/bin/lib"}) {
			t.Fatalf("plan search paths = %v", plan.SearchPaths)
		}
	}
	if count != workers {
		t.Fatalf("plans = %d, want %d", count, workers)
	}
	if stats := p.Stats(); stats.Plans != workers {
		t.Fatalf("stats = %+v, want %d plans", stats, workers)
	}
}
