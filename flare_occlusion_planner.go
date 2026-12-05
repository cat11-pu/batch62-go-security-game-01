package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
)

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

const (
	snapshotMagic   = "gsb/batch62-go-game-render-06/flare-occlusion"
	snapshotVersion = 1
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

// flareSnapshot is the versioned, JSON encoded state exchanged by Snapshot and
// Restore.
type flareSnapshot struct {
	Magic          string               `json:"magic"`
	Version        int                  `json:"version"`
	Camera         Camera               `json:"camera"`
	HasCamera      bool                 `json:"has_camera"`
	Lights         []LightSpec          `json:"lights"`
	BeginHigh      uint32               `json:"begin_high"`
	OpenFrame      uint32               `json:"open_frame"`
	CommittedCount uint32               `json:"committed_count"`
	CommittedFrame uint32               `json:"committed_frame"`
	LastFrameNo    uint32               `json:"last_frame_no"`
	LastElements   int                  `json:"last_elements"`
	Samples        map[string][]float64 `json:"samples"`
	LastFrame      *FlareFrame          `json:"last_frame"`
}

// FlareOcclusionPlanner owns registered lights, the active camera, per-frame
// occlusion samples and the last committed element chains.
type FlareOcclusionPlanner struct {
	cfg FlareConfig
	mu  sync.Mutex

	camera    Camera
	hasCamera bool

	// lights maps a light id to its spec; order keeps the deterministic
	// registration sequence used while building frames.
	lights map[string]LightSpec
	order  []string

	// beginHigh is the largest frame number accepted by BeginFrame. openFrame
	// is the frame currently being assembled.
	beginHigh uint32
	openFrame uint32

	// committedCount is the number of distinct successfully built frames;
	// committedFrame is the frame number of the latest committed frame.
	committedCount uint32
	committedFrame uint32
	lastFrameNo    uint32
	lastElements   int
	lastResult     *FlareFrame

	// samples holds the latest submitted depths per light for the open frame.
	samples map[string][]float64
}

// NewFlareOcclusionPlanner builds an empty planner with the given layout.
func NewFlareOcclusionPlanner(cfg FlareConfig) *FlareOcclusionPlanner {
	return &FlareOcclusionPlanner{
		cfg:     cfg,
		lights:  make(map[string]LightSpec),
		samples: make(map[string][]float64),
	}
}

// Config returns the layout the planner was built with.
func (p *FlareOcclusionPlanner) Config() FlareConfig {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cfg
}

// SetCamera replaces the active camera after validating its geometry.
func (p *FlareOcclusionPlanner) SetCamera(cam Camera) error {
	if err := validateCamera(cam); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.camera = cam
	p.hasCamera = true
	return nil
}

// RegisterLight adds one flare light.
func (p *FlareOcclusionPlanner) RegisterLight(spec LightSpec) error {
	if strings.TrimSpace(spec.ID) == "" || spec.BaseIntensity < 0 {
		return ErrInvalidRequest
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, exists := p.lights[spec.ID]; exists {
		return ErrLightExists
	}
	p.lights[spec.ID] = spec
	p.order = append(p.order, spec.ID)
	return nil
}

// RemoveLight removes a registered flare light so it no longer participates
// in later frames.
func (p *FlareOcclusionPlanner) RemoveLight(id string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.lights[id]; !ok {
		return ErrLightNotFound
	}
	delete(p.lights, id)
	delete(p.samples, id)
	for i, registered := range p.order {
		if registered == id {
			p.order = append(p.order[:i], p.order[i+1:]...)
			break
		}
	}
	return nil
}

// BeginFrame starts a new frame and clears per-frame samples. The committed
// previous frame and its counters are retained until a new build succeeds.
func (p *FlareOcclusionPlanner) BeginFrame(frame uint32) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if frame <= p.beginHigh {
		return ErrFrameOrder
	}
	p.beginHigh = frame
	p.openFrame = frame
	p.samples = make(map[string][]float64)
	return nil
}

// Project classifies one light against the active camera.
func (p *FlareOcclusionPlanner) Project(lightID string) (FlareProjection, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.projectLocked(lightID)
}

// SubmitOcclusion records scene depths for the configured sample offsets of
// one light in the current frame. A repeated submission for the same light in
// the same frame replaces the previous depths.
func (p *FlareOcclusionPlanner) SubmitOcclusion(lightID string, depths []float64) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(depths) != len(p.cfg.OcclusionOffsets) {
		return ErrInvalidRequest
	}
	if _, ok := p.lights[lightID]; !ok {
		return ErrLightNotFound
	}
	copied := make([]float64, len(depths))
	copy(copied, depths)
	p.samples[lightID] = copied
	return nil
}

