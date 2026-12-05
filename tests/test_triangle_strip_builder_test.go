package task

import (
	"errors"
	"testing"

	impl "gsb/batch62-go-game-render-10"
)

func newStripBuilder(maxVerts, maxTris int) *impl.TriangleStripBuilder {
	return impl.NewTriangleStripBuilder(impl.StripConfig{
		MaxStripVertices: maxVerts,
		MaxTriangles:     maxTris,
	})
}

func addStripTriangle(t *testing.T, b *impl.TriangleStripBuilder, tri impl.Triangle) {
	t.Helper()
	if err := b.AddTriangle(tri.A, tri.B, tri.C); err != nil {
		t.Fatalf("AddTriangle(%+v) failed: %v", tri, err)
	}
}

func mustStripBuild(t *testing.T, b *impl.TriangleStripBuilder) impl.StripSet {
	t.Helper()
	set, err := b.Build()
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	return set
}

func intsEqual(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func countRestarts(indices []int) int {
	count := 0
	for _, index := range indices {
		if index == impl.RestartIndex {
			count++
		}
	}
	return count
}

func TestAddTriangleRejectsInvalidVertices(t *testing.T) {
	b := newStripBuilder(8, 0)
	cases := [][3]int{{-1, 0, 1}, {0, 0, 1}, {0, 1, 0}, {1, 0, 1}}
	for _, tc := range cases {
		if err := b.AddTriangle(tc[0], tc[1], tc[2]); !errors.Is(err, impl.ErrInvalidTriangle) {
			t.Fatalf("AddTriangle(%v) error = %v, want ErrInvalidTriangle", tc, err)
		}
	}
	if err := b.AddTriangle(0, 1, 2); err != nil {
		t.Fatalf("valid triangle error = %v, want nil", err)
	}
	if got := b.TriangleCount(); got != 1 {
		t.Fatalf("triangle count = %d, want 1", got)
	}
}

func TestAddTriangleBudget(t *testing.T) {
	b := newStripBuilder(8, 2)
	addStripTriangle(t, b, impl.Triangle{A: 0, B: 1, C: 2})
	addStripTriangle(t, b, impl.Triangle{A: 2, B: 1, C: 3})
	if err := b.AddTriangle(3, 1, 4); !errors.Is(err, impl.ErrTriangleBudget) {
		t.Fatalf("third triangle error = %v, want ErrTriangleBudget", err)
	}
	if got := b.TriangleCount(); got != 2 {
		t.Fatalf("triangle count = %d, want 2", got)
	}
}

func TestBuildRequiresVertexLimit(t *testing.T) {
	b := newStripBuilder(2, 0)
	addStripTriangle(t, b, impl.Triangle{A: 0, B: 1, C: 2})
	if _, err := b.Build(); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("small vertex limit error = %v, want ErrInvalidRequest", err)
	}
}

func TestEmptyBuild(t *testing.T) {
	b := newStripBuilder(8, 0)
	set := mustStripBuild(t, b)
	if len(set.Indices) != 0 || len(set.Strips) != 0 || set.Restarts != 0 {
		t.Fatalf("empty build = %+v, want empty indices and strips", set)
	}
	stats := b.Stats()
	if stats.Triangles != 0 || stats.Strips != 0 || stats.Indices != 0 {
		t.Fatalf("stats = %+v, want all zero", stats)
	}
}

func TestTwoTrianglesOppositeWinding(t *testing.T) {
	b := newStripBuilder(8, 0)
	addStripTriangle(t, b, impl.Triangle{A: 0, B: 1, C: 2})
	addStripTriangle(t, b, impl.Triangle{A: 2, B: 1, C: 3})
	set := mustStripBuild(t, b)
	want := []int{0, 1, 2, 3}
	if !intsEqual(set.Indices, want) {
		t.Fatalf("indices = %v, want %v", set.Indices, want)
	}
	if len(set.Strips) != 1 || set.Strips[0] != (impl.Strip{Start: 0, Length: 4}) {
		t.Fatalf("strips = %+v, want one strip of four indices", set.Strips)
	}
	if set.Restarts != 0 {
		t.Fatalf("restarts = %d, want 0", set.Restarts)
	}
}

