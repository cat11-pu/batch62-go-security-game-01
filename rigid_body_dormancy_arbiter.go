package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Errors reported while building contact graphs and advancing rigid frames.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrBodyExists     = errors.New("body already registered")
	ErrBodyNotFound   = errors.New("body not found")
	ErrFrameOrder     = errors.New("frame order violation")
	ErrBadSnapshot    = errors.New("malformed dormancy snapshot")
)

// Body states reported by BodyView.
const (
	BodyActive    = "active"
	BodyCandidate = "candidate"
	BodySleeping  = "sleeping"
)

const (
	snapshotKind    = "gsb/batch62-go-game-dev-07/rigid_body_dormancy_arbiter"
	snapshotVersion = 1
)

// DormancyConfig carries the low-speed window and the wake propagation
// budget. A non-positive wake budget means no bound.
type DormancyConfig struct {
	SleepSpeed         int
	SleepFrames        int
	WakeBudgetPerFrame int
}

// Velocity is the per-frame velocity requested for one body.
type Velocity struct {
	VX int
	VY int
}

// RigidBody is one body in the contact graph.
type RigidBody struct {
	ID string
	X  int
	Y  int
}

// BodyView reports the current state of one body.
type BodyView struct {
	ID             string
	X              int
	Y              int
	State          string
	LowSpeedFrames int
}

// IslandInfo describes one contact-graph island.
type IslandInfo struct {
	MinID    string
	Members  []string
	Sleeping bool
}

// DormancyFrame reports the transitions of one frame.
type DormancyFrame struct {
	Frame   int
	Woken   []string
	Moved   []string
	Slept   []string
	Pending int
}

// DormancyStats reports contact-graph occupancy and transition counters.
type DormancyStats struct {
	Bodies         int
	Contacts       int
	Islands        int
	SleepingBodies int
	PendingWakes   int
	SleepEvents    int
	WakeEvents     int
	Frames         int
}

// bodyState is the mutable record kept for one registered body.
type bodyState struct {
	id             string
	x              int
	y              int
	sleeping       bool
	lowSpeedFrames int
}

// snapshotBody is the persisted form of one body.
type snapshotBody struct {
	ID             string `json:"id"`
	X              int    `json:"x"`
	Y              int    `json:"y"`
	Sleeping       bool   `json:"sleeping"`
	LowSpeedFrames int    `json:"low_speed_frames"`
}

// snapshotEnvelope is the versioned snapshot payload.
type snapshotEnvelope struct {
	Kind        string         `json:"kind"`
	Version     int            `json:"version"`
	Config      DormancyConfig `json:"config"`
	Frame       int            `json:"frame"`
	SleepEvents int            `json:"sleep_events"`
	WakeEvents  int            `json:"wake_events"`
	Bodies      []snapshotBody `json:"bodies"`
	Contacts    [][2]string    `json:"contacts"`
	Pending     []string       `json:"pending"`
}

// RigidBodyDormancyArbiter owns bodies, the contact graph and the island
// dormancy state machine.
type RigidBodyDormancyArbiter struct {
	cfg DormancyConfig
	mu  sync.Mutex

	bodies  map[string]*bodyState
	adj     map[string]map[string]struct{}
	pending map[string]struct{}

	lastFrame   int
	sleepEvents int
	wakeEvents  int
}

// NewRigidBodyDormancyArbiter builds an empty arbiter with the given window
// and propagation budget.
func NewRigidBodyDormancyArbiter(cfg DormancyConfig) *RigidBodyDormancyArbiter {
	return &RigidBodyDormancyArbiter{
		cfg:     cfg,
		bodies:  make(map[string]*bodyState),
		adj:     make(map[string]map[string]struct{}),
		pending: make(map[string]struct{}),
	}
}

// Config returns the window and budget the arbiter was built with.
func (a *RigidBodyDormancyArbiter) Config() DormancyConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

func validIdentifier(id string) bool {
	return strings.TrimSpace(id) != ""
}

func absInt(value int) int {
	if value < 0 {
		return -value
	}
	return value
}

