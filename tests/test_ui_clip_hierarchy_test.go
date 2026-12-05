package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch62-go-game-render-05"
)

func fullRect(w, h float64) impl.Rect {
	return impl.Rect{X: 0, Y: 0, W: w, H: h}
}

func newHierarchy(t *testing.T, grid float64) *impl.UiClipHierarchy {
	t.Helper()
	h, err := impl.NewUiClipHierarchy(grid)
	if err != nil {
		t.Fatalf("NewUiClipHierarchy(%v) failed: %v", grid, err)
	}
	return h
}

func mustAddNode(t *testing.T, h *impl.UiClipHierarchy, id, parent string, layer int, bounds, clip impl.Rect) {
	t.Helper()
	if err := h.AddNode(id, parent, layer, bounds, clip); err != nil {
		t.Fatalf("AddNode(%q) failed: %v", id, err)
	}
}

func mustBuild(t *testing.T, h *impl.UiClipHierarchy) []impl.DrawItem {
	t.Helper()
	items, err := h.Build()
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	return items
}

func findItem(t *testing.T, items []impl.DrawItem, node string) impl.DrawItem {
	t.Helper()
	for _, item := range items {
		if item.Node == node {
			return item
		}
	}
	t.Fatalf("draw items %+v miss node %q", items, node)
	return impl.DrawItem{}
}

func TestGridValidation(t *testing.T) {
	if _, err := impl.NewUiClipHierarchy(0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero grid error = %v, want ErrInvalidRequest", err)
	}
	if _, err := impl.NewUiClipHierarchy(-1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative grid error = %v, want ErrInvalidRequest", err)
	}
	h := newHierarchy(t, 2)
	if got := h.Grid(); got != 2 {
		t.Fatalf("Grid = %v, want 2", got)
	}
}

func TestAddNodeValidatesIdentityAndParent(t *testing.T) {
	h := newHierarchy(t, 1)
	if err := h.AddNode(" ", "", 0, fullRect(10, 10), fullRect(10, 10)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank node error = %v, want ErrInvalidRequest", err)
	}
	if err := h.AddNode("root", "", 0, impl.Rect{X: 0, Y: 0, W: -1, H: 10}, fullRect(10, 10)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative bounds width error = %v, want ErrInvalidRequest", err)
	}
	if err := h.AddNode("root", "", 0, fullRect(10, 10), impl.Rect{X: 0, Y: 0, W: 10, H: -1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative clip height error = %v, want ErrInvalidRequest", err)
	}
	mustAddNode(t, h, "root", "", 0, fullRect(100, 100), fullRect(50, 50))
	if err := h.AddNode("root", "", 0, fullRect(10, 10), fullRect(10, 10)); !errors.Is(err, impl.ErrNodeExists) {
		t.Fatalf("duplicate node error = %v, want ErrNodeExists", err)
	}
	if err := h.AddNode("child", "missing", 0, fullRect(10, 10), fullRect(10, 10)); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("unknown parent error = %v, want ErrNodeNotFound", err)
	}
	mustAddNode(t, h, "child", "root", 0, fullRect(10, 10), fullRect(10, 10))
	if got := h.Stats().Nodes; got != 2 {
		t.Fatalf("node count = %d, want 2", got)
	}
}

func TestEffectiveClipIntersectsParentChain(t *testing.T) {
	h := newHierarchy(t, 1)
	mustAddNode(t, h, "root", "", 0, fullRect(100, 100), impl.Rect{X: 0, Y: 0, W: 50, H: 50})
	mustAddNode(t, h, "child", "root", 0, fullRect(100, 100), impl.Rect{X: 10, Y: 10, W: 40, H: 40})
	root, ok, err := h.EffectiveClip("root")
	if err != nil || !ok {
		t.Fatalf("root EffectiveClip = %v/%v, want a clip", ok, err)
	}
	if !reflect.DeepEqual(root, impl.Rect{X: 0, Y: 0, W: 50, H: 50}) {
		t.Fatalf("root clip = %+v, want 0/0/50/50", root)
	}
	child, ok, err := h.EffectiveClip("child")
	if err != nil || !ok {
		t.Fatalf("child EffectiveClip = %v/%v, want a clip", ok, err)
	}
	if !reflect.DeepEqual(child, impl.Rect{X: 10, Y: 10, W: 40, H: 40}) {
		t.Fatalf("child clip = %+v, want 10/10/40/40", child)
	}
}

func TestEffectiveClipSnapsInward(t *testing.T) {
	h := newHierarchy(t, 2)
	mustAddNode(t, h, "root", "", 0, fullRect(100, 100), impl.Rect{X: 1, Y: 1, W: 7, H: 7})
	clip, ok, err := h.EffectiveClip("root")
	if err != nil || !ok {
		t.Fatalf("EffectiveClip = %v/%v, want a clip", ok, err)
	}
	if !reflect.DeepEqual(clip, impl.Rect{X: 2, Y: 2, W: 6, H: 6}) {
		t.Fatalf("snapped clip = %+v, want 2/2/6/6", clip)
	}
}