// BuildFrame computes visibility and the mirrored element chains, applies the
// per-light element bound and atomically commits the frame. Repeated calls for
// the same open frame return the same result without advancing counters.
func (p *FlareOcclusionPlanner) BuildFrame() (FlareFrame, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if !p.hasCamera {
		return FlareFrame{}, ErrInvalidRequest
	}
	frameNo := p.openFrame
	if frameNo == 0 {
		return FlareFrame{}, ErrFrameOrder
	}

	// Build the complete result in local storage first; only commit after
	// every light has been classified and sampled successfully.
	frame := FlareFrame{
		Frame:  frameNo,
		Chains: make(map[string][]FlareElement),
	}
	for _, id := range p.order {
		spec := p.lights[id]
		projection, err := p.projectLocked(id)
		if err != nil {
			return FlareFrame{}, err
		}

		if projection.Kind == FlareBehind {
			// Behind-camera lights have zero visibility and no chain; they are
			// never projected into screen space.
			frame.Chains[id] = []FlareElement{}
			continue
		}

		depths, ok := p.samples[id]
		if !ok {
			return FlareFrame{}, ErrNoOcclusionSamples
		}

		visibility := visibilityFromDepths(depths, projection.Depth)
		chain := buildElementChain(spec, projection, visibility, p.cfg)
		frame.Chains[id] = chain
		frame.TotalElements += len(chain)
	}

	// Atomic commit: replace the previous result and advance frame counters
	// only for a freshly committed frame number.
	p.lastResult = cloneFlareFrame(&frame)
	if p.committedFrame != frameNo {
		p.committedFrame = frameNo
		p.committedCount++
		p.lastFrameNo = frameNo
	}
	p.lastElements = frame.TotalElements

	return frame, nil
}

// Stats reports lights and committed frames.
func (p *FlareOcclusionPlanner) Stats() FlareStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	return FlareStats{
		Lights:       len(p.lights),
		Frames:       p.committedCount,
		LastFrame:    p.lastFrameNo,
		LastElements: p.lastElements,
	}
}

// Snapshot exports the camera, lights, frame counters, current samples and the
// last committed element chains.
func (p *FlareOcclusionPlanner) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	snapshot := flareSnapshot{
		Magic:          snapshotMagic,
		Version:        snapshotVersion,
		Camera:         p.camera,
		HasCamera:      p.hasCamera,
		Lights:         make([]LightSpec, 0, len(p.order)),
		BeginHigh:      p.beginHigh,
		OpenFrame:      p.openFrame,
		CommittedCount: p.committedCount,
		CommittedFrame: p.committedFrame,
		LastFrameNo:    p.lastFrameNo,
		LastElements:   p.lastElements,
		Samples:        make(map[string][]float64, len(p.samples)),
		LastFrame:      p.lastResult,
	}
	for _, id := range p.order {
		snapshot.Lights = append(snapshot.Lights, p.lights[id])
	}
	for id, depths := range p.samples {
		snapshot.Samples[id] = append([]float64(nil), depths...)
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("%w: encode snapshot: %v", ErrBadSnapshot, err)
	}
	return data, nil
}