func TestChainOppositeWinding(t *testing.T) {
	b := newStripBuilder(8, 0)
	addStripTriangle(t, b, impl.Triangle{A: 0, B: 1, C: 2})
	addStripTriangle(t, b, impl.Triangle{A: 2, B: 1, C: 3})
	addStripTriangle(t, b, impl.Triangle{A: 3, B: 1, C: 4})
	set := mustStripBuild(t, b)
	want := []int{0, 1, 2, 3, 4}
	if !intsEqual(set.Indices, want) {
		t.Fatalf("indices = %v, want %v", set.Indices, want)
	}
	if len(set.Strips) != 1 || set.Strips[0].Length != 5 {
		t.Fatalf("strips = %+v, want one strip of five indices", set.Strips)
	}
}

func TestClosedEdgeOppositeWinding(t *testing.T) {
	b := newStripBuilder(8, 0)
	addStripTriangle(t, b, impl.Triangle{A: 0, B: 1, C: 2})
	addStripTriangle(t, b, impl.Triangle{A: 0, B: 2, C: 3})
	set := mustStripBuild(t, b)
	want := []int{0, 1, 2, 3}
	if !intsEqual(set.Indices, want) {
		t.Fatalf("indices = %v, want %v", set.Indices, want)
	}
}

func TestDisconnectedStripsRestart(t *testing.T) {
	b := newStripBuilder(8, 0)
	for _, tri := range []impl.Triangle{
		{A: 0, B: 1, C: 2}, {A: 2, B: 1, C: 3},
		{A: 10, B: 11, C: 12}, {A: 12, B: 11, C: 13},
	} {
		addStripTriangle(t, b, tri)
	}
	set := mustStripBuild(t, b)
	want := []int{0, 1, 2, 3, impl.RestartIndex, 10, 11, 12, 13}
	if !intsEqual(set.Indices, want) {
		t.Fatalf("indices = %v, want %v", set.Indices, want)
	}
	if len(set.Strips) != 2 || set.Strips[0] != (impl.Strip{Start: 0, Length: 4}) || set.Strips[1] != (impl.Strip{Start: 5, Length: 4}) {
		t.Fatalf("strips = %+v, want two strips of four", set.Strips)
	}
	if set.Restarts != 1 {
		t.Fatalf("restarts = %d, want 1", set.Restarts)
	}
}

func TestThreeComponentsRestarts(t *testing.T) {
	b := newStripBuilder(8, 0)
	for _, tri := range []impl.Triangle{
		{A: 0, B: 1, C: 2}, {A: 2, B: 1, C: 3},
		{A: 10, B: 11, C: 12}, {A: 12, B: 11, C: 13},
		{A: 20, B: 21, C: 22}, {A: 22, B: 21, C: 23},
	} {
		addStripTriangle(t, b, tri)
	}
	set := mustStripBuild(t, b)
	if len(set.Strips) != 3 {
		t.Fatalf("strips = %+v, want three", set.Strips)
	}
	if set.Restarts != 2 || countRestarts(set.Indices) != 2 {
		t.Fatalf("restarts = %d/%d, want 2", set.Restarts, countRestarts(set.Indices))
	}
	for i, strip := range set.Strips {
		if strip.Length != 4 {
			t.Fatalf("strip %d = %+v, want four indices", i, strip)
		}
	}
}

