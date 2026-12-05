package task

import (
	"bytes"
	"encoding/binary"
	"encoding/gob"
	"errors"
	"hash/crc32"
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

const minStripVertexCount = 3

var snapshotMagic = [8]byte{'G', 'S', 'B', 'S', 'T', 'R', 'I', 'P'}

const snapshotVersion = 1

// stripSnapshot is the serializable builder state.
type stripSnapshot struct {
	Version   int
	Config    StripConfig
	Triangles []Triangle
	HasResult bool
	Result    StripSet
	Stats     StripStats
	Consumed  []bool
}

// TriangleStripBuilder owns the added triangles and the last built result.
type TriangleStripBuilder struct {
	cfg StripConfig
	mu  sync.Mutex

	triangles []Triangle

	hasResult bool
	result    StripSet
	stats     StripStats
	consumed  []bool
}

// NewTriangleStripBuilder builds an empty strip builder.
func NewTriangleStripBuilder(cfg StripConfig) *TriangleStripBuilder {
	return &TriangleStripBuilder{cfg: cfg}
}

// Config returns the builder configuration.
func (b *TriangleStripBuilder) Config() StripConfig {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

// AddTriangle appends one triangle in winding order.
func (b *TriangleStripBuilder) AddTriangle(a, c, d int) error {
	if a < 0 || c < 0 || d < 0 || a == c || a == d || c == d {
		return ErrInvalidTriangle
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cfg.MaxTriangles > 0 && len(b.triangles) >= b.cfg.MaxTriangles {
		return ErrTriangleBudget
	}
	b.triangles = append(b.triangles, Triangle{A: a, B: c, C: d})
	return nil
}

// TriangleCount returns the number of added triangles.
func (b *TriangleStripBuilder) TriangleCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.triangles)
}

// Build assembles every added triangle into strips. A fresh consumption mark
// set is used on every call, so repeated builds produce the same result.
func (b *TriangleStripBuilder) Build() (StripSet, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.cfg.MaxStripVertices < minStripVertexCount {
		return StripSet{}, ErrInvalidRequest
	}

	set, stats, consumed := assembleTriangleStrips(b.cfg, b.triangles)

	b.hasResult = true
	b.result = cloneStripSet(set)
	b.stats = stats
	b.consumed = append([]bool(nil), consumed...)

	return cloneStripSet(set), nil
}

// Result returns the last built strip set.
func (b *TriangleStripBuilder) Result() (StripSet, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.hasResult {
		return StripSet{}, false
	}
	return cloneStripSet(b.result), true
}

// Stats reports the last built result.
func (b *TriangleStripBuilder) Stats() StripStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.stats
}

// Reset clears all triangles and the built result.
func (b *TriangleStripBuilder) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.triangles = nil
	b.hasResult = false
	b.result = StripSet{}
	b.stats = StripStats{}
	b.consumed = nil
}

// Snapshot exports triangles, consumption marks and the built result.
func (b *TriangleStripBuilder) Snapshot() ([]byte, error) {
	b.mu.Lock()
	payload := stripSnapshot{
		Version:   snapshotVersion,
		Config:    b.cfg,
		Triangles: append([]Triangle(nil), b.triangles...),
		HasResult: b.hasResult,
		Result:    cloneStripSet(b.result),
		Stats:     b.stats,
		Consumed:  append([]bool(nil), b.consumed...),
	}
	b.mu.Unlock()

	var body bytes.Buffer
	if err := gob.NewEncoder(&body).Encode(&payload); err != nil {
		return nil, err
	}

	encoded := body.Bytes()
	snapshot := make([]byte, 0, len(snapshotMagic)+4+len(encoded))
	snapshot = append(snapshot, snapshotMagic[:]...)
	var checksum [4]byte
	binary.BigEndian.PutUint32(checksum[:], crc32.ChecksumIEEE(encoded))
	snapshot = append(snapshot, checksum[:]...)
	snapshot = append(snapshot, encoded...)
	return snapshot, nil
}