// speedAboveThreshold reports whether either velocity component exceeds the
// configured low-speed threshold.
func speedAboveThreshold(velocity Velocity, threshold int) bool {
	return absInt(velocity.VX) > threshold || absInt(velocity.VY) > threshold
}

// canonicalEdge validates an undirected edge and returns its endpoints in
// lexical order so the edge has a single representation.
func canonicalEdge(first, second string) (string, string, error) {
	if !validIdentifier(first) || !validIdentifier(second) {
		return "", "", ErrInvalidRequest
	}
	if first == second {
		return "", "", ErrInvalidRequest
	}
	if first > second {
		return second, first, nil
	}
	return first, second, nil
}

func (a *RigidBodyDormancyArbiter) sortedBodyIDsLocked() []string {
	ids := make([]string, 0, len(a.bodies))
	for id := range a.bodies {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func (a *RigidBodyDormancyArbiter) sortedNeighborsLocked(id string) []string {
	neighbors := make([]string, 0, len(a.adj[id]))
	for neighbor := range a.adj[id] {
		neighbors = append(neighbors, neighbor)
	}
	sort.Strings(neighbors)
	return neighbors
}

func (a *RigidBodyDormancyArbiter) smallestPendingLocked() string {
	smallest := ""
	have := false
	for id := range a.pending {
		if !have || id < smallest {
			smallest = id
			have = true
		}
	}
	return smallest
}

// wakeBodyLocked transitions one sleeping body to active, resets its
// low-speed window and records one wake event. The caller holds a.mu.
func (a *RigidBodyDormancyArbiter) wakeBodyLocked(body *bodyState) {
	body.sleeping = false
	body.lowSpeedFrames = 0
	a.wakeEvents++
	delete(a.pending, body.id)
}

// enqueueSleepingNeighborsLocked adds every sleeping neighbor of id to the
// pending wake set. The caller holds a.mu.
func (a *RigidBodyDormancyArbiter) enqueueSleepingNeighborsLocked(id string) {
	for _, neighbor := range a.sortedNeighborsLocked(id) {
		if other, ok := a.bodies[neighbor]; ok && other.sleeping {
			a.pending[neighbor] = struct{}{}
		}
	}
}

// componentsLocked returns the contact-graph connected components. Each
// member list is sorted and the components are ordered by their smallest id.
// The caller holds a.mu.
func (a *RigidBodyDormancyArbiter) componentsLocked() [][]string {
	visited := make(map[string]bool, len(a.bodies))
	components := make([][]string, 0)
	for _, start := range a.sortedBodyIDsLocked() {
		if visited[start] {
			continue
		}
		members := make([]string, 0)
		stack := []string{start}
		visited[start] = true
		for len(stack) > 0 {
			current := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			members = append(members, current)
			for _, neighbor := range a.sortedNeighborsLocked(current) {
				if !visited[neighbor] {
					visited[neighbor] = true
					stack = append(stack, neighbor)
				}
			}
		}
		sort.Strings(members)
		components = append(components, members)
	}
	sort.Slice(components, func(i, j int) bool {
		return components[i][0] < components[j][0]
	})
	return components
}

func (a *RigidBodyDormancyArbiter) islandViewsLocked() []IslandInfo {
	components := a.componentsLocked()
	islands := make([]IslandInfo, 0, len(components))
	for _, members := range components {
		sleeping := true
		for _, id := range members {
			if !a.bodies[id].sleeping {
				sleeping = false
				break
			}
		}
		islands = append(islands, IslandInfo{
			MinID:    members[0],
			Members:  append([]string(nil), members...),
			Sleeping: sleeping,
		})
	}
	return islands
}

// AddBody registers one body in the active state.
func (a *RigidBodyDormancyArbiter) AddBody(body RigidBody) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !validIdentifier(body.ID) {
		return ErrInvalidRequest
	}
	if _, exists := a.bodies[body.ID]; exists {
		return ErrBodyExists
	}
	a.bodies[body.ID] = &bodyState{id: body.ID, x: body.X, y: body.Y}
	a.adj[body.ID] = make(map[string]struct{})
	return nil
}

// RemoveBody deletes one body and every contact edge that touches it.
func (a *RigidBodyDormancyArbiter) RemoveBody(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !validIdentifier(id) {
		return ErrInvalidRequest
	}
	if _, ok := a.bodies[id]; !ok {
		return ErrBodyNotFound
	}
	for neighbor := range a.adj[id] {
		delete(a.adj[neighbor], id)
	}
	delete(a.adj, id)
	delete(a.bodies, id)
	delete(a.pending, id)
	return nil
}

// AddContact joins two bodies with an undirected contact edge.
func (a *RigidBodyDormancyArbiter) AddContact(first, second string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	x, y, err := canonicalEdge(first, second)
	if err != nil {
		return err
	}
	if _, ok := a.bodies[x]; !ok {
		return ErrBodyNotFound
	}
	if _, ok := a.bodies[y]; !ok {
		return ErrBodyNotFound
	}
	if a.adj[x] == nil {
		a.adj[x] = make(map[string]struct{})
	}
	if a.adj[y] == nil {
		a.adj[y] = make(map[string]struct{})
	}
	if _, exists := a.adj[x][y]; exists {
		return nil
	}
	a.adj[x][y] = struct{}{}
	a.adj[y][x] = struct{}{}
	return nil
}

// RemoveContact removes one contact edge.
func (a *RigidBodyDormancyArbiter) RemoveContact(first, second string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	x, y, err := canonicalEdge(first, second)
	if err != nil {
		return err
	}
	if _, ok := a.bodies[x]; !ok {
		return ErrBodyNotFound
	}
	if _, ok := a.bodies[y]; !ok {
		return ErrBodyNotFound
	}
	delete(a.adj[x], y)
	delete(a.adj[y], x)
	return nil
}

// Strike applies an external force to one body, waking a sleeping body and
// queuing its sleeping neighbors for frame propagation.
func (a *RigidBodyDormancyArbiter) Strike(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !validIdentifier(id) {
		return ErrInvalidRequest
	}
	body, ok := a.bodies[id]
	if !ok {
		return ErrBodyNotFound
	}
	if !body.sleeping {
		return nil
	}
	a.wakeBodyLocked(body)
	a.enqueueSleepingNeighborsLocked(id)
	return nil
}

// Step advances one frame: wake propagation, position integration and island
// sleep evaluation.
func (a *RigidBodyDormancyArbiter) Step(frame int, velocities map[string]Velocity) (DormancyFrame, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if frame <= 0 {
		return DormancyFrame{}, ErrInvalidRequest
	}
	if frame != a.lastFrame+1 {
		return DormancyFrame{}, ErrFrameOrder
	}

	report := DormancyFrame{Frame: frame}
	wokenSet := make(map[string]struct{})
	var wokenIDs []string
	markWoken := func(id string) {
		if _, seen := wokenSet[id]; seen {
			return
		}
		wokenSet[id] = struct{}{}
		wokenIDs = append(wokenIDs, id)
	}

	// A sleeping body carrying a non-zero velocity wakes immediately and
	// seeds its sleeping neighbors into the propagation set.
	for _, id := range a.sortedBodyIDsLocked() {
		body := a.bodies[id]
		if !body.sleeping {
			continue
		}
		velocity, hasVelocity := velocities[id]
		if !hasVelocity || (velocity.VX == 0 && velocity.VY == 0) {
			continue
		}
		a.wakeBodyLocked(body)
		markWoken(id)
		a.enqueueSleepingNeighborsLocked(id)
	}

	// Propagate wakes in identifier order, bounded by the per-frame budget.
	budget := a.cfg.WakeBudgetPerFrame
	propagated := 0
	for len(a.pending) > 0 {
		if budget > 0 && propagated >= budget {
			break
		}
		id := a.smallestPendingLocked()
		delete(a.pending, id)
		body, ok := a.bodies[id]
		if !ok || !body.sleeping {
			continue
		}
		a.wakeBodyLocked(body)
		propagated++
		markWoken(id)
		a.enqueueSleepingNeighborsLocked(id)
	}

	// Integrate coordinates for every body that is active this frame.
	var movedIDs []string
	for _, id := range a.sortedBodyIDsLocked() {
		body := a.bodies[id]
		if body.sleeping {
			continue
		}
		velocity, ok := velocities[id]
		if !ok {
			continue
		}
		oldX, oldY := body.x, body.y
		body.x += velocity.VX
		body.y += velocity.VY
		if body.x != oldX || body.y != oldY {
			movedIDs = append(movedIDs, id)
		}
	}

	// Evaluate low-speed windows island by island over the current graph.
	var sleptIDs []string
	for _, members := range a.componentsLocked() {
		allAwake := true
		for _, id := range members {
			if a.bodies[id].sleeping {
				allAwake = false
				break
			}
		}
		if !allAwake {
			continue
		}

		spike := false
		for _, id := range members {
			if speedAboveThreshold(velocities[id], a.cfg.SleepSpeed) {
				spike = true
				break
			}
		}
		if spike {
			for _, id := range members {
				a.bodies[id].lowSpeedFrames = 0
			}
			continue
		}

		for _, id := range members {
			a.bodies[id].lowSpeedFrames++
		}
		reachedWindow := true
		for _, id := range members {
			if a.bodies[id].lowSpeedFrames < a.cfg.SleepFrames {
				reachedWindow = false
				break
			}
		}
		if !reachedWindow {
			continue
		}

		for _, id := range members {
			body := a.bodies[id]
			body.sleeping = true
			body.lowSpeedFrames = 0
		}
		a.sleepEvents++
		sleptIDs = append(sleptIDs, members...)
	}

	a.lastFrame = frame

	sort.Strings(wokenIDs)
	sort.Strings(movedIDs)
	sort.Strings(sleptIDs)
	report.Woken = wokenIDs
	report.Moved = movedIDs
	report.Slept = sleptIDs
	report.Pending = len(a.pending)
	return report, nil
}

// Body returns the current state of one body.
func (a *RigidBodyDormancyArbiter) Body(id string) (BodyView, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	body, ok := a.bodies[id]
	if !ok {
		return BodyView{}, false
	}
	state := BodyActive
	switch {
	case body.sleeping:
		state = BodySleeping
	case body.lowSpeedFrames > 0:
		state = BodyCandidate
	}
	return BodyView{
		ID:             body.id,
		X:              body.x,
		Y:              body.y,
		State:          state,
		LowSpeedFrames: body.lowSpeedFrames,
	}, true
}

// Island returns the island that contains one body.
func (a *RigidBodyDormancyArbiter) Island(bodyID string) (IslandInfo, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.bodies[bodyID]; !ok {
		return IslandInfo{}, false
	}
	for _, island := range a.islandViewsLocked() {
		for _, member := range island.Members {
			if member == bodyID {
				return island, true
			}
		}
	}
	return IslandInfo{}, false
}

// Islands lists every island ordered by its smallest member identifier.
func (a *RigidBodyDormancyArbiter) Islands() []IslandInfo {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.islandViewsLocked()
}

// Stats reports contact-graph occupancy and transition counters.
func (a *RigidBodyDormancyArbiter) Stats() DormancyStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	contactEndpoints := 0
	for _, neighbors := range a.adj {
		contactEndpoints += len(neighbors)
	}
	sleepingBodies := 0
	for _, body := range a.bodies {
		if body.sleeping {
			sleepingBodies++
		}
	}
	return DormancyStats{
		Bodies:         len(a.bodies),
		Contacts:       contactEndpoints / 2,
		Islands:        len(a.componentsLocked()),
		SleepingBodies: sleepingBodies,
		PendingWakes:   len(a.pending),
		SleepEvents:    a.sleepEvents,
		WakeEvents:     a.wakeEvents,
		Frames:         a.lastFrame,
	}
}

