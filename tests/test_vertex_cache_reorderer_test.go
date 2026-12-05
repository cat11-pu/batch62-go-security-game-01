package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch62-go-game-render-01"
)

func tri(a, b, c int) impl.Triangle {
	return impl.Triangle{A: a, B: b, C: c}
}

func newReorderer(slots, budget int) *impl.VertexCacheReorderer {
	return impl.NewVertexCacheReorderer(impl.ReorderConfig{CacheSlots: slots, EmissionBudget: budget})
}

func mustLoad(t *testing.T, r *impl.VertexCacheReorderer, triangles ...impl.Triangle) {
	t.Helper()
	if err := r.Load(triangles); err != nil {
		t.Fatalf("Load failed: %v", err)
	}
}

func TestConfigAndInitialState(t *testing.T) {
	r := newReorderer(3, 2)
	if got := r.Config(); got.CacheSlots != 3 || got.EmissionBudget != 2 {
		t.Fatalf("Config = %+v, want three slots and budget two", got)
	}
	if got := r.Order(); len(got) != 0 {
		t.Fatalf("initial Order = %v, want empty", got)
	}
	if got := r.CacheOccupancy(); len(got) != 0 {
		t.Fatalf("initial CacheOccupancy = %v, want empty", got)
	}
	if got := r.Stats(); got != (impl.ReorderStats{}) {
		t.Fatalf("initial Stats = %+v, want zero", got)
	}
	if _, _, err := r.Next(); !errors.Is(err, impl.ErrNotLoaded) {
		t.Fatalf("Next before Load error = %v, want ErrNotLoaded", err)
	}
	if _, err := r.Reorder(); !errors.Is(err, impl.ErrNotLoaded) {
		t.Fatalf("Reorder before Load error = %v, want ErrNotLoaded", err)
	}
}

func TestLoadValidatesIndexes(t *testing.T) {
	r := newReorderer(2, 4)
	if err := r.Load([]impl.Triangle{tri(0, 1, 2), tri(3, 4, -1)}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative index error = %v, want ErrInvalidRequest", err)
	}
	if err := r.Load(nil); err != nil {
		t.Fatalf("empty table error = %v, want nil", err)
	}
	if got := r.Stats(); got.InputTriangles != 0 {
		t.Fatalf("stats after empty load = %+v, want zero input", got)
	}
	if _, ok, err := r.Next(); err != nil || ok {
		t.Fatalf("Next on empty table = %v/%v, want false and nil", ok, err)
	}
}

func TestLoadResetsPreviousState(t *testing.T) {
	r := newReorderer(4, 4)
	mustLoad(t, r, tri(0, 1, 2), tri(3, 4, 5))
	if _, ok, err := r.Next(); err != nil || !ok {
		t.Fatalf("first Next = %v/%v, want true and nil", ok, err)
	}
	if got := r.Order(); len(got) != 1 {
		t.Fatalf("Order after Next = %v, want one index", got)
	}
	mustLoad(t, r, tri(7, 8, 9))
	if got := r.Order(); len(got) != 0 {
		t.Fatalf("Order after reload = %v, want empty", got)
	}
	if got := r.CacheOccupancy(); len(got) != 0 {
		t.Fatalf("CacheOccupancy after reload = %v, want empty", got)
	}
	if got := r.Stats(); got.InputTriangles != 1 || got.GreedyEmitted != 0 {
		t.Fatalf("stats after reload = %+v, want one input and no emission", got)
	}
}

func TestReorderEmitsEveryValidTriangleOnce(t *testing.T) {
	r := newReorderer(3, 2)
	mustLoad(t, r, tri(0, 1, 2), tri(10, 11, 12), tri(0, 1, 13), tri(14, 15, 16))
	order, err := r.Reorder()
	if err != nil {
		t.Fatalf("Reorder failed: %v", err)
	}
	if len(order) != 4 {
		t.Fatalf("Reorder returned %d indices, want 4", len(order))
	}
	seen := make(map[int]bool, len(order))
	for _, index := range order {
		if index < 0 || index > 3 {
			t.Fatalf("Reorder returned out of range index %d", index)
		}
		if seen[index] {
			t.Fatalf("Reorder returned index %d twice", index)
		}
		seen[index] = true
	}
	if len(seen) != 4 {
		t.Fatalf("Reorder covered %d triangles, want 4", len(seen))
	}
	if got := r.Stats(); got.GreedyEmitted != 2 || got.Flushed != 2 {
		t.Fatalf("stats = %+v, want two greedy and two flushed", got)
	}
}

