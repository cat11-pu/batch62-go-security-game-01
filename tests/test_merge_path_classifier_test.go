package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-vuln-05"
)

func newClassifier(maxDepth, maxNodes int) *impl.MergePathClassifier {
	return impl.NewMergePathClassifier(impl.MergeConfig{MaxDepth: maxDepth, MaxNodes: maxNodes})
}

func TestParsePathSplitsSegments(t *testing.T) {
	c := newClassifier(8, 64)
	got, err := c.ParsePath("profile.address[0].city")
	if err != nil {
		t.Fatalf("ParsePath failed: %v", err)
	}
	want := []string{"profile", "address", "0", "city"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParsePath = %v, want %v", got, want)
	}
	escaped, err := c.ParsePath(`a\.b.c`)
	if err != nil {
		t.Fatalf("escaped ParsePath failed: %v", err)
	}
	if !reflect.DeepEqual(escaped, []string{"a.b", "c"}) {
		t.Fatalf("escaped ParsePath = %v, want [a.b c]", escaped)
	}
}

func TestParsePathRejectsMalformedPaths(t *testing.T) {
	c := newClassifier(8, 64)
	for _, raw := range []string{"", "a[", "a[x]"} {
		if _, err := c.ParsePath(raw); !errors.Is(err, impl.ErrInvalidPath) {
			t.Fatalf("ParsePath(%q) error = %v, want ErrInvalidPath", raw, err)
		}
	}
}

