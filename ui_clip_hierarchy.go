package task

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strings"
	"sync"
)

// Errors reported while registering UI nodes and committing draw items.
var (
	ErrInvalidRequest = errors.New("invalid clip request")
	ErrNodeExists     = errors.New("node already registered")
	ErrNodeNotFound   = errors.New("node not found")
	ErrBadSnapshot    = errors.New("malformed clip snapshot")
)

// Rect is one axis aligned rectangle in layout coordinates.
type Rect struct {
	X float64
	Y float64
	W float64
	H float64
}

// DrawItem is one draw command committed for a frame.
type DrawItem struct {
	Node  string
	Layer int
	Rect  Rect
}

// ClipStats reports the counters of the last committed frame.
type ClipStats struct {
	Nodes   int
	Emitted int
	Dropped int
	Culled  int
}

type node struct {
	id       string
	parent   string
	layer    int
	bounds   Rect
	clip     Rect
	order    int
	children []string
}

// UiClipHierarchy owns the UI node tree, the clip stack and the committed
// draw items.
type UiClipHierarchy struct {
	mu        sync.RWMutex
	grid      float64
	nodes     map[string]*node
	roots     []string
	nextOrder int
	limit     int
	items     []DrawItem
	stats     ClipStats
}

// NewUiClipHierarchy builds a hierarchy with the given pixel grid.
func NewUiClipHierarchy(grid float64) (*UiClipHierarchy, error) {
	if !(grid > 0) || math.IsInf(grid, 0) {
		return nil, ErrInvalidRequest
	}
	return &UiClipHierarchy{grid: grid, nodes: make(map[string]*node)}, nil
}

// Grid returns the pixel grid the hierarchy was built with.
func (h *UiClipHierarchy) Grid() float64 {
	return h.grid
}

func validRect(r Rect) bool {
	return r.W >= 0 && r.H >= 0
}

// AddNode registers one node under an existing parent.
func (h *UiClipHierarchy) AddNode(id, parent string, layer int, bounds, clip Rect) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if strings.TrimSpace(id) == "" {
		return ErrInvalidRequest
	}
	if !validRect(bounds) || !validRect(clip) {
		return ErrInvalidRequest
	}
	if _, ok := h.nodes[id]; ok {
		return ErrNodeExists
	}
	if parent != "" {
		if _, ok := h.nodes[parent]; !ok {
			return ErrNodeNotFound
		}
	}
	n := &node{
		id:     id,
		parent: parent,
		layer:  layer,
		bounds: bounds,
		clip:   clip,
		order:  h.nextOrder,
	}
	h.nextOrder++
	h.nodes[id] = n
	if parent == "" {
		h.roots = append(h.roots, id)
	} else {
		p := h.nodes[parent]
		p.children = append(p.children, id)
	}
	return nil
}

// RemoveNode removes one node together with every descendant.
func (h *UiClipHierarchy) RemoveNode(id string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	n, ok := h.nodes[id]
	if !ok {
		return ErrNodeNotFound
	}
	var drop func(string)
	drop = func(cur string) {
		for _, child := range h.nodes[cur].children {
			drop(child)
		}
		delete(h.nodes, cur)
	}
	drop(id)
	if n.parent == "" {
		for i, root := range h.roots {
			if root == id {
				h.roots = append(h.roots[:i], h.roots[i+1:]...)
				break
			}
		}
	} else if p, ok := h.nodes[n.parent]; ok {
		for i, child := range p.children {
			if child == id {
				p.children = append(p.children[:i], p.children[i+1:]...)
				break
			}
		}
	}
	return nil
}

// SetItemLimit changes the per-frame draw item limit. Zero means unlimited.
func (h *UiClipHierarchy) SetItemLimit(n int) error {
	if n < 0 {
		return ErrInvalidRequest
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.limit = n
	return nil
}

func intersect(a, b Rect) Rect {
	x0 := math.Max(a.X, b.X)
	y0 := math.Max(a.Y, b.Y)
	x1 := math.Min(a.X+a.W, b.X+b.W)
	y1 := math.Min(a.Y+a.H, b.Y+b.H)
	if x1 <= x0 || y1 <= y0 {
		return Rect{}
	}
	return Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

// snapInward rounds the rectangle edges toward the interior of the pixel
// grid so snapping never grows the covered area.
func snapInward(r Rect, grid float64) Rect {
	x0 := math.Ceil(r.X/grid) * grid
	y0 := math.Ceil(r.Y/grid) * grid
	x1 := math.Floor((r.X+r.W)/grid) * grid
	y1 := math.Floor((r.Y+r.H)/grid) * grid
	if x1 <= x0 || y1 <= y0 {
		return Rect{}
	}
	return Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

func emptyRect(r Rect) bool {
	return r.W <= 0 || r.H <= 0
}

// subtreeSize counts one node and every descendant without intersecting.
func (h *UiClipHierarchy) subtreeSize(id string) int {
	size := 1
	for _, child := range h.nodes[id].children {
		size += h.subtreeSize(child)
	}
	return size
}

// Build computes and commits the draw items for the current tree.
func (h *UiClipHierarchy) Build() ([]DrawItem, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	type entry struct {
		item  DrawItem
		order int
	}
	var entries []entry
	culled := 0
	var walk func(id string, parentClip Rect, hasParentClip bool)
	walk = func(id string, parentClip Rect, hasParentClip bool) {
		n := h.nodes[id]
		eff := n.clip
		if hasParentClip {
			eff = intersect(eff, parentClip)
		}
		eff = snapInward(eff, h.grid)
		if emptyRect(eff) {
			culled += h.subtreeSize(id)
			return
		}
		r := snapInward(intersect(n.bounds, eff), h.grid)
		if !emptyRect(r) {
			entries = append(entries, entry{
				item:  DrawItem{Node: id, Layer: n.layer, Rect: r},
				order: n.order,
			})
		}
		for _, child := range n.children {
			walk(child, eff, true)
		}
	}
	for _, root := range h.roots {
		walk(root, Rect{}, false)
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].item.Layer != entries[j].item.Layer {
			return entries[i].item.Layer < entries[j].item.Layer
		}
		return entries[i].order < entries[j].order
	})
	items := make([]DrawItem, len(entries))
	for i, e := range entries {
		items[i] = e.item
	}
	dropped := 0
	if h.limit > 0 && len(items) > h.limit {
		dropped = len(items) - h.limit
		items = items[:h.limit]
	}
	h.items = items
	h.stats = ClipStats{
		Nodes:   len(h.nodes),
		Emitted: len(items),
		Dropped: dropped,
		Culled:  culled,
	}
	out := make([]DrawItem, len(items))
	copy(out, items)
	return out, nil
}

// EffectiveClip returns the snapped effective clip of one node.
func (h *UiClipHierarchy) EffectiveClip(id string) (Rect, bool, error) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	n, ok := h.nodes[id]
	if !ok {
		return Rect{}, false, ErrNodeNotFound
	}
	var chain []*node
	for cur := n; cur != nil; {
		chain = append(chain, cur)
		if cur.parent == "" {
			break
		}
		cur = h.nodes[cur.parent]
	}
	eff := Rect{}
	has := false
	for i := len(chain) - 1; i >= 0; i-- {
		clip := chain[i].clip
		if has {
			clip = intersect(clip, eff)
		}
		eff = snapInward(clip, h.grid)
		has = true
		if emptyRect(eff) {
			return Rect{}, false, nil
		}
	}
	return eff, true, nil
}