func TestNextRespectsBudgetAndReportsExhaustion(t *testing.T) {
	r := newReorderer(4, 2)
	mustLoad(t, r, tri(0, 1, 2), tri(3, 4, 5), tri(6, 7, 8))
	for i := 0; i < 2; i++ {
		index, ok, err := r.Next()
		if err != nil {
			t.Fatalf("Next %d failed: %v", i, err)
		}
		if !ok {
			t.Fatalf("Next %d reported exhaustion before the budget", i)
		}
		if index != i {
			t.Fatalf("Next %d returned index %d, want %d", i, index, i)
		}
	}
	index, ok, err := r.Next()
	if err != nil {
		t.Fatalf("Next after budget failed: %v", err)
	}
	if ok {
		t.Fatalf("Next after budget emitted index %d, want no emission", index)
	}
	if got := r.Order(); len(got) != 2 {
		t.Fatalf("Order after budget = %v, want two indices", got)
	}
	if got := r.Stats().GreedyEmitted; got != 2 {
		t.Fatalf("greedy emitted = %d, want 2", got)
	}
}

func TestFlushSealsAndRejectsFurtherEmission(t *testing.T) {
	r := newReorderer(3, 1)
	mustLoad(t, r, tri(0, 1, 2), tri(3, 4, 5))
	if _, ok, err := r.Next(); err != nil || !ok {
		t.Fatalf("Next = %v/%v, want true and nil", ok, err)
	}
	flushed, err := r.Flush()
	if err != nil {
		t.Fatalf("Flush failed: %v", err)
	}
	if !reflect.DeepEqual(flushed, []int{1}) {
		t.Fatalf("Flush = %v, want [1]", flushed)
	}
	if _, _, err := r.Next(); !errors.Is(err, impl.ErrAlreadySealed) {
		t.Fatalf("Next after Flush error = %v, want ErrAlreadySealed", err)
	}
	if _, err := r.Flush(); !errors.Is(err, impl.ErrAlreadySealed) {
		t.Fatalf("second Flush error = %v, want ErrAlreadySealed", err)
	}
	if got := r.Stats(); got.Flushed != 1 {
		t.Fatalf("flushed count = %d, want 1", got.Flushed)
	}
}

func TestCacheKeepsMostRecentVerticesInOrder(t *testing.T) {
	r := newReorderer(3, 0)
	mustLoad(t, r, tri(0, 1, 2), tri(3, 4, 5), tri(6, 7, 8), tri(9, 10, 11))
	order, err := r.Reorder()
	if err != nil {
		t.Fatalf("Reorder failed: %v", err)
	}
	if !reflect.DeepEqual(order, []int{0, 1, 2, 3}) {
		t.Fatalf("Reorder = %v, want [0 1 2 3]", order)
	}
	if got := r.CacheOccupancy(); !reflect.DeepEqual(got, []int{9, 10, 11}) {
		t.Fatalf("CacheOccupancy = %v, want [9 10 11]", got)
	}
}

func TestRepeatedTriangleCountsCacheHits(t *testing.T) {
	r := newReorderer(3, 4)
	mustLoad(t, r, tri(0, 1, 2), tri(0, 1, 2))
	order, err := r.Reorder()
	if err != nil {
		t.Fatalf("Reorder failed: %v", err)
	}
	if !reflect.DeepEqual(order, []int{0, 1}) {
		t.Fatalf("Reorder = %v, want [0 1]", order)
	}
	if got := r.Stats().CacheHits; got != 3 {
		t.Fatalf("cache hits = %d, want 3", got)
	}
}

func TestStatsReportCounts(t *testing.T) {
	r := newReorderer(3, 2)
	mustLoad(t, r, tri(0, 1, 2), tri(10, 11, 12), tri(0, 1, 13), tri(14, 15, 16))
	if _, err := r.Reorder(); err != nil {
		t.Fatalf("Reorder failed: %v", err)
	}
	got := r.Stats()
	if got.InputTriangles != 4 || got.GreedyEmitted != 2 || got.Flushed != 2 || got.Skipped != 0 {
		t.Fatalf("stats = %+v, want four input, two greedy, two flushed and zero skipped", got)
	}
}

func TestNegativeBudgetMeansUnlimited(t *testing.T) {
	r := newReorderer(3, -1)
	mustLoad(t, r, tri(0, 1, 2), tri(3, 4, 5), tri(6, 7, 8))
	order, err := r.Reorder()
	if err != nil {
		t.Fatalf("Reorder failed: %v", err)
	}
	if !reflect.DeepEqual(order, []int{0, 1, 2}) {
		t.Fatalf("Reorder = %v, want [0 1 2]", order)
	}
	got := r.Stats()
	if got.GreedyEmitted != 3 || got.Flushed != 0 {
		t.Fatalf("stats = %+v, want three greedy and zero flushed", got)
	}
	if got := r.CacheOccupancy(); !reflect.DeepEqual(got, []int{6, 7, 8}) {
		t.Fatalf("CacheOccupancy = %v, want [6 7 8]", got)
	}
}

