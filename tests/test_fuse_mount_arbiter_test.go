package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-sys-07"
)

func newMountArbiter() *impl.FuseMountArbiter {
	return impl.NewFuseMountArbiter(impl.MountConfig{UserAllowOther: true, MaxMounts: 8})
}

func defaultMountRequest() impl.MountRequest {
	return impl.MountRequest{
		Caller: impl.Identity{Name: "alice"},
		Mountpoint: impl.PathNode{
			Path:  "/srv/data",
			Owner: "alice",
		},
		Parents: []impl.PathNode{
			{Path: "/srv", Owner: "alice"},
			{Path: "/", Owner: "root"},
		},
		Options: []string{"ro", "nosuid"},
	}
}

func mustMount(t *testing.T, a *impl.FuseMountArbiter, req impl.MountRequest) impl.Mount {
	t.Helper()
	mount, err := a.Mount(req)
	if err != nil {
		t.Fatalf("Mount(%q) failed: %v", req.Mountpoint.Path, err)
	}
	return mount
}

func mustUnmount(t *testing.T, a *impl.FuseMountArbiter, mountpoint string) {
	t.Helper()
	if err := a.Unmount(mountpoint); err != nil {
		t.Fatalf("Unmount(%q) failed: %v", mountpoint, err)
	}
}

func TestMountRejectsInvalidArguments(t *testing.T) {
	a := newMountArbiter()
	if _, err := a.Mount(impl.MountRequest{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty request error = %v, want ErrInvalidRequest", err)
	}
	req := defaultMountRequest()
	req.Mountpoint.Path = ""
	if _, err := a.Mount(req); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank mountpoint error = %v, want ErrInvalidRequest", err)
	}
	req = defaultMountRequest()
	req.Parents = []impl.PathNode{{Path: "", Owner: "alice"}}
	if _, err := a.Mount(req); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank parent error = %v, want ErrInvalidRequest", err)
	}
	req = defaultMountRequest()
	req.Options = []string{"bogus"}
	if _, err := a.Mount(req); !errors.Is(err, impl.ErrOptionUnknown) {
		t.Fatalf("unknown option error = %v, want ErrOptionUnknown", err)
	}
	stats := a.Stats()
	if stats.Mounts != 0 || stats.Rejected != 4 {
		t.Fatalf("stats after invalid mounts = %+v, want zero mounts and four rejections", stats)
	}
}

func TestMountRequiresMountpointOwnership(t *testing.T) {
	a := newMountArbiter()
	req := defaultMountRequest()
	req.Mountpoint.Owner = "bob"
	if _, err := a.Mount(req); !errors.Is(err, impl.ErrNotOwner) {
		t.Fatalf("foreign mountpoint error = %v, want ErrNotOwner", err)
	}
	if stats := a.Stats(); stats.Mounts != 0 || stats.Rejected != 1 {
		t.Fatalf("stats after foreign mount = %+v, want one rejection", stats)
	}
	req.Caller = impl.Identity{Name: "root", Privileged: true}
	mount, err := a.Mount(req)
	if err != nil {
		t.Fatalf("privileged mount failed: %v", err)
	}
	if mount.Owner != "bob" || mount.Mountpoint != "/srv/data" {
		t.Fatalf("privileged mount = %+v, want establishment owner bob", mount)
	}
}

func TestMountRejectsDuplicateMountpoint(t *testing.T) {
	a := newMountArbiter()
	req := defaultMountRequest()
	first := mustMount(t, a, req)
	req.Options = []string{"ro", "nodev"}
	if _, err := a.Mount(req); !errors.Is(err, impl.ErrMountpointBusy) {
		t.Fatalf("duplicate mount error = %v, want ErrMountpointBusy", err)
	}
	current, ok := a.Lookup("/srv/data")
	if !ok || current.Generation != first.Generation || len(current.Options) != 2 {
		t.Fatalf("mount after duplicate = %+v/%v, want the first record unchanged", current, ok)
	}
	mustUnmount(t, a, "/srv/data")
	second := mustMount(t, a, req)
	if second.Generation != first.Generation+1 {
		t.Fatalf("generation after remount = %d, want %d", second.Generation, first.Generation+1)
	}
}

func TestMountOptionPolicy(t *testing.T) {
	closed := impl.NewFuseMountArbiter(impl.MountConfig{UserAllowOther: false, MaxMounts: 8})
	req := defaultMountRequest()
	req.Options = []string{"allow_other"}
	if _, err := closed.Mount(req); !errors.Is(err, impl.ErrOptionDenied) {
		t.Fatalf("allow_other under closed switch error = %v, want ErrOptionDenied", err)
	}
	a := newMountArbiter()
	req.Options = []string{"allow_root"}
	if _, err := a.Mount(req); !errors.Is(err, impl.ErrOptionDenied) {
		t.Fatalf("unprivileged allow_root error = %v, want ErrOptionDenied", err)
	}
	req.Caller = impl.Identity{Name: "root", Privileged: true}
	mount, err := a.Mount(req)
	if err != nil {
		t.Fatalf("privileged allow_root failed: %v", err)
	}
	if len(mount.Options) != 1 || mount.Options[0] != "allow_root" {
		t.Fatalf("mount options = %v, want allow_root only", mount.Options)
	}
}