// Restore replaces the planner state from a snapshot. A corrupted or
// inconsistent payload is rejected with ErrBadSnapshot and leaves the current
// state untouched.
func (p *FlareOcclusionPlanner) Restore(data []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	var snapshot flareSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: decode snapshot: %v", ErrBadSnapshot, err)
	}
	if snapshot.Magic != snapshotMagic || snapshot.Version != snapshotVersion {
		return fmt.Errorf("%w: unexpected snapshot header", ErrBadSnapshot)
	}

	lights := make(map[string]LightSpec, len(snapshot.Lights))
	order := make([]string, 0, len(snapshot.Lights))
	for _, spec := range snapshot.Lights {
		if strings.TrimSpace(spec.ID) == "" {
			return fmt.Errorf("%w: light with empty id", ErrBadSnapshot)
		}
		if _, duplicate := lights[spec.ID]; duplicate {
			return fmt.Errorf("%w: duplicate light %q", ErrBadSnapshot, spec.ID)
		}
		lights[spec.ID] = spec
		order = append(order, spec.ID)
	}

	samples := make(map[string][]float64, len(snapshot.Samples))
	for id, depths := range snapshot.Samples {
		if _, ok := lights[id]; !ok {
			return fmt.Errorf("%w: samples for unknown light %q", ErrBadSnapshot, id)
		}
		samples[id] = append([]float64(nil), depths...)
	}

	// All decoding and validation succeeded; swap the whole state at once.
	p.camera = snapshot.Camera
	p.hasCamera = snapshot.HasCamera
	p.lights = lights
	p.order = order
	p.samples = samples
	p.beginHigh = snapshot.BeginHigh
	p.openFrame = snapshot.OpenFrame
	p.committedCount = snapshot.CommittedCount
	p.committedFrame = snapshot.CommittedFrame
	p.lastFrameNo = snapshot.LastFrameNo
	p.lastElements = snapshot.LastElements
	p.lastResult = snapshot.LastFrame
	return nil
}

// projectLocked classifies one light using the current camera. The caller must
// hold p.mu.
func (p *FlareOcclusionPlanner) projectLocked(lightID string) (FlareProjection, error) {
	if !p.hasCamera {
		return FlareProjection{}, ErrInvalidRequest
	}
	spec, ok := p.lights[lightID]
	if !ok {
		return FlareProjection{}, ErrLightNotFound
	}

	cam := p.camera
	forward := normalizeVec3(subVec3(cam.Target, cam.Pos))
	right := crossVec3(forward, normalizeVec3(cam.Up))
	cameraUp := crossVec3(right, forward)

	relative := subVec3(spec.Pos, cam.Pos)
	depth := dotVec3(relative, forward)

	// Non-positive depth means the light lies on or behind the camera plane;
	// such lights are not projected into screen coordinates.
	if depth <= 0 {
		return FlareProjection{Kind: FlareBehind, Screen: ScreenPoint{}, Depth: depth}, nil
	}

	tanHalfFOV := math.Tan(cam.FOVDeg * math.Pi / 360.0)
	screenX := dotVec3(relative, right) / (depth * tanHalfFOV * cam.Aspect)
	screenY := dotVec3(relative, cameraUp) / (depth * tanHalfFOV)
	screen := ScreenPoint{X: screenX, Y: screenY}

	kind := FlareOnScreen
	if screenX < -1 || screenX > 1 || screenY < -1 || screenY > 1 {
		kind = FlareEdge
	}
	return FlareProjection{Kind: kind, Screen: screen, Depth: depth}, nil
}

// visibilityFromDepths converts ordered sample depths into visibility in
// [0,1]. A sample strictly closer to the camera than the light is a hit
// (occluder in front of the light); visibility is one minus the hit ratio.
func visibilityFromDepths(depths []float64, lightDepth float64) float64 {
	sampleCount := len(depths)
	if sampleCount == 0 {
		return 1
	}
	hits := 0
	for _, sampleDepth := range depths {
		if sampleDepth < lightDepth {
			hits++
		}
	}
	return 1.0 - float64(hits)/float64(sampleCount)
}

