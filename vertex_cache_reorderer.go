package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// Errors reported while loading index tables and emitting triangles.
var (
	ErrInvalidRequest = errors.New("invalid reorder request")
	ErrNotLoaded      = errors.New("triangle table not loaded")
	ErrAlreadySealed  = errors.New("reorder already sealed")
	ErrBadSnapshot    = errors.New("malformed reorder snapshot")
)

// ReorderConfig carries the post-transform vertex cache slot count and the
// greedy emission budget. A non-positive budget means the greedy pass is not
// bounded by the configuration.
type ReorderConfig struct {
	CacheSlots     int
	EmissionBudget int
}

// Triangle is one triangle of three vertex indices.
type Triangle struct {
	A int
	B int
	C int
}

// ReorderStats reports the counts gathered by the last finished reorder.
type ReorderStats struct {
	InputTriangles int
	GreedyEmitted  int
	Flushed        int
	Skipped        int
	CacheHits      int
	CacheMisses    int
}

const (
	statusPending = iota
	statusEmitted
	statusSkipped

	// snapshotMagic makes payloads produced by this package recognizable.
	snapshotMagic = "vcr-snapshot-v1"
)

// VertexCacheReorderer owns the loaded index table, the vertex cache
// occupancy and the emitted triangle sequence.
type VertexCacheReorderer struct {
	mu sync.Mutex

	cfg ReorderConfig

	triangles []Triangle
	// status tracks each input triangle as pending, emitted or skipped.
	status []int
	// cache holds resident vertex indices from oldest to newest; resident is
	// its membership index for O(1) hit testing.
	cache    []int
	resident map[int]struct{}
	// emittedVertices is the union of vertices referenced by every greedy
	// emitted triangle, regardless of whether they are still cached.
	emittedVertices map[int]struct{}

	order   []int
	loaded  bool
	sealed  bool
	greedy  int
	flushed int
	skipped int
	hits    int
	misses  int
}

// NewVertexCacheReorderer builds a reorderer with the given configuration.
func NewVertexCacheReorderer(cfg ReorderConfig) *VertexCacheReorderer {
	return &VertexCacheReorderer{cfg: cfg}
}

// Config returns the configuration the reorderer was built with.
func (r *VertexCacheReorderer) Config() ReorderConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

// Load installs one index table and resets the emission state.
func (r *VertexCacheReorderer) Load(triangles []Triangle) error {
	if r.cfg.CacheSlots <= 0 {
		return ErrInvalidRequest
	}
	for _, triangle := range triangles {
		if triangle.A < 0 || triangle.B < 0 || triangle.C < 0 {
			return ErrInvalidRequest
		}
	}

	installed := make([]Triangle, len(triangles))
	copy(installed, triangles)

	r.mu.Lock()
	defer r.mu.Unlock()

	r.triangles = installed
	r.status = make([]int, len(installed))
	r.cache = nil
	r.resident = make(map[int]struct{})
	r.emittedVertices = make(map[int]struct{})
	r.order = nil
	r.loaded = true
	r.sealed = false
	r.greedy = 0
	r.flushed = 0
	r.skipped = 0
	r.hits = 0
	r.misses = 0
	return nil
}

// Next emits the best scoring triangle and reports whether one was emitted.
func (r *VertexCacheReorderer) Next() (int, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !r.loaded {
		return 0, false, ErrNotLoaded
	}
	if r.sealed {
		return 0, false, ErrAlreadySealed
	}
	if r.cfg.EmissionBudget > 0 && r.greedy >= r.cfg.EmissionBudget {
		return 0, false, nil
	}

	r.markDegenerate()

	best := -1
	bestHits := -1
	bestShared := -1
	for i, triangle := range r.triangles {
		if r.status[i] != statusPending || isDegenerate(triangle) {
			continue
		}
		vertexHits, shared := r.score(triangle)
		switch {
		case best == -1:
		case vertexHits > bestHits:
		case vertexHits == bestHits && shared > bestShared:
		case vertexHits == bestHits && shared == bestShared && i < best:
		default:
			continue
		}
		best = i
		bestHits = vertexHits
		bestShared = shared
	}

	if best == -1 {
		return 0, false, nil
	}

	r.emit(best)
	r.greedy++
	return best, true, nil
}