// DrawItems returns the last committed draw items.
func (h *UiClipHierarchy) DrawItems() []DrawItem {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]DrawItem, len(h.items))
	copy(out, h.items)
	return out
}

// Stats reports the counters of the last committed frame.
func (h *UiClipHierarchy) Stats() ClipStats {
	h.mu.RLock()
	defer h.mu.RUnlock()
	stats := h.stats
	stats.Nodes = len(h.nodes)
	return stats
}

const snapshotMagic = "ui-clip-hierarchy/v1"

type snapshotNode struct {
	ID     string `json:"id"`
	Parent string `json:"parent"`
	Layer  int    `json:"layer"`
	Bounds Rect   `json:"bounds"`
	Clip   Rect   `json:"clip"`
	Order  int    `json:"order"`
}

type snapshot struct {
	Magic string         `json:"magic"`
	Grid  float64        `json:"grid"`
	Limit int            `json:"limit"`
	Nodes []snapshotNode `json:"nodes"`
	Items []DrawItem     `json:"items"`
	Stats ClipStats      `json:"stats"`
}

// Snapshot exports the node tree, item limit and committed frame.
func (h *UiClipHierarchy) Snapshot() ([]byte, error) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	snap := snapshot{
		Magic: snapshotMagic,
		Grid:  h.grid,
		Limit: h.limit,
		Items: h.items,
		Stats: h.stats,
	}
	for _, n := range h.nodes {
		snap.Nodes = append(snap.Nodes, snapshotNode{
			ID:     n.id,
			Parent: n.parent,
			Layer:  n.layer,
			Bounds: n.bounds,
			Clip:   n.clip,
			Order:  n.order,
		})
	}
	sort.Slice(snap.Nodes, func(i, j int) bool { return snap.Nodes[i].Order < snap.Nodes[j].Order })
	if snap.Nodes == nil {
		snap.Nodes = []snapshotNode{}
	}
	if snap.Items == nil {
		snap.Items = []DrawItem{}
	}
	return json.Marshal(snap)
}

// Restore replaces the whole hierarchy state from a snapshot.
func (h *UiClipHierarchy) Restore(data []byte) error {
	var snap snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Magic != snapshotMagic || snap.Limit < 0 {
		return ErrBadSnapshot
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if snap.Grid != h.grid {
		return ErrBadSnapshot
	}
	nodes := make(map[string]*node, len(snap.Nodes))
	orders := make(map[int]bool, len(snap.Nodes))
	for _, sn := range snap.Nodes {
		if strings.TrimSpace(sn.ID) == "" || !validRect(sn.Bounds) || !validRect(sn.Clip) {
			return ErrBadSnapshot
		}
		if _, ok := nodes[sn.ID]; ok || orders[sn.Order] {
			return ErrBadSnapshot
		}
		orders[sn.Order] = true
		nodes[sn.ID] = &node{
			id:     sn.ID,
			parent: sn.Parent,
			layer:  sn.Layer,
			bounds: sn.Bounds,
			clip:   sn.Clip,
			order:  sn.Order,
		}
	}
	var roots []string
	maxOrder := -1
	for _, sn := range snap.Nodes {
		if sn.Parent == "" {
			roots = append(roots, sn.ID)
		} else {
			p, ok := nodes[sn.Parent]
			if !ok {
				return ErrBadSnapshot
			}
			p.children = append(p.children, sn.ID)
		}
		if sn.Order > maxOrder {
			maxOrder = sn.Order
		}
	}
	items := make([]DrawItem, len(snap.Items))
	copy(items, snap.Items)
	h.nodes = nodes
	h.roots = roots
	h.nextOrder = maxOrder + 1
	h.limit = snap.Limit
	h.items = items
	h.stats = snap.Stats
	h.stats.Nodes = len(nodes)
	return nil
}

// Reset clears the node tree and the committed frame.
func (h *UiClipHierarchy) Reset() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.nodes = make(map[string]*node)
	h.roots = nil
	h.nextOrder = 0
	h.items = nil
	h.stats = ClipStats{}
}
