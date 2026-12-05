package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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

// VertexCacheReorderer owns the loaded index table, the vertex cache
// occupancy and the emitted triangle sequence.
type VertexCacheReorderer struct {
	cfg ReorderConfig
}

// NewVertexCacheReorderer builds a reorderer with the given configuration.
func NewVertexCacheReorderer(cfg ReorderConfig) *VertexCacheReorderer {
	return &VertexCacheReorderer{cfg: cfg}
}

// Config returns the configuration the reorderer was built with.
func (r *VertexCacheReorderer) Config() ReorderConfig {
	return r.cfg
}

// Load installs one index table and resets the emission state.
func (r *VertexCacheReorderer) Load(triangles []Triangle) error {
	return errNotImplemented
}

// Next emits the best scoring triangle and reports whether one was emitted.
func (r *VertexCacheReorderer) Next() (int, bool, error) {
	return 0, false, errNotImplemented
}

// Flush appends the remaining triangles in input order and seals the reorder.
func (r *VertexCacheReorderer) Flush() ([]int, error) {
	return nil, errNotImplemented
}

// Reorder runs the greedy pass and the flush, returning the full sequence.
func (r *VertexCacheReorderer) Reorder() ([]int, error) {
	return nil, errNotImplemented
}

// Order returns the currently emitted triangle indices in emission order.
func (r *VertexCacheReorderer) Order() []int {
	return nil
}

// CacheOccupancy returns the resident vertex indices from oldest to newest.
func (r *VertexCacheReorderer) CacheOccupancy() []int {
	return nil
}

// Stats reports the counts of the last finished reorder.
func (r *VertexCacheReorderer) Stats() ReorderStats {
	return ReorderStats{}
}

// Reset clears the loaded table and every piece of emission state.
func (r *VertexCacheReorderer) Reset() {
}

// Snapshot exports the configuration, table, emission state and cache.
func (r *VertexCacheReorderer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole reorder state from a snapshot.
func (r *VertexCacheReorderer) Restore(data []byte) error {
	return errNotImplemented
}