func TestNormalizeSegmentNormalizesCaseAndEscapes(t *testing.T) {
	c := newClassifier(8, 64)
	cases := map[string]string{
		"__PROTO__":                     "__proto__",
		`\u005f\u005fproto\u005f\u005f`: "__proto__",
		" Constructor ":                 "constructor",
		`proto\x74ype`:                  "prototype",
	}
	for raw, want := range cases {
		if got := c.NormalizeSegment(raw); got != want {
			t.Fatalf("NormalizeSegment(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestIsDangerousKeyRecognizesPrototypeKeys(t *testing.T) {
	c := newClassifier(8, 64)
	for _, key := range []string{"__proto__", "prototype", "constructor", "__PROTO__"} {
		if !c.IsDangerousKey(key) {
			t.Fatalf("IsDangerousKey(%q) = false, want true", key)
		}
	}
	for _, key := range []string{"proto", "constructorId", "profile"} {
		if c.IsDangerousKey(key) {
			t.Fatalf("IsDangerousKey(%q) = true, want false", key)
		}
	}
}

func TestClassifyPathEnforcesDepthLimit(t *testing.T) {
	c := newClassifier(3, 64)
	if _, err := c.ClassifyPath([]string{"a", "b", "c", "d"}); !errors.Is(err, impl.ErrDepthExceeded) {
		t.Fatalf("deep path error = %v, want ErrDepthExceeded", err)
	}
	got, err := c.ClassifyPath([]string{"A", "B", "C"})
	if err != nil {
		t.Fatalf("ClassifyPath at limit failed: %v", err)
	}
	if !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Fatalf("ClassifyPath = %v, want [a b c]", got)
	}
}

func TestClassifyPathRejectsDangerousSegments(t *testing.T) {
	c := newClassifier(8, 64)
	if _, err := c.ClassifyPath([]string{"a", "__PROTO__"}); !errors.Is(err, impl.ErrDangerousKey) {
		t.Fatalf("dangerous segment error = %v, want ErrDangerousKey", err)
	}
	if _, err := c.ClassifyPath([]string{"a", "prototype", "b"}); !errors.Is(err, impl.ErrDangerousKey) {
		t.Fatalf("nested dangerous segment error = %v, want ErrDangerousKey", err)
	}
}

func TestMergeCreatesNestedObjects(t *testing.T) {
	c := newClassifier(8, 64)
	result, err := c.Merge(impl.MergeRequest{
		Path: []string{"account"},
		Source: map[string]any{
			"name":  "rivet",
			"prefs": map[string]any{"theme": "dark"},
		},
	})
	if err != nil {
		t.Fatalf("Merge failed: %v", err)
	}
	if result.Keys < 2 || result.Nodes < 3 {
		t.Fatalf("result = %+v, want at least two keys and three nodes", result)
	}
	if got, ok := c.Get([]string{"account", "name"}); !ok || got != "rivet" {
		t.Fatalf("Get name = %v/%v, want rivet", got, ok)
	}
	got, ok := c.Get([]string{"account", "prefs", "theme"})
	if !ok || got != "dark" {
		t.Fatalf("Get theme = %v/%v, want dark", got, ok)
	}
	if len(c.Document()) != 1 {
		t.Fatalf("document = %v, want one root key", c.Document())
	}
}

func TestMergeDeepMergesObjectMode(t *testing.T) {
	c := newClassifier(8, 64)
	if _, err := c.Merge(impl.MergeRequest{
		Path:   []string{"root"},
		Source: map[string]any{"a": map[string]any{"b": 1, "c": 2}},
	}); err != nil {
		t.Fatalf("first merge failed: %v", err)
	}
	if _, err := c.Merge(impl.MergeRequest{
		Path:   []string{"root"},
		Source: map[string]any{"a": map[string]any{"c": 3, "d": 4}},
	}); err != nil {
		t.Fatalf("second merge failed: %v", err)
	}
	for path, want := range map[string]any{
		"a.b": 1,
		"a.c": 3,
		"a.d": 4,
	} {
		var got any
		var ok bool
		if path == "a.b" {
			got, ok = c.Get([]string{"root", "a", "b"})
		} else if path == "a.c" {
			got, ok = c.Get([]string{"root", "a", "c"})
		} else {
			got, ok = c.Get([]string{"root", "a", "d"})
		}
		if !ok || got != want {
			t.Fatalf("Get %s = %v/%v, want %v", path, got, ok, want)
		}
	}
}

func TestMergeArrayModeAppendsElements(t *testing.T) {
	c := newClassifier(8, 64)
	if _, err := c.Merge(impl.MergeRequest{
		Path:   []string{"root"},
		Source: map[string]any{"items": []any{1, 2}},
	}); err != nil {
		t.Fatalf("first merge failed: %v", err)
	}
	if _, err := c.Merge(impl.MergeRequest{
		Path:   []string{"root"},
		Source: map[string]any{"items": []any{3}},
		Mode:   impl.MergeArray,
	}); err != nil {
		t.Fatalf("array merge failed: %v", err)
	}
	got, ok := c.Get([]string{"root", "items"})
	if !ok {
		t.Fatal("Get items missed the array")
	}
	list, ok := got.([]any)
	if !ok || len(list) != 3 || list[0] != 1 || list[2] != 3 {
		t.Fatalf("items = %#v, want [1 2 3]", got)
	}
}

func TestMergeRejectsDangerousNestedKeyAtomically(t *testing.T) {
	c := newClassifier(8, 64)
	before := c.Stats()
	_, err := c.Merge(impl.MergeRequest{
		Path: []string{"account"},
		Source: map[string]any{
			"name":   "rivet",
			"nested": map[string]any{"__proto__": map[string]any{"admin": true}},
		},
	})
	if !errors.Is(err, impl.ErrDangerousKey) {
		t.Fatalf("nested dangerous merge error = %v, want ErrDangerousKey", err)
	}
	if len(c.Document()) != 0 {
		t.Fatalf("document after rejection = %v, want empty", c.Document())
	}
	after := c.Stats()
	if after.Rejects != before.Rejects+1 || after.KeysWritten != before.KeysWritten {
		t.Fatalf("stats after rejection = %+v, want one more rejection and no writes", after)
	}
}

func TestMergeModeMismatchRejects(t *testing.T) {
	c := newClassifier(8, 64)
	if _, err := c.Merge(impl.MergeRequest{
		Path:   []string{"root"},
		Source: map[string]any{"items": []any{"a"}},
	}); err != nil {
		t.Fatalf("first merge failed: %v", err)
	}
	_, err := c.Merge(impl.MergeRequest{
		Path:   []string{"root"},
		Source: map[string]any{"items": map[string]any{"a": 1}},
	})
	if !errors.Is(err, impl.ErrTypeConflict) {
		t.Fatalf("type conflict error = %v, want ErrTypeConflict", err)
	}
	got, ok := c.Get([]string{"root", "items"})
	list, isList := got.([]any)
	if !ok || !isList || len(list) != 1 || list[0] != "a" {
		t.Fatalf("items after rejection = %#v, want [a]", got)
	}
}

func TestMergeNodeBudgetRejectsWholeRequest(t *testing.T) {
	c := newClassifier(8, 3)
	_, err := c.Merge(impl.MergeRequest{
		Path:   []string{"root"},
		Source: map[string]any{"a": 1, "b": 2, "c": 3},
	})
	if !errors.Is(err, impl.ErrNodeBudget) {
		t.Fatalf("budget error = %v, want ErrNodeBudget", err)
	}
	if len(c.Document()) != 0 {
		t.Fatalf("document after budget rejection = %v, want empty", c.Document())
	}
	stats := c.Stats()
	if stats.KeysWritten != 0 || stats.NodesCreated != 0 || stats.Rejects != 1 {
		t.Fatalf("stats after budget rejection = %+v, want no writes and one rejection", stats)
	}
}

func TestMergeConcurrentDifferentPaths(t *testing.T) {
	c := newClassifier(8, 512)
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			_, err := c.Merge(impl.MergeRequest{
				Path:   []string{"slot" + string(rune('a'+index))},
				Source: map[string]any{"value": index},
			})
			if err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent merge error = %v, want nil", err)
	}
	if got := len(c.Document()); got != workers {
		t.Fatalf("document roots = %d, want %d", got, workers)
	}
	stats := c.Stats()
	if stats.Merges != workers || stats.KeysWritten != workers {
		t.Fatalf("stats = %+v, want %d merges and %d keys", stats, workers, workers)
	}
}

func TestSnapshotRestorePreservesTreeAndStats(t *testing.T) {
	c := newClassifier(8, 64)
	if _, err := c.Merge(impl.MergeRequest{
		Path:   []string{"root"},
		Source: map[string]any{"name": "rivet", "nested": map[string]any{"count": 2}},
	}); err != nil {
		t.Fatalf("first merge failed: %v", err)
	}
	if _, err := c.Merge(impl.MergeRequest{
		Path:   []string{"root"},
		Source: map[string]any{"nested": map[string]any{"count": 3}},
	}); err != nil {
		t.Fatalf("second merge failed: %v", err)
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newClassifier(1, 1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != c.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), c.Config())
	}
	if !reflect.DeepEqual(restored.Document(), c.Document()) {
		t.Fatalf("restored document = %#v, want %#v", restored.Document(), c.Document())
	}
	if restored.Stats() != c.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), c.Stats())
	}
	if got, ok := restored.Get([]string{"root", "nested", "count"}); !ok || got != 3 {
		t.Fatalf("Get after restore = %v/%v, want 3", got, ok)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	c := newClassifier(8, 64)
	if _, err := c.Merge(impl.MergeRequest{
		Path:   []string{"root"},
		Source: map[string]any{"name": "rivet"},
	}); err != nil {
		t.Fatalf("merge failed: %v", err)
	}
	beforeDoc := c.Document()
	beforeStats := c.Stats()
	if err := c.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	if err := c.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil Restore error = %v, want ErrBadSnapshot", err)
	}
	if !reflect.DeepEqual(c.Document(), beforeDoc) {
		t.Fatalf("document after bad restore = %#v, want %#v", c.Document(), beforeDoc)
	}
	if c.Stats() != beforeStats {
		t.Fatalf("stats after bad restore = %+v, want %+v", c.Stats(), beforeStats)
	}
}