func TestBuildEmitsNodeRectangles(t *testing.T) {
	h := newHierarchy(t, 1)
	mustAddNode(t, h, "root", "", 0, fullRect(20, 20), fullRect(20, 20))
	mustAddNode(t, h, "child", "root", 0, impl.Rect{X: 5, Y: 5, W: 10, H: 10}, fullRect(20, 20))
	items := mustBuild(t, h)
	if len(items) != 2 {
		t.Fatalf("draw items = %+v, want two items", items)
	}
	root := findItem(t, items, "root")
	if !reflect.DeepEqual(root.Rect, impl.Rect{X: 0, Y: 0, W: 20, H: 20}) {
		t.Fatalf("root rect = %+v, want 0/0/20/20", root.Rect)
	}
	child := findItem(t, items, "child")
	if !reflect.DeepEqual(child.Rect, impl.Rect{X: 5, Y: 5, W: 10, H: 10}) {
		t.Fatalf("child rect = %+v, want 5/5/10/10", child.Rect)
	}
	if got := h.DrawItems(); !reflect.DeepEqual(got, items) {
		t.Fatalf("DrawItems = %+v, want %+v", got, items)
	}
}

func TestItemsSortedByLayerThenRegistration(t *testing.T) {
	h := newHierarchy(t, 1)
	mustAddNode(t, h, "root", "", 5, fullRect(20, 20), fullRect(20, 20))
	mustAddNode(t, h, "a", "root", 1, fullRect(10, 10), fullRect(10, 10))
	mustAddNode(t, h, "b", "root", 1, fullRect(10, 10), fullRect(10, 10))
	mustAddNode(t, h, "c", "root", 3, fullRect(10, 10), fullRect(10, 10))
	items := mustBuild(t, h)
	order := make([]string, len(items))
	for i, item := range items {
		order[i] = item.Node
	}
	want := []string{"a", "b", "c", "root"}
	if !reflect.DeepEqual(order, want) {
		t.Fatalf("draw order = %v, want %v", order, want)
	}
}

func TestItemLimitKeepsStablePrefix(t *testing.T) {
	h := newHierarchy(t, 1)
	mustAddNode(t, h, "root", "", 4, fullRect(20, 20), fullRect(20, 20))
	mustAddNode(t, h, "a", "root", 1, fullRect(10, 10), fullRect(10, 10))
	mustAddNode(t, h, "b", "root", 2, fullRect(10, 10), fullRect(10, 10))
	mustAddNode(t, h, "c", "root", 3, fullRect(10, 10), fullRect(10, 10))
	if err := h.SetItemLimit(2); err != nil {
		t.Fatalf("SetItemLimit failed: %v", err)
	}
	items := mustBuild(t, h)
	if len(items) != 2 || items[0].Node != "a" || items[1].Node != "b" {
		t.Fatalf("limited items = %+v, want a and b", items)
	}
	stats := h.Stats()
	if stats.Emitted != 2 || stats.Dropped != 2 {
		t.Fatalf("stats = %+v, want two emitted and two dropped", stats)
	}
}

func TestZeroItemLimitMeansUnlimited(t *testing.T) {
	h := newHierarchy(t, 1)
	mustAddNode(t, h, "root", "", 0, fullRect(20, 20), fullRect(20, 20))
	mustAddNode(t, h, "a", "root", 1, fullRect(10, 10), fullRect(10, 10))
	mustAddNode(t, h, "b", "root", 2, fullRect(10, 10), fullRect(10, 10))
	if err := h.SetItemLimit(0); err != nil {
		t.Fatalf("SetItemLimit failed: %v", err)
	}
	items := mustBuild(t, h)
	if len(items) != 3 {
		t.Fatalf("draw items = %+v, want three items", items)
	}
	if got := h.Stats().Dropped; got != 0 {
		t.Fatalf("dropped items = %d, want 0", got)
	}
}

func TestRemoveNodeRemovesSubtree(t *testing.T) {
	h := newHierarchy(t, 1)
	mustAddNode(t, h, "root", "", 0, fullRect(20, 20), fullRect(20, 20))
	mustAddNode(t, h, "mid", "root", 0, fullRect(20, 20), fullRect(20, 20))
	mustAddNode(t, h, "leaf", "mid", 0, fullRect(10, 10), fullRect(10, 10))
	if err := h.RemoveNode("mid"); err != nil {
		t.Fatalf("RemoveNode failed: %v", err)
	}
	items := mustBuild(t, h)
	if len(items) != 1 || items[0].Node != "root" {
		t.Fatalf("draw items = %+v, want only root", items)
	}
	if _, _, err := h.EffectiveClip("leaf"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("removed leaf error = %v, want ErrNodeNotFound", err)
	}
	if got := h.Stats().Nodes; got != 1 {
		t.Fatalf("node count = %d, want 1", got)
	}
}