// Snapshot exports bodies, contacts, states, pending wakes, counters, config
// and the frame cursor as a versioned JSON payload.
func (a *RigidBodyDormancyArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	envelope := snapshotEnvelope{
		Kind:        snapshotKind,
		Version:     snapshotVersion,
		Config:      a.cfg,
		Frame:       a.lastFrame,
		SleepEvents: a.sleepEvents,
		WakeEvents:  a.wakeEvents,
		Bodies:      make([]snapshotBody, 0, len(a.bodies)),
		Contacts:    make([][2]string, 0),
		Pending:     a.sortedPendingLocked(),
	}
	for _, id := range a.sortedBodyIDsLocked() {
		body := a.bodies[id]
		envelope.Bodies = append(envelope.Bodies, snapshotBody{
			ID:             body.id,
			X:              body.x,
			Y:              body.y,
			Sleeping:       body.sleeping,
			LowSpeedFrames: body.lowSpeedFrames,
		})
	}

	edgeSet := make(map[[2]string]struct{})
	for _, id := range a.sortedBodyIDsLocked() {
		for _, neighbor := range a.sortedNeighborsLocked(id) {
			x, y := id, neighbor
			if x > y {
				x, y = y, x
			}
			edgeSet[[2]string{x, y}] = struct{}{}
		}
	}
	for edge := range edgeSet {
		envelope.Contacts = append(envelope.Contacts, edge)
	}
	sort.Slice(envelope.Contacts, func(i, j int) bool {
		if envelope.Contacts[i][0] != envelope.Contacts[j][0] {
			return envelope.Contacts[i][0] < envelope.Contacts[j][0]
		}
		return envelope.Contacts[i][1] < envelope.Contacts[j][1]
	})

	return json.Marshal(envelope)
}

