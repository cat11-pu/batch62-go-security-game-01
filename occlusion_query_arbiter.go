package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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

type pendingQuery struct {
	Generation uint64
	Frame      int
	DueFrame   int
}

type objectState struct {
	Generation uint64
	Visible    bool
	Samples    int
	MissStreak int
	Pending    *pendingQuery
}

// OcclusionQueryArbiter owns the registration table, the per-object query
// generations, the in-flight readback records and the visibility state.
type OcclusionQueryArbiter struct {
	mu           sync.Mutex
	cfg          QueryConfig
	frame        int
	frameStarted bool
	budgetUsed   int
	objects      map[string]*objectState
	known        map[string]bool
	stats        ArbiterStats
}

// NewOcclusionQueryArbiter builds an arbiter with the given configuration.
func NewOcclusionQueryArbiter(cfg QueryConfig) *OcclusionQueryArbiter {
	return &OcclusionQueryArbiter{
		cfg:     cfg,
		objects: make(map[string]*objectState),
		known:   make(map[string]bool),
	}
}

// Config returns the configuration the arbiter currently uses.
func (a *OcclusionQueryArbiter) Config() QueryConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// Register adds one occludee to the arbitration table.
func (a *OcclusionQueryArbiter) Register(id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return ErrInvalidRequest
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.objects[id]; ok {
		return ErrObjectExists
	}
	a.objects[id] = &objectState{Visible: true}
	a.known[id] = true
	a.stats.Visible++
	return nil
}

// Unregister removes one occludee and voids its in-flight query.
func (a *OcclusionQueryArbiter) Unregister(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	obj, ok := a.objects[id]
	if !ok {
		if a.known[id] {
			return nil
		}
		return ErrObjectUnknown
	}
	if obj.Pending != nil {
		a.stats.Discarded++
	}
	if obj.Visible {
		a.stats.Visible--
	} else {
		a.stats.Hidden--
	}
	delete(a.objects, id)
	return nil
}

// BeginFrame opens a new frame; the frame number must strictly increase.
func (a *OcclusionQueryArbiter) BeginFrame(frame int) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if frame <= a.frame {
		return ErrFrameOrder
	}
	a.frame = frame
	a.frameStarted = true
	a.budgetUsed = 0
	a.stats.Frames++
	return nil
}

// Submit issues one occlusion query for an object inside the frame budget.
func (a *OcclusionQueryArbiter) Submit(id string) (QueryTicket, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.frameStarted {
		return QueryTicket{}, ErrNoFrame
	}
	obj, ok := a.objects[id]
	if !ok {
		return QueryTicket{}, ErrObjectUnknown
	}
	if a.cfg.MaxQueriesPerFrame > 0 && a.budgetUsed >= a.cfg.MaxQueriesPerFrame {
		return QueryTicket{}, ErrBudgetExhausted
	}
	if obj.Pending != nil {
		a.stats.Discarded++
	}
	obj.Generation++
	obj.Pending = &pendingQuery{
		Generation: obj.Generation,
		Frame:      a.frame,
		DueFrame:   a.frame + a.cfg.LatencyFrames,
	}
	a.budgetUsed++
	a.stats.Issued++
	return QueryTicket{
		ID:         id,
		Generation: obj.Generation,
		Frame:      a.frame,
		DueFrame:   a.frame + a.cfg.LatencyFrames,
	}, nil
}

// Readback applies one delayed query result.
func (a *OcclusionQueryArbiter) Readback(result QueryResult) (ReadbackOutcome, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	obj, ok := a.objects[result.ID]
	if !ok || obj.Pending == nil || obj.Pending.Generation != result.Generation || obj.Generation != result.Generation {
		a.stats.Discarded++
		return ReadbackOutcome{}, ErrStaleResult
	}
	if result.Samples < 0 {
		return ReadbackOutcome{}, ErrBadResult
	}
	pending := obj.Pending
	if a.frame < pending.DueFrame {
		return ReadbackOutcome{}, ErrResultTooEarly
	}
	obj.Pending = nil
	a.stats.Retired++
	outcome := ReadbackOutcome{
		ID:         result.ID,
		Generation: result.Generation,
		Samples:    result.Samples,
	}
	if result.Samples > 0 {
		outcome.Changed = !obj.Visible
		obj.Visible = true
		obj.Samples = result.Samples
		obj.MissStreak = 0
	} else {
		obj.MissStreak++
		threshold := a.cfg.HideThreshold
		if threshold <= 0 {
			threshold = 1
		}
		if obj.MissStreak >= threshold && obj.Visible {
			obj.Visible = false
			outcome.Changed = true
		}
	}
	if outcome.Changed {
		if obj.Visible {
			a.stats.Visible++
			a.stats.Hidden--
		} else {
			a.stats.Visible--
			a.stats.Hidden++
		}
	}
	outcome.Visible = obj.Visible
	outcome.MissStreak = obj.MissStreak
	return outcome, nil
}

