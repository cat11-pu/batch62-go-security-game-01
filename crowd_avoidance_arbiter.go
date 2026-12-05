package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Errors reported while registering units, submitting orders and advancing
// crowd frames.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrEntityExists   = errors.New("unit already registered")
	ErrEntityNotFound = errors.New("unit not found")
	ErrFrameOrder     = errors.New("frame order violation")
	ErrNotResolved    = errors.New("frame not resolved")
	ErrBadSnapshot    = errors.New("malformed crowd snapshot")
)

// CrowdConfig carries the per-frame budgets used by the arbiter. A
// non-positive pair or request budget means no bound.
type CrowdConfig struct {
	MaxPairsPerFrame    int
	MaxRequestsPerFrame int
	MaxStep             int
	DeadlockFrames      int
	SeparationGap       int
	ContactRange        int
}

// CrowdEntity is one unit that can request displacement.
type CrowdEntity struct {
	ID    string
	Power int
	X     int
	Y     int
}

// CrowdPoint is a persisted grid position.
type CrowdPoint struct {
	X int
	Y int
}

// CrowdRequest is one displacement order for one frame.
type CrowdRequest struct {
	Frame    int
	EntityID string
	DX       int
	DY       int
}

// CrowdMove is the resolved displacement of one unit in one frame.
type CrowdMove struct {
	EntityID string
	DX       int
	DY       int
	Halted   bool
	Forced   bool
	Deferred bool
}

// FrameOutcome reports the resolved moves of one frame.
type FrameOutcome struct {
	Frame         int
	Moves         []CrowdMove
	Deferred      int
	Halted        int
	Forced        int
	PairsExamined int
}

// CrowdStats reports registered units and aggregated frame counters.
type CrowdStats struct {
	Entities          int
	ResolvedFrames    int
	CommittedFrames   int
	TotalMoves        int
	HaltedMoves       int
	ForcedSeparations int
	PendingRequests   int
}

const (
	crowdSnapshotMagic   = "gsb-batch62-go-game-dev-06-crowd-avoidance"
	crowdSnapshotVersion = 1
)

type crowdUnit struct {
	entity   CrowdEntity
	position CrowdPoint
	deadlock int
}

type queuedRequest struct {
	Request  CrowdRequest `json:"request"`
	Sequence uint64       `json:"sequence"`
}

type resolvedFrame struct {
	frame    int
	outcome  FrameOutcome
	deferred []queuedRequest
}

type snapshotUnit struct {
	Entity   CrowdEntity `json:"entity"`
	Position CrowdPoint  `json:"position"`
	Deadlock int         `json:"deadlock"`
}

type snapshotResolution struct {
	Frame    int             `json:"frame"`
	Outcome  FrameOutcome    `json:"outcome"`
	Deferred []queuedRequest `json:"deferred"`
}

type crowdSnapshot struct {
	Magic               string              `json:"magic"`
	Version             int                 `json:"version"`
	Config              CrowdConfig         `json:"config"`
	CommittedFrame      int                 `json:"committed_frame"`
	NextRequestSequence uint64              `json:"next_request_sequence"`
	Units               []snapshotUnit      `json:"units"`
	Requests            []queuedRequest     `json:"requests"`
	Pending             *snapshotResolution `json:"pending,omitempty"`
	ResolvedFrames      int                 `json:"resolved_frames"`
	CommittedFrames     int                 `json:"committed_frames"`
	TotalMoves          int                 `json:"total_moves"`
	HaltedMoves         int                 `json:"halted_moves"`
	ForcedSeparations   int                 `json:"forced_separations"`
}

// CrowdAvoidanceArbiter owns units, per-frame orders and the avoidance
// arbitration between neighbouring units.
type CrowdAvoidanceArbiter struct {
	cfg                 CrowdConfig
	mu                  sync.Mutex
	units               map[string]*crowdUnit
	requests            map[int]map[string]queuedRequest
	nextRequestSequence uint64
	committedFrame      int
	pending             *resolvedFrame
	resolvedFrames      int
	committedFrames     int
	totalMoves          int
	haltedMoves         int
	forcedSeparations   int
}

// NewCrowdAvoidanceArbiter builds an empty arbiter with the given budgets.
func NewCrowdAvoidanceArbiter(cfg CrowdConfig) *CrowdAvoidanceArbiter {
	return &CrowdAvoidanceArbiter{
		cfg:      cfg,
		units:    make(map[string]*crowdUnit),
		requests: make(map[int]map[string]queuedRequest),
	}
}