func (a *RigidBodyDormancyArbiter) sortedPendingLocked() []string {
	pending := make([]string, 0, len(a.pending))
	for id := range a.pending {
		pending = append(pending, id)
	}
	sort.Strings(pending)
	return pending
}

// Restore replaces the whole arbiter state from a snapshot. A missing or
// unrecognized payload returns ErrBadSnapshot without touching the current
// state.
func (a *RigidBodyDormancyArbiter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Kind != snapshotKind || envelope.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if envelope.Frame < 0 || envelope.SleepEvents < 0 || envelope.WakeEvents < 0 {
		return ErrBadSnapshot
	}

	bodies := make(map[string]*bodyState, len(envelope.Bodies))
	for _, record := range envelope.Bodies {
		if !validIdentifier(record.ID) {
			return ErrBadSnapshot
		}
		if _, duplicate := bodies[record.ID]; duplicate {
			return ErrBadSnapshot
		}
		if record.LowSpeedFrames < 0 {
			return ErrBadSnapshot
		}
		bodies[record.ID] = &bodyState{
			id:             record.ID,
			x:              record.X,
			y:              record.Y,
			sleeping:       record.Sleeping,
			lowSpeedFrames: record.LowSpeedFrames,
		}
	}

	adjacency := make(map[string]map[string]struct{}, len(bodies))
	for id := range bodies {
		adjacency[id] = make(map[string]struct{})
	}
	seenEdges := make(map[[2]string]struct{})
	for _, edge := range envelope.Contacts {
		x, y := edge[0], edge[1]
		if !validIdentifier(x) || !validIdentifier(y) || x == y {
			return ErrBadSnapshot
		}
		if _, ok := bodies[x]; !ok {
			return ErrBadSnapshot
		}
		if _, ok := bodies[y]; !ok {
			return ErrBadSnapshot
		}
		if x > y {
			x, y = y, x
		}
		key := [2]string{x, y}
		if _, seen := seenEdges[key]; seen {
			continue
		}
		seenEdges[key] = struct{}{}
		adjacency[x][y] = struct{}{}
		adjacency[y][x] = struct{}{}
	}

	pending := make(map[string]struct{}, len(envelope.Pending))
	for _, id := range envelope.Pending {
		if !validIdentifier(id) {
			return ErrBadSnapshot
		}
		if _, ok := bodies[id]; !ok {
			return ErrBadSnapshot
		}
		pending[id] = struct{}{}
	}

	a.mu.Lock()
	a.cfg = envelope.Config
	a.bodies = bodies
	a.adj = adjacency
	a.pending = pending
	a.lastFrame = envelope.Frame
	a.sleepEvents = envelope.SleepEvents
	a.wakeEvents = envelope.WakeEvents
	a.mu.Unlock()
	return nil
}
