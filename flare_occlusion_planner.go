package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering lights, projecting them, accumulating
// occlusion samples and committing flare frames.
var (
	ErrInvalidRequest     = errors.New("invalid flare request")
	ErrLightExists        = errors.New("light already registered")
	ErrLightNotFound      = errors.New("light not found")
	ErrFrameOrder         = errors.New("frame number must increase")
	ErrNoOcclusionSamples = errors.New("occlusion samples missing")
	ErrBadSnapshot        = errors.New("malformed flare snapshot")
)

// Projection kinds reported for one light in the current camera.
const (
	FlareOnScreen = "onscreen"
	FlareEdge     = "edge"
	FlareBehind   = "behind"
)

// Vec3 is one point or direction in world space.
type Vec3 struct {
	X, Y, Z float64
}

// ScreenPoint is a normalized device coordinate. Both axes run from -1 to 1
// with the origin at the screen center.
type ScreenPoint struct {
	X, Y float64
}

// Camera describes the view used to project flare lights.
type Camera struct {
	Pos    Vec3
	Target Vec3
	Up     Vec3
	FOVDeg float64
	Aspect float64
}

// LightSpec describes one registered flare light.
type LightSpec struct {
	ID            string
	Pos           Vec3
	BaseIntensity float64
}

// FlareConfig carries the fixed occlusion sample layout, the mirrored element
// chain layout and the per-frame element bound. A non-positive element bound
// means no bound.
type FlareConfig struct {
	OcclusionOffsets    []ScreenPoint
	ElementFactors      []float64
	ElementWeights      []float64
	MaxElementsPerFrame int
}

// FlareProjection is the screen classification of one light.
type FlareProjection struct {
	Kind   string
	Screen ScreenPoint
	Depth  float64
}

// FlareElement is one element of a light's mirrored screen chain.
type FlareElement struct {
	LightID       string
	Index         int
	Screen        ScreenPoint
	Intensity     float64
	AxialDistance float64
}

// FlareFrame is the committed result of one frame.
type FlareFrame struct {
	Frame         uint32
	Chains        map[string][]FlareElement
	TotalElements int
}

// FlareStats reports registered lights and committed frames.
type FlareStats struct {
	Lights       int
	Frames       uint32
	LastFrame    uint32
	LastElements int
}

// FlareOcclusionPlanner owns registered lights, the active camera, per-frame
// occlusion samples and the last committed element chains.
type FlareOcclusionPlanner struct {
	cfg FlareConfig
	mu  sync.Mutex
}

// NewFlareOcclusionPlanner builds an empty planner with the given layout.
func NewFlareOcclusionPlanner(cfg FlareConfig) *FlareOcclusionPlanner {
	return &FlareOcclusionPlanner{cfg: cfg}
}

// Config returns the layout the planner was built with.
func (p *FlareOcclusionPlanner) Config() FlareConfig {
	return p.cfg
}

// SetCamera replaces the active camera.
func (p *FlareOcclusionPlanner) SetCamera(cam Camera) error {
	return errNotImplemented
}

// RegisterLight adds one flare light.
func (p *FlareOcclusionPlanner) RegisterLight(spec LightSpec) error {
	return errNotImplemented
}

// RemoveLight removes a registered flare light.
func (p *FlareOcclusionPlanner) RemoveLight(id string) error {
	return errNotImplemented
}

// BeginFrame starts a new frame and clears per-frame samples and chains.
func (p *FlareOcclusionPlanner) BeginFrame(frame uint32) error {
	return errNotImplemented
}

// Project classifies one light against the active camera.
func (p *FlareOcclusionPlanner) Project(lightID string) (FlareProjection, error) {
	return FlareProjection{}, errNotImplemented
}

// SubmitOcclusion records scene depths for the configured sample offsets of
// one light in the current frame.
func (p *FlareOcclusionPlanner) SubmitOcclusion(lightID string, depths []float64) error {
	return errNotImplemented
}

// BuildFrame computes visibility and the mirrored element chains, applies the
// per-frame element bound and commits the frame.
func (p *FlareOcclusionPlanner) BuildFrame() (FlareFrame, error) {
	return FlareFrame{}, errNotImplemented
}

// Stats reports lights and committed frames.
func (p *FlareOcclusionPlanner) Stats() FlareStats {
	return FlareStats{}
}

// Snapshot exports the camera, lights, frame counters, samples and chains.
func (p *FlareOcclusionPlanner) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the planner state from a snapshot.
func (p *FlareOcclusionPlanner) Restore(data []byte) error {
	return errNotImplemented
}