func TestBuildIsDeterministic(t *testing.T) {
	h := newHierarchy(t, 1)
	mustAddNode(t, h, "root", "", 2, fullRect(20, 20), fullRect(20, 20))
	mustAddNode(t, h, "a", "root", 1, fullRect(10, 10), fullRect(10, 10))
	mustAddNode(t, h, "b", "root", 1, fullRect(15, 15), fullRect(15, 15))
	first := mustBuild(t, h)
	firstStats := h.Stats()
	second := mustBuild(t, h)
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("second Build = %+v, want %+v", second, first)
	}
	if h.Stats() != firstStats {
		t.Fatalf("stats changed between builds: %+v vs %+v", h.Stats(), firstStats)
	}
}

func TestStatsReportNodesAndDrops(t *testing.T) {
	h := newHierarchy(t, 1)
	mustAddNode(t, h, "root", "", 0, fullRect(20, 20), fullRect(20, 20))
	mustAddNode(t, h, "a", "root", 1, fullRect(10, 10), fullRect(10, 10))
	mustAddNode(t, h, "b", "root", 2, fullRect(10, 10), fullRect(10, 10))
	if err := h.SetItemLimit(1); err != nil {
		t.Fatalf("SetItemLimit failed: %v", err)
	}
	mustBuild(t, h)
	got := h.Stats()
	if got.Nodes != 3 || got.Emitted != 1 || got.Dropped != 2 || got.Culled != 0 {
		t.Fatalf("stats = %+v, want three nodes, one emitted and two dropped", got)
	}
}

func TestUnknownNodeAndLimitErrors(t *testing.T) {
	h := newHierarchy(t, 1)
	if _, _, err := h.EffectiveClip("ghost"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("unknown clip error = %v, want ErrNodeNotFound", err)
	}
	if err := h.RemoveNode("ghost"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("unknown remove error = %v, want ErrNodeNotFound", err)
	}
	if err := h.SetItemLimit(-1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative limit error = %v, want ErrInvalidRequest", err)
	}
}

func TestSnapshotRestorePreservesTreeAndLimit(t *testing.T) {
	h := newHierarchy(t, 1)
	mustAddNode(t, h, "root", "", 1, fullRect(20, 20), fullRect(20, 20))
	mustAddNode(t, h, "a", "root", 2, fullRect(10, 10), fullRect(10, 10))
	mustAddNode(t, h, "b", "root", 3, fullRect(10, 10), fullRect(10, 10))
	if err := h.SetItemLimit(2); err != nil {
		t.Fatalf("SetItemLimit failed: %v", err)
	}
	items := mustBuild(t, h)
	data, err := h.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newHierarchy(t, 1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	again := mustBuild(t, restored)
	if !reflect.DeepEqual(again, items) {
		t.Fatalf("restored items = %+v, want %+v", again, items)
	}
	if got := restored.Stats(); got != h.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", got, h.Stats())
	}
	mustAddNode(t, restored, "c", "root", 4, fullRect(10, 10), fullRect(10, 10))
	third := mustBuild(t, restored)
	if len(third) != 2 {
		t.Fatalf("items after adding a node = %+v, want two limited items", third)
	}
	if got := restored.Stats().Nodes; got != 4 {
		t.Fatalf("node count after restore and add = %d, want 4", got)
	}
}

func TestRestoreRejectsMalformedOrMismatchedSnapshot(t *testing.T) {
	h := newHierarchy(t, 1)
	mustAddNode(t, h, "root", "", 0, fullRect(10, 10), fullRect(10, 10))
	mustBuild(t, h)
	data, err := h.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	other := newHierarchy(t, 2)
	if err := other.Restore(data); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("grid mismatch restore error = %v, want ErrBadSnapshot", err)
	}
	if err := h.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := h.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if got := h.Stats().Nodes; got != 1 {
		t.Fatalf("node count after bad restore = %d, want 1", got)
	}
}

func TestConcurrentBuildsAreConsistent(t *testing.T) {
	h := newHierarchy(t, 1)
	mustAddNode(t, h, "root", "", 0, fullRect(20, 20), fullRect(20, 20))
	mustAddNode(t, h, "a", "root", 1, fullRect(10, 10), fullRect(10, 10))
	mustAddNode(t, h, "b", "root", 2, fullRect(12, 12), fullRect(12, 12))
	baseline := mustBuild(t, h)

	const workers = 8
	results := make([][]impl.DrawItem, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			results[slot], errs[slot] = h.Build()
		}(i)
	}
	wg.Wait()
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("concurrent Build %d failed: %v", i, errs[i])
		}
		if !reflect.DeepEqual(results[i], baseline) {
			t.Fatalf("concurrent Build %d = %+v, want %+v", i, results[i], baseline)
		}
	}
}