func TestCapBoundsStripLength(t *testing.T) {
	b := newStripBuilder(5, 0)
	for _, tri := range []impl.Triangle{
		{A: 0, B: 1, C: 2}, {A: 2, B: 1, C: 3}, {A: 3, B: 1, C: 4},
		{A: 4, B: 1, C: 5}, {A: 5, B: 1, C: 6}, {A: 6, B: 1, C: 7},
	} {
		addStripTriangle(t, b, tri)
	}
	set := mustStripBuild(t, b)
	if len(set.Strips) < 2 {
		t.Fatalf("strips = %+v, want the cap to split the chain", set.Strips)
	}
	for i, strip := range set.Strips {
		if strip.Length > 5 {
			t.Fatalf("strip %d = %+v, want at most five indices per strip", i, strip)
		}
		if strip.Start+strip.Length > len(set.Indices) {
			t.Fatalf("strip %d = %+v, want it inside the index buffer", i, strip)
		}
	}
	if stats := b.Stats(); stats.Indices != len(set.Indices) || stats.Strips != len(set.Strips) {
		t.Fatalf("stats = %+v, want it to match the built set", stats)
	}
}

func TestBuildIsDeterministic(t *testing.T) {
	b := newStripBuilder(8, 0)
	addStripTriangle(t, b, impl.Triangle{A: 0, B: 1, C: 2})
	addStripTriangle(t, b, impl.Triangle{A: 2, B: 1, C: 3})
	first := mustStripBuild(t, b)
	second := mustStripBuild(t, b)
	if !intsEqual(first.Indices, second.Indices) {
		t.Fatalf("indices differ: %v vs %v", first.Indices, second.Indices)
	}
	if len(first.Strips) != len(second.Strips) {
		t.Fatalf("strip counts differ: %d vs %d", len(first.Strips), len(second.Strips))
	}
	for i := range first.Strips {
		if first.Strips[i] != second.Strips[i] {
			t.Fatalf("strip %d differs: %+v vs %+v", i, first.Strips[i], second.Strips[i])
		}
	}
}

func TestStatsCounts(t *testing.T) {
	b := newStripBuilder(8, 0)
	addStripTriangle(t, b, impl.Triangle{A: 0, B: 1, C: 2})
	addStripTriangle(t, b, impl.Triangle{A: 2, B: 1, C: 3})
	mustStripBuild(t, b)
	stats := b.Stats()
	if stats.Triangles != 2 || stats.Strips != 1 || stats.Degenerate != 0 || stats.Restarts != 0 || stats.Indices != 4 {
		t.Fatalf("stats = %+v, want two triangles in one four index strip", stats)
	}
}

func TestResetClearsTriangles(t *testing.T) {
	b := newStripBuilder(8, 0)
	addStripTriangle(t, b, impl.Triangle{A: 0, B: 1, C: 2})
	addStripTriangle(t, b, impl.Triangle{A: 2, B: 1, C: 3})
	mustStripBuild(t, b)
	b.Reset()
	if got := b.TriangleCount(); got != 0 {
		t.Fatalf("triangle count after reset = %d, want 0", got)
	}
	if _, ok := b.Result(); ok {
		t.Fatal("result still present after reset")
	}
	set := mustStripBuild(t, b)
	if len(set.Indices) != 0 || len(set.Strips) != 0 {
		t.Fatalf("build after reset = %+v, want empty", set)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	b := newStripBuilder(8, 0)
	for _, tri := range []impl.Triangle{
		{A: 0, B: 1, C: 2}, {A: 2, B: 1, C: 3},
		{A: 10, B: 11, C: 12}, {A: 12, B: 11, C: 13},
	} {
		addStripTriangle(t, b, tri)
	}
	first := mustStripBuild(t, b)
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newStripBuilder(8, 0)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.TriangleCount(); got != 4 {
		t.Fatalf("restored triangle count = %d, want 4", got)
	}
	second := mustStripBuild(t, restored)
	if !intsEqual(first.Indices, second.Indices) {
		t.Fatalf("restored indices = %v, want %v", second.Indices, first.Indices)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	b := newStripBuilder(8, 0)
	addStripTriangle(t, b, impl.Triangle{A: 0, B: 1, C: 2})
	addStripTriangle(t, b, impl.Triangle{A: 2, B: 1, C: 3})
	if err := b.Restore([]byte("not-a-strip-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if got := b.TriangleCount(); got != 2 {
		t.Fatalf("triangle count after bad restore = %d, want 2", got)
	}
}