func TestMountDedupesOptions(t *testing.T) {
	a := newMountArbiter()
	req := defaultMountRequest()
	req.Options = []string{"ro", "ro", "nosuid", "ro"}
	mount := mustMount(t, a, req)
	if len(mount.Options) != 2 || mount.Options[0] != "ro" || mount.Options[1] != "nosuid" {
		t.Fatalf("mount options = %v, want [ro nosuid]", mount.Options)
	}
	req.Options = []string{"nodev", "nodev"}
	req.Mountpoint.Path = "/srv/other"
	second := mustMount(t, a, req)
	if len(second.Options) != 1 || second.Options[0] != "nodev" {
		t.Fatalf("second mount options = %v, want [nodev]", second.Options)
	}
}

func TestNarrowOptionsOnlyReduces(t *testing.T) {
	a := newMountArbiter()
	req := defaultMountRequest()
	req.Options = []string{"ro", "nosuid"}
	mustMount(t, a, req)
	caller := impl.Identity{Name: "alice"}
	narrowed, err := a.NarrowOptions(caller, "/srv/data", []string{"ro"})
	if err != nil {
		t.Fatalf("NarrowOptions failed: %v", err)
	}
	if len(narrowed.Options) != 1 || narrowed.Options[0] != "ro" {
		t.Fatalf("narrowed options = %v, want [ro]", narrowed.Options)
	}
	if _, err := a.NarrowOptions(caller, "/srv/data", []string{"ro", "nodev"}); !errors.Is(err, impl.ErrOptionExpand) {
		t.Fatalf("expanding narrowing error = %v, want ErrOptionExpand", err)
	}
	if _, err := a.NarrowOptions(caller, "/srv/data", []string{"bogus"}); !errors.Is(err, impl.ErrOptionUnknown) {
		t.Fatalf("unknown narrowing option error = %v, want ErrOptionUnknown", err)
	}
	empty, err := a.NarrowOptions(caller, "/srv/data", nil)
	if err != nil {
		t.Fatalf("empty narrowing failed: %v", err)
	}
	if len(empty.Options) != 0 {
		t.Fatalf("empty narrowing options = %v, want none", empty.Options)
	}
}

func TestNarrowOptionsRequiresOwnerOrPrivilege(t *testing.T) {
	a := newMountArbiter()
	mustMount(t, a, defaultMountRequest())
	if _, err := a.NarrowOptions(impl.Identity{Name: "bob"}, "/srv/data", []string{"ro"}); !errors.Is(err, impl.ErrNotOwner) {
		t.Fatalf("foreign narrowing error = %v, want ErrNotOwner", err)
	}
	narrowed, err := a.NarrowOptions(impl.Identity{Name: "root", Privileged: true}, "/srv/data", []string{"ro"})
	if err != nil {
		t.Fatalf("privileged narrowing failed: %v", err)
	}
	if len(narrowed.Options) != 1 {
		t.Fatalf("privileged narrowing options = %v, want one option", narrowed.Options)
	}
}

func TestUnmountRecordsTombstone(t *testing.T) {
	a := newMountArbiter()
	mount := mustMount(t, a, defaultMountRequest())
	mustUnmount(t, a, "/srv/data")
	if _, ok := a.Lookup("/srv/data"); ok {
		t.Fatal("unmounted mountpoint still has an active mount")
	}
	if err := a.Unmount("/srv/data"); !errors.Is(err, impl.ErrMountNotFound) {
		t.Fatalf("second unmount error = %v, want ErrMountNotFound", err)
	}
	stats := a.Stats()
	if stats.Mounts != 0 || stats.Tombstones != 1 {
		t.Fatalf("stats after unmount = %+v, want one tombstone and no mounts", stats)
	}
	again := mustMount(t, a, defaultMountRequest())
	if again.Generation != mount.Generation+1 {
		t.Fatalf("generation after unmount = %d, want %d", again.Generation, mount.Generation+1)
	}
}

func TestRemountStalesPreviousHandle(t *testing.T) {
	a := newMountArbiter()
	mustMount(t, a, defaultMountRequest())
	handle, err := a.OpenHandle("/srv/data")
	if err != nil {
		t.Fatalf("OpenHandle failed: %v", err)
	}
	mustUnmount(t, a, "/srv/data")
	mustMount(t, a, defaultMountRequest())
	if _, err := a.ReadHandle(handle); !errors.Is(err, impl.ErrStaleHandle) {
		t.Fatalf("old handle read error = %v, want ErrStaleHandle", err)
	}
	fresh, err := a.OpenHandle("/srv/data")
	if err != nil {
		t.Fatalf("fresh OpenHandle failed: %v", err)
	}
	if fresh.Generation == handle.Generation {
		t.Fatalf("fresh handle generation = %d, want a new generation", fresh.Generation)
	}
	mount, err := a.ReadHandle(fresh)
	if err != nil || mount.Generation != fresh.Generation {
		t.Fatalf("fresh handle read = %+v/%v, want generation %d", mount, err, fresh.Generation)
	}
}