// Flush appends the remaining triangles in input order and seals the reorder.
func (r *VertexCacheReorderer) Flush() ([]int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !r.loaded {
		return nil, ErrNotLoaded
	}
	if r.sealed {
		return nil, ErrAlreadySealed
	}

	r.markDegenerate()

	appended := make([]int, 0)
	for i, triangle := range r.triangles {
		if r.status[i] != statusPending {
			continue
		}
		// Degenerate triangles are skipped by the flush as well: they are
		// never emitted and never touch the cache.
		if isDegenerate(triangle) {
			r.status[i] = statusSkipped
			r.skipped++
			continue
		}
		r.status[i] = statusEmitted
		r.order = append(r.order, i)
		appended = append(appended, i)
		r.flushed++
	}

	r.sealed = true
	return appended, nil
}

// Reorder runs the greedy pass and the flush, returning the full sequence.
func (r *VertexCacheReorderer) Reorder() ([]int, error) {
	r.mu.Lock()
	if !r.loaded {
		r.mu.Unlock()
		return nil, ErrNotLoaded
	}
	if r.sealed {
		r.mu.Unlock()
		return nil, ErrAlreadySealed
	}
	r.mu.Unlock()

	for {
		_, ok, err := r.Next()
		if err != nil {
			return nil, err
		}
		if !ok {
			break
		}
	}

	if _, err := r.Flush(); err != nil {
		return nil, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	order := make([]int, len(r.order))
	copy(order, r.order)
	return order, nil
}

// Order returns the currently emitted triangle indices in emission order.
func (r *VertexCacheReorderer) Order() []int {
	r.mu.Lock()
	defer r.mu.Unlock()
	order := make([]int, len(r.order))
	copy(order, r.order)
	return order
}

// CacheOccupancy returns the resident vertex indices from oldest to newest.
func (r *VertexCacheReorderer) CacheOccupancy() []int {
	r.mu.Lock()
	defer r.mu.Unlock()
	occupancy := make([]int, len(r.cache))
	copy(occupancy, r.cache)
	return occupancy
}

// Stats reports the counts of the last finished reorder.
func (r *VertexCacheReorderer) Stats() ReorderStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return ReorderStats{
		InputTriangles: len(r.triangles),
		GreedyEmitted:  r.greedy,
		Flushed:        r.flushed,
		Skipped:        r.skipped,
		CacheHits:      r.hits,
		CacheMisses:    r.misses,
	}
}

// Reset clears the loaded table and every piece of emission state.
func (r *VertexCacheReorderer) Reset() {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.triangles = nil
	r.status = nil
	r.cache = nil
	r.resident = nil
	r.emittedVertices = nil
	r.order = nil
	r.loaded = false
	r.sealed = false
	r.greedy = 0
	r.flushed = 0
	r.skipped = 0
	r.hits = 0
	r.misses = 0
}

// snapshotDocument is the serialized representation of a reorderer state.
type snapshotDocument struct {
	Magic           string        `json:"magic"`
	Config          ReorderConfig `json:"config"`
	Triangles       []Triangle    `json:"triangles"`
	Status          []int         `json:"status"`
	Order           []int         `json:"order"`
	Cache           []int         `json:"cache"`
	EmittedVertices []int         `json:"emitted_vertices"`
	Loaded          bool          `json:"loaded"`
	Sealed          bool          `json:"sealed"`
	Greedy          int           `json:"greedy"`
	Flushed         int           `json:"flushed"`
	Skipped         int           `json:"skipped"`
	Hits            int           `json:"hits"`
	Misses          int           `json:"misses"`
}

// Snapshot exports the configuration, table, emission state and cache.
func (r *VertexCacheReorderer) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	emitted := make([]int, 0, len(r.emittedVertices))
	for vertex := range r.emittedVertices {
		emitted = append(emitted, vertex)
	}
	sort.Ints(emitted)

	doc := snapshotDocument{
		Magic:           snapshotMagic,
		Config:          r.cfg,
		Triangles:       append([]Triangle(nil), r.triangles...),
		Status:          append([]int(nil), r.status...),
		Order:           append([]int(nil), r.order...),
		Cache:           append([]int(nil), r.cache...),
		EmittedVertices: emitted,
		Loaded:          r.loaded,
		Sealed:          r.sealed,
		Greedy:          r.greedy,
		Flushed:         r.flushed,
		Skipped:         r.skipped,
		Hits:            r.hits,
		Misses:          r.misses,
	}
	return json.Marshal(doc)
}