// Restore replaces the builder state from a snapshot. A malformed payload
// returns ErrBadSnapshot and leaves the current state untouched.
func (b *TriangleStripBuilder) Restore(data []byte) error {
	magicLen := len(snapshotMagic)
	if len(data) < magicLen+4 {
		return ErrBadSnapshot
	}
	for i := range snapshotMagic {
		if data[i] != snapshotMagic[i] {
			return ErrBadSnapshot
		}
	}
	expectedCRC := binary.BigEndian.Uint32(data[magicLen : magicLen+4])
	body := data[magicLen+4:]
	if crc32.ChecksumIEEE(body) != expectedCRC {
		return ErrBadSnapshot
	}

	var payload stripSnapshot
	if err := gob.NewDecoder(bytes.NewReader(body)).Decode(&payload); err != nil {
		return ErrBadSnapshot
	}
	if err := validateStripSnapshot(&payload); err != nil {
		return ErrBadSnapshot
	}

	b.mu.Lock()
	b.cfg = payload.Config
	b.triangles = append([]Triangle(nil), payload.Triangles...)
	b.hasResult = payload.HasResult
	b.result = cloneStripSet(payload.Result)
	b.stats = payload.Stats
	b.consumed = append([]bool(nil), payload.Consumed...)
	b.mu.Unlock()
	return nil
}

func validateStripSnapshot(payload *stripSnapshot) error {
	if payload.Version != snapshotVersion {
		return errors.New("unsupported strip snapshot version")
	}
	for _, triangle := range payload.Triangles {
		if triangle.A < 0 || triangle.B < 0 || triangle.C < 0 ||
			triangle.A == triangle.B || triangle.A == triangle.C || triangle.B == triangle.C {
			return errors.New("invalid triangle in strip snapshot")
		}
	}
	if !payload.HasResult {
		return nil
	}

	set := payload.Result
	if set.Restarts != countRestartEntries(set.Indices) {
		return errors.New("strip snapshot restart count mismatch")
	}
	if len(set.Strips) == 0 {
		if len(set.Indices) != 0 || set.Restarts != 0 {
			return errors.New("strip snapshot empty table mismatch")
		}
	} else {
		if set.Restarts != len(set.Strips)-1 {
			return errors.New("strip snapshot strip/restart mismatch")
		}
		for i, strip := range set.Strips {
			if strip.Start < 0 || strip.Length < minStripVertexCount {
				return errors.New("strip snapshot invalid strip span")
			}
			if strip.Start+strip.Length > len(set.Indices) {
				return errors.New("strip snapshot strip out of range")
			}
			if i == 0 {
				if strip.Start != 0 {
					return errors.New("strip snapshot first strip start mismatch")
				}
			} else if set.Indices[strip.Start-1] != RestartIndex {
				return errors.New("strip snapshot missing restart separator")
			}
		}
	}

	stats := payload.Stats
	if stats.Triangles != len(payload.Triangles) ||
		stats.Strips != len(set.Strips) ||
		stats.Restarts != set.Restarts ||
		stats.Indices != len(set.Indices) ||
		stats.Degenerate < 0 {
		return errors.New("strip snapshot stats mismatch")
	}
	return nil
}

// stripEdgeKey is an undirected triangle edge identified by its ordered
// (smaller, larger) vertex pair.
type stripEdgeKey struct {
	lo int
	hi int
}

func normalizeStripEdge(first, second int) stripEdgeKey {
	if first > second {
		first, second = second, first
	}
	return stripEdgeKey{lo: first, hi: second}
}

func stripTriangleEdges(triangle Triangle) [3]stripEdgeKey {
	return [3]stripEdgeKey{
		normalizeStripEdge(triangle.A, triangle.B),
		normalizeStripEdge(triangle.B, triangle.C),
		normalizeStripEdge(triangle.C, triangle.A),
	}
}

