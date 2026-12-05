package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering covers and while entering, leaning,
// leaving and destroying them.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrSeqOrder         = errors.New("request sequence order violation")
	ErrInvalidCover     = errors.New("invalid cover")
	ErrCoverExists      = errors.New("cover already exists")
	ErrCoverBudget      = errors.New("cover budget exhausted")
	ErrCoverNotFound    = errors.New("cover not found")
	ErrCoverDestroyed   = errors.New("cover destroyed")
	ErrInvalidDirection = errors.New("direction not allowed by cover")
	ErrCoverFull        = errors.New("cover has no free slot")
	ErrNotOccupying     = errors.New("entity is not occupying a cover")
	ErrFrameOrder       = errors.New("frame order violation")
	ErrBadSnapshot      = errors.New("malformed cover snapshot")
)

// CoverConfig carries the bounds enforced by the arbiter. A non-positive
// limit means that the corresponding bound is not enforced.
type CoverConfig struct {
	MaxSlotsPerCover int
	MaxCovers        int
	EjectSearchRange int
}

// CoverSpec describes one cover point: its stable identifier, its position on
// the battle line, the number of slots and the approach directions that are
// accepted.
type CoverSpec struct {
	CoverID    string
	Position   int
	Slots      int
	Directions []string
}

// CoverRequest is one entity asking for a slot in one cover. Seq is the
// per-entity request sequence; a rejected request must not consume it.
type CoverRequest struct {
	EntityID  string
	CoverID   string
	Direction string
	Frame     int64
	Seq       int64
}

// Occupancy is the current slot held by one entity.
type Occupancy struct {
	EntityID   string
	CoverID    string
	Direction  string
	Leaning    bool
	EntryFrame int64
	EntrySeq   int64
}

// Ejection describes where one occupant of a destroyed cover ended up. An
// occupant that found no free cover is reported with Uncovered set.
type Ejection struct {
	EntityID  string
	FromCover string
	ToCover   string
	Uncovered bool
}

// CoverState is the externally visible state of one cover point.
type CoverState struct {
	CoverID   string
	Position  int
	Slots     int
	Destroyed bool
	Occupants []Occupancy
}

// CoverResult is the outcome of one request submitted inside a frame batch.
type CoverResult struct {
	Request   CoverRequest
	Occupancy Occupancy
	Err       error
}

// CoverStats reports current occupancy and cumulative counters.
type CoverStats struct {
	Covers   int
	Occupied int
	Leaning  int
	Ejected  int
	Rejected int
}

type occupancyRecord struct {
	EntityID   string `json:"entity_id"`
	CoverID    string `json:"cover_id"`
	Direction  string `json:"direction"`
	Leaning    bool   `json:"leaning"`
	EntryFrame int64  `json:"entry_frame"`
	EntrySeq   int64  `json:"entry_seq"`
}

type coverRecord struct {
	Spec      CoverSpec         `json:"spec"`
	Destroyed bool              `json:"destroyed"`
	Occupants []occupancyRecord `json:"occupants"`
}

type coverSnapshot struct {
	Covers    map[string]coverRecord `json:"covers"`
	LastSeq   map[string]int64       `json:"last_seq"`
	Stats     CoverStats             `json:"stats"`
	LastFrame int64                  `json:"last_frame"`
}

// CoverSlotArbiter owns cover points, their slots and the entities currently
// occupying them.
type CoverSlotArbiter struct {
	cfg       CoverConfig
	mu        sync.Mutex
	covers    map[string]*coverRecord
	byEntity  map[string]*occupancyRecord
	lastSeq   map[string]int64
	stats     CoverStats
	lastFrame int64
}

// NewCoverSlotArbiter builds an empty arbiter with the given bounds.
func NewCoverSlotArbiter(cfg CoverConfig) *CoverSlotArbiter {
	return &CoverSlotArbiter{
		cfg:      cfg,
		covers:   make(map[string]*coverRecord),
		byEntity: make(map[string]*occupancyRecord),
		lastSeq:  make(map[string]int64),
	}
}

// Config returns the bounds the arbiter was built with.
func (a *CoverSlotArbiter) Config() CoverConfig {
	return a.cfg
}

// RegisterCover registers one cover point.
func (a *CoverSlotArbiter) RegisterCover(spec CoverSpec) error {
	return errNotImplemented
}

// DestroyCover marks a cover destroyed and ejects its occupants in entry
// order.
func (a *CoverSlotArbiter) DestroyCover(coverID string, frame int64) ([]Ejection, error) {
	return nil, errNotImplemented
}

// RequestSlot asks for a slot in one cover.
func (a *CoverSlotArbiter) RequestSlot(req CoverRequest) (Occupancy, error) {
	return Occupancy{}, errNotImplemented
}

// SubmitFrame processes a batch of requests for one frame in deterministic
// entity order.
func (a *CoverSlotArbiter) SubmitFrame(frame int64, reqs []CoverRequest) ([]CoverResult, error) {
	return nil, errNotImplemented
}

// Leave releases the slot held by one entity.
func (a *CoverSlotArbiter) Leave(entityID string, frame int64) error {
	return errNotImplemented
}

// Lean changes the exposed marker of an occupying entity without releasing
// its slot.
func (a *CoverSlotArbiter) Lean(entityID string, frame int64, leaning bool) (Occupancy, error) {
	return Occupancy{}, errNotImplemented
}

// Occupant returns one cover with its occupants in entry order.
func (a *CoverSlotArbiter) Occupant(coverID string) (CoverState, bool) {
	return CoverState{}, false
}

// EntityState returns the slot currently held by one entity.
func (a *CoverSlotArbiter) EntityState(entityID string) (Occupancy, bool) {
	return Occupancy{}, false
}

// Stats reports current occupancy and cumulative counters.
func (a *CoverSlotArbiter) Stats() CoverStats {
	return CoverStats{}
}

// Snapshot exports covers, occupants, request sequences and frame state.
func (a *CoverSlotArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *CoverSlotArbiter) Restore(data []byte) error {
	return errNotImplemented
}