// Restore replaces the whole reorder state from a snapshot.
func (r *VertexCacheReorderer) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var doc snapshotDocument
	if err := json.Unmarshal(data, &doc); err != nil || doc.Magic != snapshotMagic {
		return ErrBadSnapshot
	}
	if doc.Config.CacheSlots <= 0 {
		return ErrBadSnapshot
	}
	if len(doc.Triangles) != len(doc.Status) {
		return ErrBadSnapshot
	}

	seenCache := make(map[int]struct{}, len(doc.Cache))
	for _, vertex := range doc.Cache {
		if _, ok := seenCache[vertex]; ok {
			return ErrBadSnapshot
		}
		seenCache[vertex] = struct{}{}
	}

	emittedSet := make(map[int]struct{}, len(doc.EmittedVertices))
	for _, vertex := range doc.EmittedVertices {
		emittedSet[vertex] = struct{}{}
	}

	status := append([]int(nil), doc.Status...)
	orderSet := make(map[int]struct{}, len(doc.Order))
	for _, index := range doc.Order {
		if index < 0 || index >= len(doc.Triangles) {
			return ErrBadSnapshot
		}
		if _, ok := orderSet[index]; ok {
			return ErrBadSnapshot
		}
		if status[index] != statusEmitted {
			return ErrBadSnapshot
		}
		orderSet[index] = struct{}{}
	}
	for _, state := range status {
		switch state {
		case statusPending, statusEmitted, statusSkipped:
		default:
			return ErrBadSnapshot
		}
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	r.cfg = doc.Config
	r.triangles = append([]Triangle(nil), doc.Triangles...)
	r.status = status
	r.order = append([]int(nil), doc.Order...)
	r.cache = append([]int(nil), doc.Cache...)
	r.resident = seenCache
	r.emittedVertices = emittedSet
	r.loaded = doc.Loaded
	r.sealed = doc.Sealed
	r.greedy = doc.Greedy
	r.flushed = doc.Flushed
	r.skipped = doc.Skipped
	r.hits = doc.Hits
	r.misses = doc.Misses
	return nil
}

// markDegenerate classifies every still-pending degenerate triangle as
// skipped. Skipping does not consume the emission budget.
func (r *VertexCacheReorderer) markDegenerate() {
	for i, triangle := range r.triangles {
		if r.status[i] == statusPending && isDegenerate(triangle) {
			r.status[i] = statusSkipped
			r.skipped++
		}
	}
}

// score evaluates one candidate against the current cache occupancy and the
// set of vertices already referenced by emitted triangles.
func (r *VertexCacheReorderer) score(triangle Triangle) (vertexHits, shared int) {
	for _, vertex := range distinctVertices(triangle) {
		if _, ok := r.resident[vertex]; ok {
			vertexHits++
		}
		if _, ok := r.emittedVertices[vertex]; ok {
			shared++
		}
	}
	return vertexHits, shared
}

// emit records one greedy emission, updates the hit accounting and advances
// the FIFO cache with the triangle's distinct vertices.
func (r *VertexCacheReorderer) emit(index int) {
	triangle := r.triangles[index]
	vertices := distinctVertices(triangle)
	for _, vertex := range vertices {
		if _, ok := r.resident[vertex]; ok {
			r.hits++
		} else {
			r.misses++
		}
	}

	for _, vertex := range vertices {
		r.insertCache(vertex)
		r.emittedVertices[vertex] = struct{}{}
	}

	r.status[index] = statusEmitted
	r.order = append(r.order, index)
}

// insertCache adds a vertex to the FIFO cache unless it is already resident,
// evicting the oldest vertex when the cache is full.
func (r *VertexCacheReorderer) insertCache(vertex int) {
	if _, ok := r.resident[vertex]; ok {
		return
	}
	if len(r.cache) >= r.cfg.CacheSlots {
		evicted := r.cache[0]
		r.cache = r.cache[1:]
		delete(r.resident, evicted)
	}
	r.cache = append(r.cache, vertex)
	r.resident[vertex] = struct{}{}
}

// distinctVertices returns the triangle's vertices with duplicates removed,
// preserving their first appearance order.
func distinctVertices(triangle Triangle) []int {
	vertices := make([]int, 0, 3)
	seen := make(map[int]struct{}, 3)
	for _, vertex := range []int{triangle.A, triangle.B, triangle.C} {
		if _, ok := seen[vertex]; ok {
			continue
		}
		seen[vertex] = struct{}{}
		vertices = append(vertices, vertex)
	}
	return vertices
}

// isDegenerate reports whether all three indices are identical.
func isDegenerate(triangle Triangle) bool {
	return triangle.A == triangle.B && triangle.B == triangle.C
}