// assembleTriangleStrips performs the deterministic strip walk. Every call
// starts from fresh consumption marks.
func assembleTriangleStrips(cfg StripConfig, triangles []Triangle) (StripSet, StripStats, []bool) {
	total := len(triangles)
	consumed := make([]bool, total)

	edgeOwners := make(map[stripEdgeKey][]int)
	for index, triangle := range triangles {
		for _, edge := range stripTriangleEdges(triangle) {
			edgeOwners[edge] = append(edgeOwners[edge], index)
		}
	}

	indices := make([]int, 0)
	strips := make([]Strip, 0)
	degenerateCount := 0
	restartCount := 0

	for {
		start := -1
		for index := 0; index < total; index++ {
			if !consumed[index] {
				start = index
				break
			}
		}
		if start == -1 {
			break
		}

		if len(strips) > 0 {
			indices = append(indices, RestartIndex)
			restartCount++
		}
		stripStart := len(indices)

		first := triangles[start]
		consumed[start] = true
		vertices := []int{first.A, first.B, first.C}
		indices = append(indices, first.A, first.B, first.C)
		lastTriangle := start

		for {
			if len(vertices) >= cfg.MaxStripVertices {
				break
			}

			next := selectNextStripTriangle(triangles, edgeOwners, lastTriangle, consumed)
			if next == -1 {
				break
			}

			edge, found := smallestSharedStripEdge(triangles[lastTriangle], triangles[next])
			if !found {
				break
			}

			sameDirection := stripDirectedPair(triangles[lastTriangle], edge) ==
				stripDirectedPair(triangles[next], edge)
			addedVertices := 1
			if sameDirection {
				addedVertices = 2
			}
			if len(vertices)+addedVertices > cfg.MaxStripVertices {
				break
			}

			consumed[next] = true

			if sameDirection {
				degenerateCount++
				degenerateVertex := vertices[len(vertices)-1]
				vertices = append(vertices, degenerateVertex)
				indices = append(indices, degenerateVertex)
			}

			newVertex := stripThirdVertex(triangles[next], edge)
			vertices = append(vertices, newVertex)
			indices = append(indices, newVertex)

			lastTriangle = next
		}

		strips = append(strips, Strip{Start: stripStart, Length: len(vertices)})
	}

	set := StripSet{
		Indices:  indices,
		Strips:   strips,
		Restarts: restartCount,
	}
	stats := StripStats{
		Triangles:  total,
		Strips:     len(strips),
		Degenerate: degenerateCount,
		Restarts:   restartCount,
		Indices:    len(indices),
	}
	return set, stats, consumed
}

// selectNextStripTriangle chooses the unconsumed neighbor sharing the most
// edges with current; ties go to the earlier insertion index.
func selectNextStripTriangle(
	triangles []Triangle,
	edgeOwners map[stripEdgeKey][]int,
	current int,
	consumed []bool,
) int {
	sharedEdges := make(map[int]int)
	for _, edge := range stripTriangleEdges(triangles[current]) {
		for _, owner := range edgeOwners[edge] {
			if owner == current || consumed[owner] {
				continue
			}
			sharedEdges[owner]++
		}
	}

	best := -1
	bestShared := 0
	for candidate, count := range sharedEdges {
		if count > bestShared ||
			(count == bestShared && (best == -1 || candidate < best)) {
			best = candidate
			bestShared = count
		}
	}
	return best
}

// smallestSharedStripEdge returns the lexicographically smallest undirected
// edge shared by the two triangles, including closing edges.
func smallestSharedStripEdge(current, candidate Triangle) (stripEdgeKey, bool) {
	candidateEdges := stripTriangleEdges(candidate)
	var best stripEdgeKey
	found := false

	for _, edge := range stripTriangleEdges(current) {
		for _, other := range candidateEdges {
			if edge != other {
				continue
			}
			if !found || edge.lo < best.lo || (edge.lo == best.lo && edge.hi < best.hi) {
				best = edge
				found = true
			}
			break
		}
	}
	return best, found
}

// stripDirectedPair returns the ordered vertex pair in the triangle's cyclic
// winding that lies on the given undirected edge.
func stripDirectedPair(triangle Triangle, edge stripEdgeKey) [2]int {
	directedEdges := [3][2]int{
		{triangle.A, triangle.B},
		{triangle.B, triangle.C},
		{triangle.C, triangle.A},
	}
	for _, directed := range directedEdges {
		if normalizeStripEdge(directed[0], directed[1]) == edge {
			return directed
		}
	}
	return [2]int{edge.lo, edge.hi}
}

// stripThirdVertex returns the triangle vertex not belonging to the edge.
func stripThirdVertex(triangle Triangle, edge stripEdgeKey) int {
	for _, vertex := range [3]int{triangle.A, triangle.B, triangle.C} {
		if vertex != edge.lo && vertex != edge.hi {
			return vertex
		}
	}
	return -1
}

func cloneStripSet(source StripSet) StripSet {
	clone := source
	if source.Indices != nil {
		clone.Indices = append(make([]int, 0, len(source.Indices)), source.Indices...)
	}
	if source.Strips != nil {
		clone.Strips = append(make([]Strip, 0, len(source.Strips)), source.Strips...)
	}
	return clone
}

func countRestartEntries(indices []int) int {
	count := 0
	for _, index := range indices {
		if index == RestartIndex {
			count++
		}
	}
	return count
}
