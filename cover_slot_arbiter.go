package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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
	Spec      CoverSpec          `json:"spec"`
	Destroyed bool               `json:"destroyed"`
	Occupants []*occupancyRecord `json:"occupants"`
}

type coverSnapshot struct {
	Covers    map[string]*coverRecord `json:"covers"`
	LastSeq   map[string]int64        `json:"last_seq"`
	Stats     CoverStats              `json:"stats"`
	LastFrame int64                   `json:"last_frame"`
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

// occupancyView projects an internal record into the public Occupancy value.
func occupancyView(rec *occupancyRecord) Occupancy {
	return Occupancy{
		EntityID:   rec.EntityID,
		CoverID:    rec.CoverID,
		Direction:  rec.Direction,
		Leaning:    rec.Leaning,
		EntryFrame: rec.EntryFrame,
		EntrySeq:   rec.EntrySeq,
	}
}

// sortedOccupantRecords returns a copy of the occupant pointers ordered by
// entry frame, request sequence and entity identifier. The ordering is stable
// so occupants that share the full key keep their insertion order.
func sortedOccupantRecords(recs []*occupancyRecord) []*occupancyRecord {
	ordered := append([]*occupancyRecord(nil), recs...)
	sort.SliceStable(ordered, func(i, j int) bool {
		left, right := ordered[i], ordered[j]
		if left.EntryFrame != right.EntryFrame {
			return left.EntryFrame < right.EntryFrame
		}
		if left.EntrySeq != right.EntrySeq {
			return left.EntrySeq < right.EntrySeq
		}
		return left.EntityID < right.EntityID
	})
	return ordered
}

// allowsDirection reports whether the cover accepts the requested approach
// direction using exact identifier matching.
func allowsDirection(directions []string, direction string) bool {
	for _, allowed := range directions {
		if allowed == direction {
			return true
		}
	}
	return false
}

func absInt(value int) int {
	if value < 0 {
		return -value
	}
	return value
}

// RegisterCover registers one cover point. Invalid shapes and budget overruns
// are rejected without touching the existing cover set.
func (a *CoverSlotArbiter) RegisterCover(spec CoverSpec) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if strings.TrimSpace(spec.CoverID) == "" {
		return ErrInvalidCover
	}
	if spec.Slots <= 0 {
		return ErrInvalidCover
	}
	if spec.Position < 0 {
		return ErrInvalidCover
	}
	if len(spec.Directions) == 0 {
		return ErrInvalidCover
	}
	if _, exists := a.covers[spec.CoverID]; exists {
		return ErrCoverExists
	}
	if a.cfg.MaxSlotsPerCover > 0 && spec.Slots > a.cfg.MaxSlotsPerCover {
		return ErrCoverBudget
	}
	if a.cfg.MaxCovers > 0 && len(a.covers) >= a.cfg.MaxCovers {
		return ErrCoverBudget
	}

	directions := append([]string(nil), spec.Directions...)
	a.covers[spec.CoverID] = &coverRecord{
		Spec: CoverSpec{
			CoverID:    spec.CoverID,
			Position:   spec.Position,
			Slots:      spec.Slots,
			Directions: directions,
		},
		Occupants: []*occupancyRecord{},
	}
	return nil
}

// removeOccupantLocked detaches one entity from a cover's occupant list.
func (a *CoverSlotArbiter) removeOccupantLocked(cov *coverRecord, entityID string) {
	for index, rec := range cov.Occupants {
		if rec.EntityID == entityID {
			cov.Occupants = append(cov.Occupants[:index], cov.Occupants[index+1:]...)
			return
		}
	}
}

// chooseEjectionCoverLocked picks the nearest usable cover for an ejected
// occupant: not destroyed, with a free slot, accepting the direction and
// within the search range. Equal distances break by cover identifier ascending.
func (a *CoverSlotArbiter) chooseEjectionCoverLocked(from *coverRecord, rec *occupancyRecord) *coverRecord {
	var best *coverRecord
	bestID := ""
	bestDistance := 0
	for coverID, cov := range a.covers {
		if cov == from || cov.Destroyed {
			continue
		}
		if len(cov.Occupants) >= cov.Spec.Slots {
			continue
		}
		if !allowsDirection(cov.Spec.Directions, rec.Direction) {
			continue
		}
		distance := absInt(cov.Spec.Position - from.Spec.Position)
		if a.cfg.EjectSearchRange > 0 && distance > a.cfg.EjectSearchRange {
			continue
		}
		if best == nil || distance < bestDistance || (distance == bestDistance && coverID < bestID) {
			best = cov
			bestID = coverID
			bestDistance = distance
		}
	}
	return best
}