// Config returns the budgets the arbiter was built with.
func (a *CrowdAvoidanceArbiter) Config() CrowdConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// Register adds one unit at its starting position.
func (a *CrowdAvoidanceArbiter) Register(entity CrowdEntity) error {
	if !validCrowdID(entity.ID) {
		return ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if _, exists := a.units[entity.ID]; exists {
		return ErrEntityExists
	}

	a.units[entity.ID] = &crowdUnit{
		entity:   entity,
		position: CrowdPoint{X: entity.X, Y: entity.Y},
	}
	return nil
}

// Remove deletes one unit and drops its pending orders.
func (a *CrowdAvoidanceArbiter) Remove(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if _, exists := a.units[id]; !exists {
		return ErrEntityNotFound
	}

	delete(a.units, id)
	for frame, orders := range a.requests {
		delete(orders, id)
		if len(orders) == 0 {
			delete(a.requests, frame)
		}
	}
	return nil
}

// Submit records one displacement order. Orders for the same unit and frame
// keep only the first accepted displacement.
func (a *CrowdAvoidanceArbiter) Submit(req CrowdRequest) error {
	if !validCrowdID(req.EntityID) {
		return ErrInvalidRequest
	}
	if req.Frame <= 0 {
		return ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if _, exists := a.units[req.EntityID]; !exists {
		return ErrEntityNotFound
	}
	if req.Frame <= a.committedFrame {
		return ErrFrameOrder
	}
	if a.pending != nil && req.Frame == a.pending.frame {
		if _, exists := a.requests[req.Frame][req.EntityID]; exists {
			return nil
		}
		return ErrFrameOrder
	}

	orders, exists := a.requests[req.Frame]
	if !exists {
		orders = make(map[string]queuedRequest)
		a.requests[req.Frame] = orders
	}
	if _, exists := orders[req.EntityID]; exists {
		return nil
	}

	a.nextRequestSequence++
	orders[req.EntityID] = queuedRequest{
		Request:  req,
		Sequence: a.nextRequestSequence,
	}
	return nil
}

// Resolve computes the expected displacement of every requested unit for one
// frame without changing persisted positions.
func (a *CrowdAvoidanceArbiter) Resolve(frame int) (FrameOutcome, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.pending != nil && a.pending.frame == frame {
		return cloneFrameOutcome(a.pending.outcome), nil
	}
	if frame != a.committedFrame+1 {
		return FrameOutcome{}, ErrFrameOrder
	}

	outcome, resolved := a.resolveFrameLocked(frame)
	a.pending = resolved
	a.resolvedFrames++
	return cloneFrameOutcome(outcome), nil
}

// Commit applies the resolved outcome of one frame to persisted positions.
func (a *CrowdAvoidanceArbiter) Commit(frame int) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.pending == nil || a.pending.frame != frame {
		if frame <= a.committedFrame {
			return ErrFrameOrder
		}
		return ErrNotResolved
	}

	resolved := a.pending
	for _, move := range resolved.outcome.Moves {
		unit, exists := a.units[move.EntityID]
		if !exists || move.Deferred {
			continue
		}

		unit.position.X += move.DX
		unit.position.Y += move.DY
		a.totalMoves++

		switch {
		case move.Forced:
			unit.deadlock = 0
			a.forcedSeparations++
		case move.Halted:
			unit.deadlock++
			a.haltedMoves++
		case move.DX != 0 || move.DY != 0:
			unit.deadlock = 0
		}
	}

	delete(a.requests, frame)
	for _, queued := range resolved.deferred {
		entityID := queued.Request.EntityID
		if _, exists := a.units[entityID]; !exists {
			continue
		}

		nextFrame := frame + 1
		orders := a.requests[nextFrame]
		if orders == nil {
			orders = make(map[string]queuedRequest)
			a.requests[nextFrame] = orders
		}
		existing, exists := orders[entityID]
		if !exists || queued.Sequence < existing.Sequence {
			orders[entityID] = queued
		}
	}

	a.committedFrame = frame
	a.committedFrames++
	a.pending = nil
	return nil
}

// Position returns the persisted position of one unit.
func (a *CrowdAvoidanceArbiter) Position(id string) (CrowdPoint, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	unit, exists := a.units[id]
	if !exists {
		return CrowdPoint{}, false
	}
	return unit.position, true
}

// Entity returns the registered unit without its live position.
func (a *CrowdAvoidanceArbiter) Entity(id string) (CrowdEntity, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	unit, exists := a.units[id]
	if !exists {
		return CrowdEntity{}, false
	}
	return unit.entity, true
}

// Pending reports how many orders wait for one frame.
func (a *CrowdAvoidanceArbiter) Pending(frame int) int {
	a.mu.Lock()
	defer a.mu.Unlock()

	return len(a.requests[frame])
}

// Stats reports registered units and aggregated frame counters.
func (a *CrowdAvoidanceArbiter) Stats() CrowdStats {
	a.mu.Lock()
	defer a.mu.Unlock()

	pendingRequests := 0
	for _, orders := range a.requests {
		pendingRequests += len(orders)
	}

	return CrowdStats{
		Entities:          len(a.units),
		ResolvedFrames:    a.resolvedFrames,
		CommittedFrames:   a.committedFrames,
		TotalMoves:        a.totalMoves,
		HaltedMoves:       a.haltedMoves,
		ForcedSeparations: a.forcedSeparations,
		PendingRequests:   pendingRequests,
	}
}

// Snapshot exports units, pending orders, frame cursor and deadlock counters.
func (a *CrowdAvoidanceArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	payload := crowdSnapshot{
		Magic:               crowdSnapshotMagic,
		Version:             crowdSnapshotVersion,
		Config:              a.cfg,
		CommittedFrame:      a.committedFrame,
		NextRequestSequence: a.nextRequestSequence,
		Units:               make([]snapshotUnit, 0, len(a.units)),
		Requests:            make([]queuedRequest, 0),
		ResolvedFrames:      a.resolvedFrames,
		CommittedFrames:     a.committedFrames,
		TotalMoves:          a.totalMoves,
		HaltedMoves:         a.haltedMoves,
		ForcedSeparations:   a.forcedSeparations,
	}

	for _, id := range sortedCrowdIDs(a.units) {
		unit := a.units[id]
		payload.Units = append(payload.Units, snapshotUnit{
			Entity:   unit.entity,
			Position: unit.position,
			Deadlock: unit.deadlock,
		})
	}

	for _, frame := range sortedFrameKeys(a.requests) {
		for _, id := range sortedQueuedIDs(a.requests[frame]) {
			payload.Requests = append(payload.Requests, a.requests[frame][id])
		}
	}

	if a.pending != nil {
		payload.Pending = &snapshotResolution{
			Frame:    a.pending.frame,
			Outcome:  cloneFrameOutcome(a.pending.outcome),
			Deferred: append([]queuedRequest(nil), a.pending.deferred...),
		}
	}

	return json.Marshal(payload)
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *CrowdAvoidanceArbiter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var payload crowdSnapshot
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Magic != crowdSnapshotMagic || payload.Version != crowdSnapshotVersion {
		return ErrBadSnapshot
	}
	if err := validateCrowdSnapshot(payload); err != nil {
		return ErrBadSnapshot
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	units := make(map[string]*crowdUnit, len(payload.Units))
	for _, item := range payload.Units {
		units[item.Entity.ID] = &crowdUnit{
			entity:   item.Entity,
			position: item.Position,
			deadlock: item.Deadlock,
		}
	}

	requests := make(map[int]map[string]queuedRequest)
	for _, queued := range payload.Requests {
		frame := queued.Request.Frame
		orders := requests[frame]
		if orders == nil {
			orders = make(map[string]queuedRequest)
			requests[frame] = orders
		}
		orders[queued.Request.EntityID] = queued
	}

	var pending *resolvedFrame
	if payload.Pending != nil {
		outcome := payload.Pending.Outcome
		if outcome.Moves == nil {
			outcome.Moves = make([]CrowdMove, 0)
		}
		deferred := append([]queuedRequest(nil), payload.Pending.Deferred...)
		pending = &resolvedFrame{
			frame:    payload.Pending.Frame,
			outcome:  outcome,
			deferred: deferred,
		}
	}

	a.cfg = payload.Config
	a.units = units
	a.requests = requests
	a.nextRequestSequence = payload.NextRequestSequence
	a.committedFrame = payload.CommittedFrame
	a.pending = pending
	a.resolvedFrames = payload.ResolvedFrames
	a.committedFrames = payload.CommittedFrames
	a.totalMoves = payload.TotalMoves
	a.haltedMoves = payload.HaltedMoves
	a.forcedSeparations = payload.ForcedSeparations
	return nil
}

func (a *CrowdAvoidanceArbiter) resolveFrameLocked(frame int) (FrameOutcome, *resolvedFrame) {
	orders := a.requests[frame]
	requestIDs := sortedQueuedIDs(orders)

	selectedIDs := requestIDs
	deferredSet := make(map[string]bool)
	if a.cfg.MaxRequestsPerFrame > 0 && len(requestIDs) > a.cfg.MaxRequestsPerFrame {
		selectedIDs = requestIDs[:a.cfg.MaxRequestsPerFrame]
		for _, id := range requestIDs[a.cfg.MaxRequestsPerFrame:] {
			deferredSet[id] = true
		}
	}

	desired := make(map[string]CrowdMove, len(selectedIDs))
	for _, id := range selectedIDs {
		req := orders[id].Request
		desired[id] = CrowdMove{
			EntityID: id,
			DX:       clampCrowdStep(req.DX, a.cfg.MaxStep),
			DY:       clampCrowdStep(req.DY, a.cfg.MaxStep),
		}
	}

	unitIDs := sortedCrowdIDs(a.units)
	pairsExamined := 0
	yielding := make(map[string]bool)
	pairBudget := a.cfg.MaxPairsPerFrame
	budgetExhausted := false

	for _, requesterID := range selectedIDs {
		if budgetExhausted {
			break
		}

		requester := a.units[requesterID]
		planned := desired[requesterID]
		target := CrowdPoint{
			X: requester.position.X + planned.DX,
			Y: requester.position.Y + planned.DY,
		}

		for _, blockerID := range unitIDs {
			if requesterID == blockerID {
				continue
			}
			if pairBudget > 0 && pairsExamined >= pairBudget {
				budgetExhausted = true
				break
			}

			pairsExamined++
			blocker := a.units[blockerID]
			if chebyshevDistance(target, blocker.position) > a.cfg.ContactRange {
				continue
			}
			if a.requesterYields(requesterID, blockerID) {
				yielding[requesterID] = true
			}
		}
	}

	moves := make([]CrowdMove, 0, len(requestIDs))
	deferred := make([]queuedRequest, 0, len(deferredSet))
	for _, id := range requestIDs {
		if deferredSet[id] {
			moves = append(moves, CrowdMove{EntityID: id, Deferred: true})
			deferred = append(deferred, orders[id])
			continue
		}

		move := desired[id]
		if yielding[id] {
			streak := a.units[id].deadlock
			if a.cfg.DeadlockFrames > 0 && streak+1 >= a.cfg.DeadlockFrames {
				separation := a.separationVectorLocked(id)
				move.DX = clampCrowdStep(separation.X, a.cfg.MaxStep)
				move.DY = clampCrowdStep(separation.Y, a.cfg.MaxStep)
				move.Forced = true
			} else {
				move.DX = 0
				move.DY = 0
				move.Halted = true
			}
		}
		moves = append(moves, move)
	}

	outcome := FrameOutcome{
		Frame:         frame,
		Moves:         moves,
		PairsExamined: pairsExamined,
	}
	for _, move := range moves {
		if move.Halted {
			outcome.Halted++
		}
		if move.Forced {
			outcome.Forced++
		}
		if move.Deferred {
			outcome.Deferred++
		}
	}

	return outcome, &resolvedFrame{
		frame:    frame,
		outcome:  outcome,
		deferred: deferred,
	}
}

func (a *CrowdAvoidanceArbiter) requesterYields(requesterID, blockerID string) bool {
	requesterPower := a.units[requesterID].entity.Power
	blockerPower := a.units[blockerID].entity.Power
	if blockerPower > requesterPower {
		return true
	}
	if requesterPower > blockerPower {
		return false
	}
	return requesterID > blockerID
}

func (a *CrowdAvoidanceArbiter) separationVectorLocked(id string) CrowdPoint {
	self := a.units[id].position
	gap := a.cfg.SeparationGap
	if gap < 0 {
		gap = -gap
	}

	bestID := ""
	bestChebyshev := 0
	bestManhattan := 0
	bestDX := 0
	bestDY := 0
	for _, blockerID := range sortedCrowdIDs(a.units) {
		if blockerID == id {
			continue
		}
		blocker := a.units[blockerID].position
		dx := self.X - blocker.X
		dy := self.Y - blocker.Y
		chebyshev := absInt(dx)
		if absInt(dy) > chebyshev {
			chebyshev = absInt(dy)
		}
		manhattan := absInt(dx) + absInt(dy)

		if bestID != "" {
			if chebyshev > bestChebyshev ||
				(chebyshev == bestChebyshev && manhattan > bestManhattan) ||
				(chebyshev == bestChebyshev && manhattan == bestManhattan && blockerID >= bestID) {
				continue
			}
		}
		bestID = blockerID
		bestChebyshev = chebyshev
		bestManhattan = manhattan
		bestDX = dx
		bestDY = dy
	}

	if bestID == "" || (bestDX == 0 && bestDY == 0) {
		return CrowdPoint{X: -gap}
	}
	if absInt(bestDX) >= absInt(bestDY) {
		if bestDX > 0 {
			return CrowdPoint{X: gap}
		}
		if bestDX < 0 {
			return CrowdPoint{X: -gap}
		}
	}
	if bestDY > 0 {
		return CrowdPoint{Y: gap}
	}
	return CrowdPoint{Y: -gap}
}

func validCrowdID(id string) bool {
	return strings.TrimSpace(id) != ""
}

func clampCrowdStep(value, limit int) int {
	if limit <= 0 {
		return 0
	}
	if value > limit {
		return limit
	}
	if value < -limit {
		return -limit
	}
	return value
}

func chebyshevDistance(a, b CrowdPoint) int {
	dx := absInt(a.X - b.X)
	dy := absInt(a.Y - b.Y)
	if dx > dy {
		return dx
	}
	return dy
}

func absInt(value int) int {
	if value < 0 {
		return -value
	}
	return value
}

func sortedCrowdIDs(units map[string]*crowdUnit) []string {
	ids := make([]string, 0, len(units))
	for id := range units {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func sortedQueuedIDs(orders map[string]queuedRequest) []string {
	ids := make([]string, 0, len(orders))
	for id := range orders {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func sortedFrameKeys(requests map[int]map[string]queuedRequest) []int {
	frames := make([]int, 0, len(requests))
	for frame := range requests {
		frames = append(frames, frame)
	}
	sort.Ints(frames)
	return frames
}

func cloneFrameOutcome(outcome FrameOutcome) FrameOutcome {
	clone := outcome
	if outcome.Moves != nil {
		clone.Moves = append(make([]CrowdMove, 0, len(outcome.Moves)), outcome.Moves...)
	}
	return clone
}

func validateCrowdSnapshot(payload crowdSnapshot) error {
	if payload.Magic != crowdSnapshotMagic || payload.Version != crowdSnapshotVersion {
		return ErrBadSnapshot
	}
	if payload.CommittedFrame < 0 || payload.ResolvedFrames < 0 || payload.CommittedFrames < 0 ||
		payload.TotalMoves < 0 || payload.HaltedMoves < 0 || payload.ForcedSeparations < 0 {
		return ErrBadSnapshot
	}

	unitIDs := make(map[string]bool, len(payload.Units))
	for _, unit := range payload.Units {
		if !validCrowdID(unit.Entity.ID) || unitIDs[unit.Entity.ID] || unit.Deadlock < 0 {
			return ErrBadSnapshot
		}
		unitIDs[unit.Entity.ID] = true
	}

	requestKeys := make(map[string]bool)
	for _, queued := range payload.Requests {
		request := queued.Request
		key := strconv.Itoa(request.Frame) + "\x00" + request.EntityID
		if request.Frame <= 0 || !validCrowdID(request.EntityID) ||
			!unitIDs[request.EntityID] || request.Frame <= payload.CommittedFrame || requestKeys[key] {
			return ErrBadSnapshot
		}
		requestKeys[key] = true
	}

	if payload.Pending != nil {
		pending := payload.Pending
		if pending.Frame != payload.CommittedFrame+1 || pending.Outcome.Frame != pending.Frame {
			return ErrBadSnapshot
		}
		seenMoves := make(map[string]bool, len(pending.Outcome.Moves))
		for _, move := range pending.Outcome.Moves {
			if !validCrowdID(move.EntityID) || seenMoves[move.EntityID] {
				return ErrBadSnapshot
			}
			seenMoves[move.EntityID] = true
		}
		for _, queued := range pending.Deferred {
			if queued.Request.Frame != pending.Frame || !validCrowdID(queued.Request.EntityID) {
				return ErrBadSnapshot
			}
		}
	}
	return nil
}