func TestReadHandleAfterUnmount(t *testing.T) {
	a := newMountArbiter()
	mustMount(t, a, defaultMountRequest())
	handle, err := a.OpenHandle("/srv/data")
	if err != nil {
		t.Fatalf("OpenHandle failed: %v", err)
	}
	mustUnmount(t, a, "/srv/data")
	if _, err := a.ReadHandle(handle); !errors.Is(err, impl.ErrStaleHandle) {
		t.Fatalf("read after unmount error = %v, want ErrStaleHandle", err)
	}
	if _, err := a.ReadHandle(impl.MountHandle{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty handle error = %v, want ErrInvalidRequest", err)
	}
}

func TestRenameMountpointMovesActiveMount(t *testing.T) {
	a := newMountArbiter()
	first := mustMount(t, a, defaultMountRequest())
	handle, err := a.OpenHandle("/srv/data")
	if err != nil {
		t.Fatalf("OpenHandle failed: %v", err)
	}
	if err := a.RenameMountpoint("/srv/data", "/srv/data2"); err != nil {
		t.Fatalf("RenameMountpoint failed: %v", err)
	}
	if _, ok := a.Lookup("/srv/data"); ok {
		t.Fatal("old path still reports an active mount")
	}
	moved, ok := a.Lookup("/srv/data2")
	if !ok || moved.Generation != first.Generation {
		t.Fatalf("renamed mount = %+v/%v, want generation %d", moved, ok, first.Generation)
	}
	if _, err := a.ReadHandle(handle); !errors.Is(err, impl.ErrStaleHandle) {
		t.Fatalf("handle after rename error = %v, want ErrStaleHandle", err)
	}
	if stats := a.Stats(); stats.Tombstones != 1 {
		t.Fatalf("tombstones after rename = %d, want 1", stats.Tombstones)
	}
}

func TestMountBudgetFailsClosed(t *testing.T) {
	a := impl.NewFuseMountArbiter(impl.MountConfig{MaxMounts: 2})
	first := defaultMountRequest()
	first.Mountpoint.Path = "/srv/a"
	mustMount(t, a, first)
	second := defaultMountRequest()
	second.Mountpoint.Path = "/srv/b"
	mustMount(t, a, second)
	third := defaultMountRequest()
	third.Mountpoint.Path = "/srv/c"
	if _, err := a.Mount(third); !errors.Is(err, impl.ErrMountBudget) {
		t.Fatalf("over-budget mount error = %v, want ErrMountBudget", err)
	}
	if stats := a.Stats(); stats.Mounts != 2 {
		t.Fatalf("mounts at budget = %d, want 2", stats.Mounts)
	}
	mustUnmount(t, a, "/srv/b")
	if _, err := a.Mount(third); err != nil {
		t.Fatalf("mount after freeing budget failed: %v", err)
	}
}

func TestConcurrentMountOnSamePoint(t *testing.T) {
	a := newMountArbiter()
	const workers = 24
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := a.Mount(defaultMountRequest())
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	success := 0
	busy := 0
	for err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrMountpointBusy):
			busy++
		default:
			t.Fatalf("concurrent mount error = %v, want nil or ErrMountpointBusy", err)
		}
	}
	if success != 1 || busy != workers-1 {
		t.Fatalf("concurrent mount results = %d success/%d busy, want 1/%d", success, busy, workers-1)
	}
	if stats := a.Stats(); stats.Mounts != 1 {
		t.Fatalf("mounts after concurrent mount = %d, want 1", stats.Mounts)
	}
}

func TestSnapshotRestorePreservesMounts(t *testing.T) {
	a := newMountArbiter()
	mustMount(t, a, defaultMountRequest())
	other := defaultMountRequest()
	other.Mountpoint.Path = "/srv/other"
	mustMount(t, a, other)
	mustUnmount(t, a, "/srv/other")
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewFuseMountArbiter(a.Config())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if _, ok := restored.Lookup("/srv/data"); !ok {
		t.Fatal("restored arbiter lost the active mount")
	}
	if restored.Stats() != a.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), a.Stats())
	}
	again := mustMount(t, restored, other)
	if again.Generation != 2 {
		t.Fatalf("remount generation after restore = %d, want 2", again.Generation)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	a := newMountArbiter()
	mustMount(t, a, defaultMountRequest())
	if err := a.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := a.Lookup("/srv/data"); !ok {
		t.Fatal("bad restore removed the active mount")
	}
}