// buildElementChain creates the mirrored chain for one light, sorts it by
// axial distance from the light anchor (then original factor index), applies
// the zero-visibility head-only fade rule and finally the per-light cap.
func buildElementChain(spec LightSpec, projection FlareProjection, visibility float64, cfg FlareConfig) []FlareElement {
	lightToCenter := math.Hypot(projection.Screen.X, projection.Screen.Y)
	factorCount := len(cfg.ElementFactors)
	elements := make([]FlareElement, 0, factorCount)

	for index := 0; index < factorCount; index++ {
		factor := cfg.ElementFactors[index]
		weight := 0.0
		if index < len(cfg.ElementWeights) {
			weight = cfg.ElementWeights[index]
		}

		// The axis runs from the screen center through the light; each element
		// sits at center + lightScreen * factor (center is the NDC origin).
		screen := ScreenPoint{
			X: projection.Screen.X * factor,
			Y: projection.Screen.Y * factor,
		}
		// Axial distance from the light anchor to this element along the axis.
		axialDistance := lightToCenter * math.Abs(1.0-factor)
		intensity := spec.BaseIntensity * visibility * weight

		elements = append(elements, FlareElement{
			LightID:       spec.ID,
			Index:         index,
			Screen:        screen,
			Intensity:     intensity,
			AxialDistance: axialDistance,
		})
	}

	sort.Slice(elements, func(i, j int) bool {
		if elements[i].AxialDistance != elements[j].AxialDistance {
			return elements[i].AxialDistance < elements[j].AxialDistance
		}
		return elements[i].Index < elements[j].Index
	})

	// Fully occluded front lights keep only the chain head at zero intensity
	// so the fade-out stays continuous instead of disappearing wholesale.
	if visibility == 0 {
		if len(elements) > 1 {
			elements = elements[:1]
		}
		return elements
	}

	// The budget trims only the tail after deterministic ordering; a
	// non-positive bound means unlimited elements.
	if cfg.MaxElementsPerFrame > 0 && len(elements) > cfg.MaxElementsPerFrame {
		elements = elements[:cfg.MaxElementsPerFrame]
	}
	return elements
}

func cloneFlareFrame(frame *FlareFrame) *FlareFrame {
	if frame == nil {
		return nil
	}
	clone := &FlareFrame{
		Frame:         frame.Frame,
		TotalElements: frame.TotalElements,
		Chains:        make(map[string][]FlareElement, len(frame.Chains)),
	}
	for lightID, chain := range frame.Chains {
		clone.Chains[lightID] = append([]FlareElement(nil), chain...)
	}
	return clone
}

func validateCamera(cam Camera) error {
	if cam.FOVDeg <= 0 || cam.FOVDeg >= 180 {
		return ErrInvalidRequest
	}
	if cam.Aspect <= 0 {
		return ErrInvalidRequest
	}
	direction := subVec3(cam.Target, cam.Pos)
	if direction == (Vec3{}) {
		return ErrInvalidRequest
	}
	forward := normalizeVec3(direction)
	// The up vector must not be collinear with the viewing direction.
	if crossVec3(forward, cam.Up) == (Vec3{}) {
		return ErrInvalidRequest
	}
	return nil
}

func subVec3(a, b Vec3) Vec3 {
	return Vec3{X: a.X - b.X, Y: a.Y - b.Y, Z: a.Z - b.Z}
}

func dotVec3(a, b Vec3) float64 {
	return a.X*b.X + a.Y*b.Y + a.Z*b.Z
}

func crossVec3(a, b Vec3) Vec3 {
	return Vec3{
		X: a.Y*b.Z - a.Z*b.Y,
		Y: a.Z*b.X - a.X*b.Z,
		Z: a.X*b.Y - a.Y*b.X,
	}
}

func normalizeVec3(v Vec3) Vec3 {
	length := math.Hypot(math.Hypot(v.X, v.Y), v.Z)
	if length == 0 {
		return Vec3{}
	}
	return Vec3{X: v.X / length, Y: v.Y / length, Z: v.Z / length}
}