// DestroyCover marks a cover destroyed and ejects its occupants in entry order.
// Repeated destruction of the same cover is a successful no-op.
func (a *CoverSlotArbiter) DestroyCover(coverID string, frame int64) ([]Ejection, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	cov, ok := a.covers[coverID]
	if !ok {
		return nil, ErrCoverNotFound
	}
	if cov.Destroyed {
		return []Ejection{}, nil
	}

	popped := sortedOccupantRecords(cov.Occupants)
	cov.Destroyed = true
	cov.Occupants = []*occupancyRecord{}

	ejections := make([]Ejection, 0, len(popped))
	for _, rec := range popped {
		rec.Leaning = false
		delete(a.byEntity, rec.EntityID)
		a.stats.Ejected++

		ejection := Ejection{EntityID: rec.EntityID, FromCover: coverID}
		destination := a.chooseEjectionCoverLocked(cov, rec)
		if destination == nil {
			ejection.Uncovered = true
		} else {
			rec.CoverID = destination.Spec.CoverID
			rec.EntryFrame = frame
			destination.Occupants = append(destination.Occupants, rec)
			a.byEntity[rec.EntityID] = rec
			ejection.ToCover = destination.Spec.CoverID
		}
		ejections = append(ejections, ejection)
	}

	if frame > a.lastFrame {
		a.lastFrame = frame
	}
	return ejections, nil
}

// applyRequest runs one slot request while the mutex is held. Every rejected
// request advances the cumulative rejection counter but never consumes the
// entity's sequence number or changes occupancy.
func (a *CoverSlotArbiter) applyRequest(req CoverRequest) (Occupancy, error) {
	if req.EntityID == "" || req.CoverID == "" || req.Direction == "" {
		a.stats.Rejected++
		return Occupancy{}, ErrInvalidRequest
	}
	if req.Frame < a.lastFrame {
		a.stats.Rejected++
		return Occupancy{}, ErrFrameOrder
	}
	if req.Frame > a.lastFrame {
		a.lastFrame = req.Frame
	}

	cov, ok := a.covers[req.CoverID]
	if !ok {
		a.stats.Rejected++
		return Occupancy{}, ErrCoverNotFound
	}
	if cov.Destroyed {
		a.stats.Rejected++
		return Occupancy{}, ErrCoverDestroyed
	}
	if !allowsDirection(cov.Spec.Directions, req.Direction) {
		a.stats.Rejected++
		return Occupancy{}, ErrInvalidDirection
	}

	current, occupying := a.byEntity[req.EntityID]
	if occupying && current.CoverID == req.CoverID {
		// Idempotent retry of the slot the entity already holds: return the
		// original occupancy without counting a second slot.
		return occupancyView(current), nil
	}

	if req.Seq <= a.lastSeq[req.EntityID] {
		a.stats.Rejected++
		return Occupancy{}, ErrSeqOrder
	}

	// Moving to another cover releases the old slot first. If the target is
	// full the old slot is not retained, so the entity ends up uncovered.
	if occupying {
		if oldCover := a.covers[current.CoverID]; oldCover != nil {
			a.removeOccupantLocked(oldCover, req.EntityID)
		}
		delete(a.byEntity, req.EntityID)
	}

	if len(cov.Occupants) >= cov.Spec.Slots {
		a.stats.Rejected++
		return Occupancy{}, ErrCoverFull
	}

	rec := &occupancyRecord{
		EntityID:   req.EntityID,
		CoverID:    req.CoverID,
		Direction:  req.Direction,
		Leaning:    false,
		EntryFrame: req.Frame,
		EntrySeq:   req.Seq,
	}
	cov.Occupants = append(cov.Occupants, rec)
	a.byEntity[req.EntityID] = rec
	a.lastSeq[req.EntityID] = req.Seq
	return occupancyView(rec), nil
}

// RequestSlot asks for a slot in one cover.
func (a *CoverSlotArbiter) RequestSlot(req CoverRequest) (Occupancy, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.applyRequest(req)
}

// SubmitFrame processes a batch of requests for one frame. Requests are ordered
// by frame and then entity identifier so the outcome is independent of the
// order in which the caller supplied them; results are returned in that same
// deterministic order.
func (a *CoverSlotArbiter) SubmitFrame(frame int64, reqs []CoverRequest) ([]CoverResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if frame < a.lastFrame {
		return nil, ErrFrameOrder
	}
	if frame > a.lastFrame {
		a.lastFrame = frame
	}

	ordered := append([]CoverRequest(nil), reqs...)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].Frame != ordered[j].Frame {
			return ordered[i].Frame < ordered[j].Frame
		}
		return ordered[i].EntityID < ordered[j].EntityID
	})

	results := make([]CoverResult, 0, len(ordered))
	for _, req := range ordered {
		occupancy, err := a.applyRequest(req)
		results = append(results, CoverResult{
			Request:   req,
			Occupancy: occupancy,
			Err:       err,
		})
	}
	return results, nil
}

// Leave releases the slot held by one entity. The leave frame must not precede
// the frame at which the entity entered the cover.
func (a *CoverSlotArbiter) Leave(entityID string, frame int64) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	rec, ok := a.byEntity[entityID]
	if !ok {
		return ErrNotOccupying
	}
	if frame < rec.EntryFrame {
		return ErrFrameOrder
	}

	if cov := a.covers[rec.CoverID]; cov != nil {
		a.removeOccupantLocked(cov, entityID)
	}
	delete(a.byEntity, entityID)

	if frame > a.lastFrame {
		a.lastFrame = frame
	}
	return nil
}