// Visibility returns the current visibility snapshot of one object.
func (a *OcclusionQueryArbiter) Visibility(id string) (Visibility, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	obj, ok := a.objects[id]
	if !ok {
		return Visibility{}, false
	}
	return Visibility{
		ID:         id,
		Visible:    obj.Visible,
		Samples:    obj.Samples,
		MissStreak: obj.MissStreak,
		Generation: obj.Generation,
		Pending:    obj.Pending != nil,
	}, true
}

// VisibleSet returns the ids of all currently visible objects in ascending
// order.
func (a *OcclusionQueryArbiter) VisibleSet() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	ids := make([]string, 0, len(a.objects))
	for id, obj := range a.objects {
		if obj.Visible {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

// Pending returns the ids of all objects with an in-flight query in
// ascending order.
func (a *OcclusionQueryArbiter) Pending() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	ids := make([]string, 0, len(a.objects))
	for id, obj := range a.objects {
		if obj.Pending != nil {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

// Frame returns the current frame number.
func (a *OcclusionQueryArbiter) Frame() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.frame
}

// Stats reports the accumulated arbiter counters.
func (a *OcclusionQueryArbiter) Stats() ArbiterStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stats
}

const snapshotMagic = "occlusion-query-arbiter/v1"

type snapshotObject struct {
	Generation uint64        `json:"generation"`
	Visible    bool          `json:"visible"`
	Samples    int           `json:"samples"`
	MissStreak int           `json:"missStreak"`
	Pending    *pendingQuery `json:"pending,omitempty"`
}

type snapshot struct {
	Magic        string                    `json:"magic"`
	Config       QueryConfig               `json:"config"`
	Frame        int                       `json:"frame"`
	FrameStarted bool                      `json:"frameStarted"`
	BudgetUsed   int                       `json:"budgetUsed"`
	Stats        ArbiterStats              `json:"stats"`
	Objects      map[string]snapshotObject `json:"objects"`
	Known        []string                  `json:"known"`
}

// Snapshot exports the registration table, generations, in-flight records,
// visibility state, frame number, frame budget usage, configuration and
// counters.
func (a *OcclusionQueryArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	snap := snapshot{
		Magic:        snapshotMagic,
		Config:       a.cfg,
		Frame:        a.frame,
		FrameStarted: a.frameStarted,
		BudgetUsed:   a.budgetUsed,
		Stats:        a.stats,
		Objects:      make(map[string]snapshotObject, len(a.objects)),
		Known:        make([]string, 0, len(a.known)),
	}
	for id, obj := range a.objects {
		entry := snapshotObject{
			Generation: obj.Generation,
			Visible:    obj.Visible,
			Samples:    obj.Samples,
			MissStreak: obj.MissStreak,
		}
		if obj.Pending != nil {
			pending := *obj.Pending
			entry.Pending = &pending
		}
		snap.Objects[id] = entry
	}
	for id := range a.known {
		snap.Known = append(snap.Known, id)
	}
	sort.Strings(snap.Known)
	return json.Marshal(snap)
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *OcclusionQueryArbiter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snap snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Magic != snapshotMagic || snap.Objects == nil {
		return ErrBadSnapshot
	}
	objects := make(map[string]*objectState, len(snap.Objects))
	for id, entry := range snap.Objects {
		obj := &objectState{
			Generation: entry.Generation,
			Visible:    entry.Visible,
			Samples:    entry.Samples,
			MissStreak: entry.MissStreak,
		}
		if entry.Pending != nil {
			pending := *entry.Pending
			obj.Pending = &pending
		}
		objects[id] = obj
	}
	known := make(map[string]bool, len(snap.Known)+len(objects))
	for _, id := range snap.Known {
		known[id] = true
	}
	for id := range objects {
		known[id] = true
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg = snap.Config
	a.frame = snap.Frame
	a.frameStarted = snap.FrameStarted
	a.budgetUsed = snap.BudgetUsed
	a.stats = snap.Stats
	a.objects = objects
	a.known = known
	return nil
}
