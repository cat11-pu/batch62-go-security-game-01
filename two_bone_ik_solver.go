package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while configuring and running the two bone solver.
var (
	ErrInvalidRequest = errors.New("invalid ik request")
	ErrBadSnapshot    = errors.New("malformed ik snapshot")
)

// Vec3 is one point or direction in world space.
type Vec3 struct {
	X, Y, Z float64
}

// IkConfig carries the two bone lengths and the end correction bounds.
type IkConfig struct {
	UpperLen       float64
	LowerLen       float64
	IterationLimit int
	Tolerance      float64
}

// IkPose is one solved two bone pose. Angles are in radians. UpperAngle is
// measured between the upper bone and the clamped target direction; LowerAngle
// is measured between the upper and lower bone directions and is zero when the
// chain is straight.
type IkPose struct {
	Root       Vec3
	Joint      Vec3
	End        Vec3
	UpperAngle float64
	LowerAngle float64
	Iterations int
	Clamped    bool
}

// IkStats reports solve counts.
type IkStats struct {
	Solves         int
	Clamped        int
	LastIterations int
}

// TwoBoneIkSolver owns the bone lengths, the pole vector, the fallback bend
// direction and the last solved pose.
type TwoBoneIkSolver struct {
	cfg IkConfig
	mu  sync.Mutex
}

// NewTwoBoneIkSolver builds a solver with the given bone lengths.
func NewTwoBoneIkSolver(cfg IkConfig) *TwoBoneIkSolver {
	return &TwoBoneIkSolver{cfg: cfg}
}

// Config returns the solver configuration.
func (s *TwoBoneIkSolver) Config() IkConfig {
	return s.cfg
}

// SetBones replaces both bone lengths and clears the last pose.
func (s *TwoBoneIkSolver) SetBones(upperLen, lowerLen float64) error {
	return errNotImplemented
}

// SetPole replaces the pole vector that fixes the bend plane side.
func (s *TwoBoneIkSolver) SetPole(pole Vec3) error {
	return errNotImplemented
}

// SetFallbackBend replaces the bend direction used when the pole is collinear
// with the bone chain.
func (s *TwoBoneIkSolver) SetFallbackBend(dir Vec3) error {
	return errNotImplemented
}

// SetIterationLimit replaces the hard bound on end correction passes.
func (s *TwoBoneIkSolver) SetIterationLimit(limit int) error {
	return errNotImplemented
}

// Solve builds a pose that reaches the target with unchanged bone lengths.
func (s *TwoBoneIkSolver) Solve(root, target Vec3) (IkPose, error) {
	return IkPose{}, errNotImplemented
}

// Pose returns the last solved pose.
func (s *TwoBoneIkSolver) Pose() IkPose {
	return IkPose{}
}

// ClearTarget drops the last solved pose.
func (s *TwoBoneIkSolver) ClearTarget() {
}

// Stats reports solve counters.
func (s *TwoBoneIkSolver) Stats() IkStats {
	return IkStats{}
}

// Snapshot exports bones, pole, fallback direction, limits, pose and counters.
func (s *TwoBoneIkSolver) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the solver state from a snapshot.
func (s *TwoBoneIkSolver) Restore(data []byte) error {
	return errNotImplemented
}
