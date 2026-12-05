package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// RigidBodyDormancyArbiter owns bodies, the contact graph and the island
// dormancy state machine.
type RigidBodyDormancyArbiter struct {
	cfg DormancyConfig
	mu  sync.Mutex
}

// NewRigidBodyDormancyArbiter builds an empty arbiter with the given window
// and propagation budget.
func NewRigidBodyDormancyArbiter(cfg DormancyConfig) *RigidBodyDormancyArbiter {
	return &RigidBodyDormancyArbiter{cfg: cfg}
}

// Config returns the window and budget the arbiter was built with.
func (a *RigidBodyDormancyArbiter) Config() DormancyConfig {
	return a.cfg
}

// AddBody registers one body in the active state.
func (a *RigidBodyDormancyArbiter) AddBody(body RigidBody) error {
	return errNotImplemented
}

// RemoveBody deletes one body and every contact edge that touches it.
func (a *RigidBodyDormancyArbiter) RemoveBody(id string) error {
	return errNotImplemented
}

// AddContact joins two bodies with an undirected contact edge.
func (a *RigidBodyDormancyArbiter) AddContact(first, second string) error {
	return errNotImplemented
}

// RemoveContact removes one contact edge.
func (a *RigidBodyDormancyArbiter) RemoveContact(first, second string) error {
	return errNotImplemented
}

// Strike applies an external force to one body, waking a sleeping body.
func (a *RigidBodyDormancyArbiter) Strike(id string) error {
	return errNotImplemented
}

// Step advances one frame: wake propagation, position integration and island
// sleep evaluation.
func (a *RigidBodyDormancyArbiter) Step(frame int, velocities map[string]Velocity) (DormancyFrame, error) {
	return DormancyFrame{}, errNotImplemented
}

// Body returns the current state of one body.
func (a *RigidBodyDormancyArbiter) Body(id string) (BodyView, bool) {
	return BodyView{}, false
}

// Island returns the island that contains one body.
func (a *RigidBodyDormancyArbiter) Island(bodyID string) (IslandInfo, bool) {
	return IslandInfo{}, false
}

// Islands lists every island ordered by its smallest member identifier.
func (a *RigidBodyDormancyArbiter) Islands() []IslandInfo {
	return nil
}

// Stats reports contact-graph occupancy and transition counters.
func (a *RigidBodyDormancyArbiter) Stats() DormancyStats {
	return DormancyStats{}
}

// Snapshot exports bodies, contacts, states, pending wakes and the frame
// cursor.
func (a *RigidBodyDormancyArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *RigidBodyDormancyArbiter) Restore(data []byte) error {
	return errNotImplemented
}
