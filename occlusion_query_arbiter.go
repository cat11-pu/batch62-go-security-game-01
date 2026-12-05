package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering occludees, submitting queries and
// reading delayed results back.
var (
	ErrInvalidRequest  = errors.New("invalid arbiter request")
	ErrObjectExists    = errors.New("object already registered")
	ErrObjectUnknown   = errors.New("object not registered")
	ErrFrameOrder      = errors.New("frame order violated")
	ErrNoFrame         = errors.New("no frame started")
	ErrBudgetExhausted = errors.New("per-frame query budget exhausted")
	ErrStaleResult     = errors.New("stale query result")
	ErrResultTooEarly  = errors.New("result read before due frame")
	ErrBadResult       = errors.New("malformed query result")
	ErrBadSnapshot     = errors.New("malformed arbiter snapshot")
)

// QueryConfig carries the delayed readback latency, the per-frame query
// budget and the consecutive-miss threshold used to hide an object. A
// non-positive budget means the frame is unbounded; a non-positive
// threshold behaves like one miss.
type QueryConfig struct {
	LatencyFrames      int
	MaxQueriesPerFrame int
	HideThreshold      int
}

// QueryTicket identifies one submitted query generation.
type QueryTicket struct {
	ID         string
	Generation uint64
	Frame      int
	DueFrame   int
}

// QueryResult is one delayed readback delivered by the render backend.
type QueryResult struct {
	ID         string
	Generation uint64
	Samples    int
}

// ReadbackOutcome reports the visibility state after an accepted result.
type ReadbackOutcome struct {
	ID         string
	Generation uint64
	Samples    int
	Visible    bool
	MissStreak int
	Changed    bool
}

// Visibility is the current visibility snapshot of one object.
type Visibility struct {
	ID         string
	Visible    bool
	Samples    int
	MissStreak int
	Generation uint64
	Pending    bool
}

// ArbiterStats reports the counters accumulated since the arbiter started.
type ArbiterStats struct {
	Frames    int
	Issued    int
	Retired   int
	Discarded int
	Visible   int
	Hidden    int
}

// OcclusionQueryArbiter owns the registration table, the per-object query
// generations, the in-flight readback records and the visibility state.
type OcclusionQueryArbiter struct {
	cfg QueryConfig
}

// NewOcclusionQueryArbiter builds an arbiter with the given configuration.
func NewOcclusionQueryArbiter(cfg QueryConfig) *OcclusionQueryArbiter {
	return &OcclusionQueryArbiter{cfg: cfg}
}

// Config returns the configuration the arbiter currently uses.
func (a *OcclusionQueryArbiter) Config() QueryConfig {
	return a.cfg
}

// Register adds one occludee to the arbitration table.
func (a *OcclusionQueryArbiter) Register(id string) error {
	return errNotImplemented
}

// Unregister removes one occludee and voids its in-flight query.
func (a *OcclusionQueryArbiter) Unregister(id string) error {
	return errNotImplemented
}

// BeginFrame opens a new frame; the frame number must strictly increase.
func (a *OcclusionQueryArbiter) BeginFrame(frame int) error {
	return errNotImplemented
}

// Submit issues one occlusion query for an object inside the frame budget.
func (a *OcclusionQueryArbiter) Submit(id string) (QueryTicket, error) {
	return QueryTicket{}, errNotImplemented
}

// Readback applies one delayed query result.
func (a *OcclusionQueryArbiter) Readback(result QueryResult) (ReadbackOutcome, error) {
	return ReadbackOutcome{}, errNotImplemented
}

// Visibility returns the current visibility snapshot of one object.
func (a *OcclusionQueryArbiter) Visibility(id string) (Visibility, bool) {
	return Visibility{}, false
}

// VisibleSet returns the ids of all currently visible objects in ascending
// order.
func (a *OcclusionQueryArbiter) VisibleSet() []string {
	return nil
}

// Pending returns the ids of all objects with an in-flight query in
// ascending order.
func (a *OcclusionQueryArbiter) Pending() []string {
	return nil
}

// Frame returns the current frame number.
func (a *OcclusionQueryArbiter) Frame() int {
	return 0
}

// Stats reports the accumulated arbiter counters.
func (a *OcclusionQueryArbiter) Stats() ArbiterStats {
	return ArbiterStats{}
}

// Snapshot exports the registration table, generations, in-flight records,
// visibility state, frame number, frame budget usage, configuration and
// counters.
func (a *OcclusionQueryArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *OcclusionQueryArbiter) Restore(data []byte) error {
	return errNotImplemented
}
