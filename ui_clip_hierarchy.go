package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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

// UiClipHierarchy owns the UI node tree, the clip stack and the committed
// draw items.
type UiClipHierarchy struct {
	grid float64
}

// NewUiClipHierarchy builds a hierarchy with the given pixel grid.
func NewUiClipHierarchy(grid float64) (*UiClipHierarchy, error) {
	return &UiClipHierarchy{grid: grid}, nil
}

// Grid returns the pixel grid the hierarchy was built with.
func (h *UiClipHierarchy) Grid() float64 {
	return h.grid
}

// AddNode registers one node under an existing parent.
func (h *UiClipHierarchy) AddNode(id, parent string, layer int, bounds, clip Rect) error {
	return errNotImplemented
}

// RemoveNode removes one node together with every descendant.
func (h *UiClipHierarchy) RemoveNode(id string) error {
	return errNotImplemented
}

// SetItemLimit changes the per-frame draw item limit. Zero means unlimited.
func (h *UiClipHierarchy) SetItemLimit(n int) error {
	return errNotImplemented
}

// Build computes and commits the draw items for the current tree.
func (h *UiClipHierarchy) Build() ([]DrawItem, error) {
	return nil, errNotImplemented
}

// EffectiveClip returns the snapped effective clip of one node.
func (h *UiClipHierarchy) EffectiveClip(id string) (Rect, bool, error) {
	return Rect{}, false, errNotImplemented
}

// DrawItems returns the last committed draw items.
func (h *UiClipHierarchy) DrawItems() []DrawItem {
	return nil
}

// Stats reports the counters of the last committed frame.
func (h *UiClipHierarchy) Stats() ClipStats {
	return ClipStats{}
}

// Snapshot exports the node tree, item limit and committed frame.
func (h *UiClipHierarchy) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole hierarchy state from a snapshot.
func (h *UiClipHierarchy) Restore(data []byte) error {
	return errNotImplemented
}

// Reset clears the node tree and the committed frame.
func (h *UiClipHierarchy) Reset() {
}