func TestResetClearsState(t *testing.T) {
	r := newReorderer(3, 2)
	mustLoad(t, r, tri(0, 1, 2), tri(3, 4, 5))
	if _, ok, err := r.Next(); err != nil || !ok {
		t.Fatalf("Next = %v/%v, want true and nil", ok, err)
	}
	r.Reset()
	if got := r.Order(); len(got) != 0 {
		t.Fatalf("Order after Reset = %v, want empty", got)
	}
	if got := r.CacheOccupancy(); len(got) != 0 {
		t.Fatalf("CacheOccupancy after Reset = %v, want empty", got)
	}
	if got := r.Stats(); got != (impl.ReorderStats{}) {
		t.Fatalf("Stats after Reset = %+v, want zero", got)
	}
	if _, _, err := r.Next(); !errors.Is(err, impl.ErrNotLoaded) {
		t.Fatalf("Next after Reset error = %v, want ErrNotLoaded", err)
	}
}

func TestSnapshotRestoreContinuesEmission(t *testing.T) {
	r := newReorderer(4, 2)
	mustLoad(t, r, tri(0, 1, 2), tri(0, 1, 2), tri(3, 4, 5), tri(6, 7, 8))
	first, ok, err := r.Next()
	if err != nil || !ok {
		t.Fatalf("first Next = %v/%v, want true and nil", ok, err)
	}
	if first != 0 {
		t.Fatalf("first Next = %d, want 0", first)
	}
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newReorderer(4, 2)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Config(); got != r.Config() {
		t.Fatalf("restored config = %+v, want %+v", got, r.Config())
	}
	if got := restored.Order(); !reflect.DeepEqual(got, []int{0}) {
		t.Fatalf("restored Order = %v, want [0]", got)
	}
	if got := restored.CacheOccupancy(); !reflect.DeepEqual(got, r.CacheOccupancy()) {
		t.Fatalf("restored CacheOccupancy = %v, want %v", got, r.CacheOccupancy())
	}
	second, ok, err := restored.Next()
	if err != nil || !ok {
		t.Fatalf("Next after Restore = %v/%v, want true and nil", ok, err)
	}
	if second != 1 {
		t.Fatalf("Next after Restore = %d, want 1", second)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	r := newReorderer(3, 2)
	mustLoad(t, r, tri(0, 1, 2), tri(3, 4, 5))
	if _, ok, err := r.Next(); err != nil || !ok {
		t.Fatalf("Next = %v/%v, want true and nil", ok, err)
	}
	if err := r.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := r.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if got := r.Order(); !reflect.DeepEqual(got, []int{0}) {
		t.Fatalf("Order after bad restore = %v, want [0]", got)
	}
	if got := r.CacheOccupancy(); len(got) != 3 {
		t.Fatalf("CacheOccupancy after bad restore = %v, want three vertices", got)
	}
}

func TestConcurrentNextReturnsDistinctTriangles(t *testing.T) {
	r := newReorderer(8, 8)
	triangles := make([]impl.Triangle, 8)
	for i := range triangles {
		triangles[i] = tri(i*3, i*3+1, i*3+2)
	}
	mustLoad(t, r, triangles...)

	const workers = 8
	indices := make([]int, workers)
	errs := make([]error, workers)
	oks := make([]bool, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			indices[slot], oks[slot], errs[slot] = r.Next()
		}(i)
	}
	wg.Wait()
	seen := make(map[int]bool, workers)
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("concurrent Next %d failed: %v", i, errs[i])
		}
		if !oks[i] {
			t.Fatalf("concurrent Next %d reported exhausted budget", i)
		}
		if seen[indices[i]] {
			t.Fatalf("concurrent Next returned index %d twice", indices[i])
		}
		seen[indices[i]] = true
	}
	if got := len(r.Order()); got != workers {
		t.Fatalf("emitted %d triangles, want %d", got, workers)
	}
}

func TestInstancesAreIsolated(t *testing.T) {
	first := newReorderer(3, 1)
	second := newReorderer(3, 1)
	mustLoad(t, first, tri(0, 1, 2), tri(3, 4, 5))
	mustLoad(t, second, tri(6, 7, 8))
	if _, ok, err := first.Next(); err != nil || !ok {
		t.Fatalf("first Next = %v/%v, want true and nil", ok, err)
	}
	if got := second.Order(); len(got) != 0 {
		t.Fatalf("second Order = %v, want empty", got)
	}
	if got := second.Stats().InputTriangles; got != 1 {
		t.Fatalf("second input triangles = %d, want 1", got)
	}
	if got := first.Stats().InputTriangles; got != 2 {
		t.Fatalf("first input triangles = %d, want 2", got)
	}
}