// Lean changes the exposed marker of an occupying entity without releasing its
// slot or changing its entry order. Setting the same state repeatedly is a
// successful no-op.
func (a *CoverSlotArbiter) Lean(entityID string, frame int64, leaning bool) (Occupancy, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	rec, ok := a.byEntity[entityID]
	if !ok {
		return Occupancy{}, ErrNotOccupying
	}
	rec.Leaning = leaning
	if frame > a.lastFrame {
		a.lastFrame = frame
	}
	return occupancyView(rec), nil
}

// Occupant returns one cover with its occupants in entry order.
func (a *CoverSlotArbiter) Occupant(coverID string) (CoverState, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	cov, ok := a.covers[coverID]
	if !ok {
		return CoverState{}, false
	}
	ordered := sortedOccupantRecords(cov.Occupants)
	occupants := make([]Occupancy, 0, len(ordered))
	for _, rec := range ordered {
		occupants = append(occupants, occupancyView(rec))
	}
	return CoverState{
		CoverID:   cov.Spec.CoverID,
		Position:  cov.Spec.Position,
		Slots:     cov.Spec.Slots,
		Destroyed: cov.Destroyed,
		Occupants: occupants,
	}, true
}

// EntityState returns the slot currently held by one entity.
func (a *CoverSlotArbiter) EntityState(entityID string) (Occupancy, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	rec, ok := a.byEntity[entityID]
	if !ok {
		return Occupancy{}, false
	}
	return occupancyView(rec), true
}

// Stats reports current occupancy and cumulative counters.
func (a *CoverSlotArbiter) Stats() CoverStats {
	a.mu.Lock()
	defer a.mu.Unlock()

	leaning := 0
	for _, rec := range a.byEntity {
		if rec.Leaning {
			leaning++
		}
	}
	return CoverStats{
		Covers:   len(a.covers),
		Occupied: len(a.byEntity),
		Leaning:  leaning,
		Ejected:  a.stats.Ejected,
		Rejected: a.stats.Rejected,
	}
}

// Snapshot exports covers, occupants, request sequences and frame state.
func (a *CoverSlotArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	leaning := 0
	for _, rec := range a.byEntity {
		if rec.Leaning {
			leaning++
		}
	}
	snapshot := coverSnapshot{
		Covers:  a.covers,
		LastSeq: a.lastSeq,
		Stats: CoverStats{
			Covers:   len(a.covers),
			Occupied: len(a.byEntity),
			Leaning:  leaning,
			Ejected:  a.stats.Ejected,
			Rejected: a.stats.Rejected,
		},
		LastFrame: a.lastFrame,
	}
	return json.Marshal(&snapshot)
}

// validateSnapshot checks that a decoded snapshot is internally consistent.
func validateSnapshot(snapshot *coverSnapshot) error {
	for coverID, cov := range snapshot.Covers {
		if cov == nil {
			return ErrBadSnapshot
		}
		if strings.TrimSpace(cov.Spec.CoverID) == "" || cov.Spec.CoverID != coverID {
			return ErrBadSnapshot
		}
		if cov.Spec.Slots <= 0 {
			return ErrBadSnapshot
		}
		if cov.Spec.Position < 0 {
			return ErrBadSnapshot
		}
		if len(cov.Spec.Directions) == 0 {
			return ErrBadSnapshot
		}
		seen := make(map[string]struct{}, len(cov.Occupants))
		for _, rec := range cov.Occupants {
			if rec == nil || rec.EntityID == "" || rec.CoverID != coverID {
				return ErrBadSnapshot
			}
			if _, duplicate := seen[rec.EntityID]; duplicate {
				return ErrBadSnapshot
			}
			seen[rec.EntityID] = struct{}{}
		}
	}
	return nil
}

// Restore replaces the whole arbiter state from a snapshot. Any malformed
// payload is rejected with ErrBadSnapshot and leaves the current state intact.
func (a *CoverSlotArbiter) Restore(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return ErrBadSnapshot
	}

	var snapshot coverSnapshot
	if err := json.Unmarshal(trimmed, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(&snapshot); err != nil {
		return ErrBadSnapshot
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	covers := make(map[string]*coverRecord, len(snapshot.Covers))
	byEntity := make(map[string]*occupancyRecord)
	for coverID, cov := range snapshot.Covers {
		if cov.Occupants == nil {
			cov.Occupants = []*occupancyRecord{}
		}
		covers[coverID] = cov
		for _, rec := range cov.Occupants {
			byEntity[rec.EntityID] = rec
		}
	}

	lastSeq := snapshot.LastSeq
	if lastSeq == nil {
		lastSeq = make(map[string]int64)
	}

	a.covers = covers
	a.byEntity = byEntity
	a.lastSeq = lastSeq
	a.lastFrame = snapshot.LastFrame
	a.stats = CoverStats{
		Ejected:  snapshot.Stats.Ejected,
		Rejected: snapshot.Stats.Rejected,
	}
	return nil
}
