package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// RestartIndex separates strips in the output index buffer. It never takes
// part in vertex counting.
const RestartIndex = -1

// Errors reported while adding triangles and building strips.
var (
	ErrInvalidRequest  = errors.New("invalid strip request")
	ErrInvalidTriangle = errors.New("invalid triangle")
	ErrTriangleBudget  = errors.New("triangle budget exhausted")
	ErrBadSnapshot     = errors.New("malformed strip snapshot")
)

// Triangle is one triangle in winding order.
type Triangle struct {
	A, B, C int
}

// StripConfig carries the per-strip vertex bound and the triangle bound. A
// non-positive triangle bound means no bound.
type StripConfig struct {
	MaxStripVertices int
	MaxTriangles     int
}

// Strip addresses one strip inside the output index buffer.
type Strip struct {
	Start  int
	Length int
}

// StripSet is the built index buffer and its strip table.
type StripSet struct {
	Indices  []int
	Strips   []Strip
	Restarts int
}

// StripStats reports the last built result.
type StripStats struct {
	Triangles  int
	Strips     int
	Degenerate int
	Restarts   int
	Indices    int
}

// TriangleStripBuilder owns the added triangles and the last built result.
type TriangleStripBuilder struct {
	cfg StripConfig
	mu  sync.Mutex
}

// NewTriangleStripBuilder builds an empty strip builder.
func NewTriangleStripBuilder(cfg StripConfig) *TriangleStripBuilder {
	return &TriangleStripBuilder{cfg: cfg}
}

// Config returns the builder configuration.
func (b *TriangleStripBuilder) Config() StripConfig {
	return b.cfg
}

// AddTriangle appends one triangle in winding order.
func (b *TriangleStripBuilder) AddTriangle(a, c, d int) error {
	return errNotImplemented
}

// TriangleCount returns the number of added triangles.
func (b *TriangleStripBuilder) TriangleCount() int {
	return 0
}

// Build assembles every added triangle into strips.
func (b *TriangleStripBuilder) Build() (StripSet, error) {
	return StripSet{}, errNotImplemented
}

// Result returns the last built strip set.
func (b *TriangleStripBuilder) Result() (StripSet, bool) {
	return StripSet{}, false
}

// Stats reports the last built result.
func (b *TriangleStripBuilder) Stats() StripStats {
	return StripStats{}
}

// Reset clears all triangles and the built result.
func (b *TriangleStripBuilder) Reset() {
}

// Snapshot exports triangles, consumption marks and the built result.
func (b *TriangleStripBuilder) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the builder state from a snapshot.
func (b *TriangleStripBuilder) Restore(data []byte) error {
	return errNotImplemented
}
