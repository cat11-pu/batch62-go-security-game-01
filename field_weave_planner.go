package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// Errors reported while submitting fields and planning frame output.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrFieldOrder      = errors.New("field parity out of order")
	ErrFrameOutOfOrder = errors.New("frame out of order")
	ErrFrameMissing    = errors.New("frame fields missing")
	ErrFieldExists     = errors.New("field already submitted")
	ErrBadSnapshot     = errors.New("malformed planner snapshot")
)

// Stable reason codes recorded on FramePlan.Reason. They keep the four
// degradation causes distinguishable across runs and snapshot restores.
const (
	ReasonWeave           = "weave"
	ReasonMotionExceeded  = "motion_exceeded"
	ReasonMotionCut       = "motion_cut"
	ReasonBudgetExhausted = "budget_exhausted"
	ReasonMissingField    = "missing_field_degraded"
)

const (
	snapshotMagic   = "gsb/batch62-go-game-av-04/field-weave-planner"
	snapshotVersion = 1
)

// FieldOrder names which parity leads each frame.
type FieldOrder int

const (
	OrderTopFirst FieldOrder = iota
	OrderBottomFirst
)

// FieldParity identifies the top or bottom field of a frame.
type FieldParity int

const (
	ParityTop FieldParity = iota
	ParityBottom
)

// PlanMode is the output decision for one frame.
type PlanMode int

const (
	ModeWeave PlanMode = iota
	ModeSingle
)

// WeaveConfig carries field order, motion thresholds and the rolling weave
// budget.
type WeaveConfig struct {
	Order              FieldOrder
	MotionThreshold    int
	CutDelta           int
	WindowFrames       int
	MaxWeavesPerWindow int
}

// Field is one submitted field with its motion score.
type Field struct {
	Frame  int
	Parity FieldParity
	Motion int
	Valid  bool
}

// FramePlan is the output decision for one frame.
type FramePlan struct {
	Frame  int
	Mode   PlanMode
	Fields []FieldParity
	Motion int
	Reason string
}

// PlannerStats reports planned, weaved, single and budget-dropped frames.
type PlannerStats struct {
	Frames      int
	Weaved      int
	Single      int
	BudgetDrops int
	Rejected    int
}

// frameState holds the submitted fields and the optional first-plan result of
// one frame.
type frameState struct {
	fields  map[FieldParity]Field
	planned bool
	plan    FramePlan
}

func (r *frameState) complete() bool {
	return r != nil && len(r.fields) == 2
}

// FieldWeavePlanner owns submitted fields, frame plans and the rolling weave
// window.
type FieldWeavePlanner struct {
	cfg WeaveConfig
	mu  sync.Mutex

	frames map[int]*frameState

	// submitCursor is the frame currently accepting its first field. Frames
	// with a smaller number are fully assembled.
	submitCursor int

	// planCursor is the first frame whose contiguous planning prefix is not
	// yet planned.
	planCursor int

	// weaveFrames lists frame numbers that produced a weave and therefore
	// consume slots in the rolling budget window, kept ascending.
	weaveFrames []int

	stats PlannerStats
}

// NewFieldWeavePlanner builds an empty planner from the given config.
func NewFieldWeavePlanner(cfg WeaveConfig) (*FieldWeavePlanner, error) {
	if !validWeaveConfig(cfg) {
		return nil, ErrInvalidRequest
	}
	return &FieldWeavePlanner{
		cfg:    cfg,
		frames: make(map[int]*frameState),
	}, nil
}

// Config returns the configuration the planner was built with.
func (p *FieldWeavePlanner) Config() WeaveConfig {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cfg
}

// SubmitField records one field of one frame.
func (p *FieldWeavePlanner) SubmitField(field Field) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if !validFieldMetadata(field) {
		p.stats.Rejected++
		return ErrInvalidRequest
	}

	if rec := p.frames[field.Frame]; rec != nil {
		if _, exists := rec.fields[field.Parity]; exists {
			p.stats.Rejected++
			return ErrFieldExists
		}
	}

	if field.Frame != p.submitCursor {
		p.stats.Rejected++
		return ErrFrameOutOfOrder
	}

	first := p.leadingParity()
	second := p.trailingParity()
	rec := p.frames[field.Frame]
	if rec == nil {
		// The first field of a fresh frame must be the configured leading
		// parity; a reversed parity is rejected without recording anything.
		if field.Parity != first {
			p.stats.Rejected++
			return ErrFieldOrder
		}
		rec = &frameState{fields: make(map[FieldParity]Field, 2)}
		p.frames[field.Frame] = rec
	} else if len(rec.fields) == 1 && field.Parity != second {
		p.stats.Rejected++
		return ErrFieldOrder
	}

	rec.fields[field.Parity] = field
	if len(rec.fields) == 2 {
		p.submitCursor = field.Frame + 1
	}
	return nil
}

// PlanFrame decides the output mode for one frame. Repeating a planned frame
// returns the stored plan without consuming budget or counting again.
func (p *FieldWeavePlanner) PlanFrame(frame int) (FramePlan, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if frame < 0 {
		return FramePlan{}, ErrInvalidRequest
	}
	if rec := p.frames[frame]; rec != nil && rec.planned {
		return cloneFramePlan(rec.plan), nil
	}
	if frame != p.planCursor {
		return FramePlan{}, ErrFrameOutOfOrder
	}
	rec := p.frames[frame]
	if !rec.complete() {
		return FramePlan{}, ErrFrameMissing
	}

	plan := p.decideLocked(frame, rec, p.weaveFrames)
	p.recordPlanLocked(rec, plan)
	if plan.Mode == ModeWeave {
		p.weaveFrames = append(p.weaveFrames, frame)
	}
	p.advancePlanCursorLocked()
	return cloneFramePlan(plan), nil
}

// PlanRange plans a contiguous frame range atomically: every frame must be
// fully submitted and still unplanned, otherwise no state changes.
func (p *FieldWeavePlanner) PlanRange(from, to int) ([]FramePlan, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if from < 0 || to < from {
		return nil, ErrInvalidRequest
	}

	for frame := from; ; {
		if frame > to {
			break
		}
		rec := p.frames[frame]
		if !rec.complete() {
			return nil, ErrFrameMissing
		}
		if rec.planned {
			return nil, ErrFrameOutOfOrder
		}
		if frame == to {
			break
		}
		frame++
	}

	// Stage decisions against a private copy of the budget window so the
	// whole range commits only after every decision succeeds.
	window := append([]int(nil), p.weaveFrames...)
	plans := make([]FramePlan, 0, to-from+1)
	for frame := from; ; {
		rec := p.frames[frame]
		plan := p.decideLocked(frame, rec, window)
		if plan.Mode == ModeWeave {
			window = append(window, frame)
		}
		plans = append(plans, cloneFramePlan(plan))
		if frame == to {
			break
		}
		frame++
	}

	for i, frame := range rangeFrames(from, to) {
		rec := p.frames[frame]
		p.recordPlanLocked(rec, plans[i])
	}
	p.weaveFrames = window
	sort.Ints(p.weaveFrames)
	p.advancePlanCursorLocked()

	return plans, nil
}

// Pending reports how many complete frames wait for a plan.
func (p *FieldWeavePlanner) Pending() int {
	p.mu.Lock()
	defer p.mu.Unlock()

	pending := 0
	for _, rec := range p.frames {
		if rec.complete() && !rec.planned {
			pending++
		}
	}
	return pending
}

// Stats reports plan, weave and budget counters.
func (p *FieldWeavePlanner) Stats() PlannerStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stats
}

// Reset clears fields, plans and counters but keeps the configuration.
func (p *FieldWeavePlanner) Reset() {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.frames = make(map[int]*frameState)
	p.weaveFrames = nil
	p.submitCursor = 0
	p.planCursor = 0
	p.stats = PlannerStats{}
}

// Snapshot exports fields, plans, the weave window, cursors and counters.
func (p *FieldWeavePlanner) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	frameNumbers := make([]int, 0, len(p.frames))
	for frame := range p.frames {
		frameNumbers = append(frameNumbers, frame)
	}
	sort.Ints(frameNumbers)

	frames := make([]frameSnapshot, 0, len(frameNumbers))
	for _, frame := range frameNumbers {
		rec := p.frames[frame]
		fields := make([]Field, 0, len(rec.fields))
		for _, parity := range []FieldParity{ParityTop, ParityBottom} {
			if field, ok := rec.fields[parity]; ok {
				fields = append(fields, field)
			}
		}
		entry := frameSnapshot{
			Frame:   frame,
			Fields:  fields,
			Planned: rec.planned,
		}
		if rec.planned {
			plan := cloneFramePlan(rec.plan)
			entry.Plan = &plan
		}
		frames = append(frames, entry)
	}

	snap := snapshotEnvelope{
		Magic:        snapshotMagic,
		Version:      snapshotVersion,
		Config:       p.cfg,
		SubmitCursor: p.submitCursor,
		PlanCursor:   p.planCursor,
		WeaveFrames:  append([]int(nil), p.weaveFrames...),
		Stats:        p.stats,
		Frames:       frames,
	}
	data, err := json.Marshal(snap)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the planner state from a snapshot. Any unrecognized or
// malformed payload returns ErrBadSnapshot and leaves the current state
// untouched.
func (p *FieldWeavePlanner) Restore(data []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snap snapshotEnvelope
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Magic != snapshotMagic || snap.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if !validWeaveConfig(snap.Config) {
		return ErrBadSnapshot
	}
	if snap.SubmitCursor < 0 || snap.PlanCursor < 0 {
		return ErrBadSnapshot
	}
	if snap.Stats.Frames < 0 || snap.Stats.Weaved < 0 || snap.Stats.Single < 0 ||
		snap.Stats.BudgetDrops < 0 || snap.Stats.Rejected < 0 {
		return ErrBadSnapshot
	}

	frames := make(map[int]*frameState, len(snap.Frames))
	for _, entry := range snap.Frames {
		if entry.Frame < 0 || frames[entry.Frame] != nil {
			return ErrBadSnapshot
		}
		rec := &frameState{fields: make(map[FieldParity]Field, 2)}
		for _, field := range entry.Fields {
			if field.Frame != entry.Frame || !validFieldMetadata(field) {
				return ErrBadSnapshot
			}
			if _, dup := rec.fields[field.Parity]; dup {
				return ErrBadSnapshot
			}
			rec.fields[field.Parity] = field
		}
		if entry.Planned {
			if entry.Plan == nil || entry.Plan.Frame != entry.Frame || entry.Plan.Reason == "" {
				return ErrBadSnapshot
			}
			plan := *entry.Plan
			if plan.Mode != ModeWeave && plan.Mode != ModeSingle {
				return ErrBadSnapshot
			}
			if len(plan.Fields) == 0 || len(plan.Fields) > 2 {
				return ErrBadSnapshot
			}
			for _, parity := range plan.Fields {
				if parity != ParityTop && parity != ParityBottom {
					return ErrBadSnapshot
				}
			}
			if plan.Mode == ModeWeave && len(plan.Fields) != 2 {
				return ErrBadSnapshot
			}
			if plan.Mode == ModeSingle && len(plan.Fields) != 1 {
				return ErrBadSnapshot
			}
			rec.planned = true
			rec.plan = plan
		}
		frames[entry.Frame] = rec
	}

	weaveFrames := make([]int, 0, len(snap.WeaveFrames))
	seenWeave := make(map[int]bool, len(snap.WeaveFrames))
	for _, frame := range snap.WeaveFrames {
		if frame < 0 || seenWeave[frame] {
			return ErrBadSnapshot
		}
		seenWeave[frame] = true
		rec := frames[frame]
		if !rec.planned || rec.plan.Mode != ModeWeave {
			return ErrBadSnapshot
		}
		weaveFrames = append(weaveFrames, frame)
	}
	sort.Ints(weaveFrames)

	// All validation passed: swap the state in one step. The receiver's
	// construction configuration is retained; the snapshot's config is only
	// checked for recognizability.
	p.frames = frames
	p.weaveFrames = weaveFrames
	p.submitCursor = snap.SubmitCursor
	p.planCursor = snap.PlanCursor
	p.stats = snap.Stats
	return nil
}

// decideLocked applies the deterministic decision pipeline to one complete
// frame. window holds the ascending weave frame numbers before this frame.
func (p *FieldWeavePlanner) decideLocked(frame int, rec *frameState, window []int) FramePlan {
	first := p.leadingParity()
	second := p.trailingParity()
	firstField := rec.fields[first]
	secondField := rec.fields[second]

	motion := firstField.Motion
	if secondField.Motion > motion {
		motion = secondField.Motion
	}

	plan := FramePlan{Frame: frame, Motion: motion}
	leadingOnly := []FieldParity{first}

	// A frame with an unusable field cannot be woven; fall back to the
	// configured leading parity only (parities are never swapped).
	if !firstField.Valid || !secondField.Valid {
		plan.Mode = ModeSingle
		plan.Fields = leadingOnly
		plan.Reason = ReasonMissingField
		return plan
	}

	// Strictly above the threshold forces a single field; equality still
	// allows weaving.
	if motion > p.cfg.MotionThreshold {
		plan.Mode = ModeSingle
		plan.Fields = leadingOnly
		plan.Reason = ReasonMotionExceeded
		return plan
	}

	// A large intra-frame motion gap marks a cut between the two fields of
	// this same frame; fields of neighbouring frames are never cross-matched.
	if absInt(firstField.Motion-secondField.Motion) > p.cfg.CutDelta {
		plan.Mode = ModeSingle
		plan.Fields = leadingOnly
		plan.Reason = ReasonMotionCut
		return plan
	}

	// Rolling budget is a fail-closed gate: once the window already holds the
	// cap number of weaves, this frame degrades to a single field.
	if p.cfg.MaxWeavesPerWindow > 0 &&
		activeWeaveCount(window, frame, p.cfg.WindowFrames) >= p.cfg.MaxWeavesPerWindow {
		plan.Mode = ModeSingle
		plan.Fields = leadingOnly
		plan.Reason = ReasonBudgetExhausted
		return plan
	}

	plan.Mode = ModeWeave
	plan.Fields = []FieldParity{first, second}
	plan.Reason = ReasonWeave
	return plan
}

func (p *FieldWeavePlanner) recordPlanLocked(rec *frameState, plan FramePlan) {
	rec.planned = true
	rec.plan = plan
	p.stats.Frames++
	switch plan.Mode {
	case ModeWeave:
		p.stats.Weaved++
	case ModeSingle:
		p.stats.Single++
		if plan.Reason == ReasonBudgetExhausted {
			p.stats.BudgetDrops++
		}
	}
}

// advancePlanCursorLocked moves the contiguous planning cursor past every
// already-planned frame at its current position.
func (p *FieldWeavePlanner) advancePlanCursorLocked() {
	for {
		rec := p.frames[p.planCursor]
		if rec == nil || !rec.planned {
			return
		}
		p.planCursor++
	}
}

func (p *FieldWeavePlanner) leadingParity() FieldParity {
	if p.cfg.Order == OrderBottomFirst {
		return ParityBottom
	}
	return ParityTop
}

func (p *FieldWeavePlanner) trailingParity() FieldParity {
	if p.cfg.Order == OrderBottomFirst {
		return ParityTop
	}
	return ParityBottom
}

func validWeaveConfig(cfg WeaveConfig) bool {
	if cfg.Order != OrderTopFirst && cfg.Order != OrderBottomFirst {
		return false
	}
	if cfg.MotionThreshold < 0 || cfg.CutDelta < 0 || cfg.WindowFrames <= 0 {
		return false
	}
	// MaxWeavesPerWindow <= 0 means unlimited; any positive value caps the
	// number of weaves inside one rolling WindowFrames span.
	return true
}

func validFieldMetadata(field Field) bool {
	return field.Frame >= 0 &&
		(field.Parity == ParityTop || field.Parity == ParityBottom) &&
		field.Motion >= 0 && field.Motion <= 100
}

// activeWeaveCount counts weave records inside the rolling window of
// WindowFrames frames ending at frame: [frame-WindowFrames+1, frame].
func activeWeaveCount(window []int, frame, windowFrames int) int {
	lowerBound := frame - windowFrames
	count := 0
	for _, wovenFrame := range window {
		if wovenFrame > lowerBound && wovenFrame <= frame {
			count++
		}
	}
	return count
}

func absInt(value int) int {
	if value < 0 {
		return -value
	}
	return value
}

func cloneFramePlan(plan FramePlan) FramePlan {
	clone := plan
	if plan.Fields != nil {
		clone.Fields = append([]FieldParity(nil), plan.Fields...)
	}
	return clone
}

func rangeFrames(from, to int) []int {
	frames := make([]int, 0, to-from+1)
	for frame := from; ; {
		frames = append(frames, frame)
		if frame == to {
			break
		}
		frame++
	}
	return frames
}

// snapshotEnvelope is the versioned byte representation of planner state.
type snapshotEnvelope struct {
	Magic        string          `json:"magic"`
	Version      int             `json:"version"`
	Config       WeaveConfig     `json:"config"`
	SubmitCursor int             `json:"submit_cursor"`
	PlanCursor   int             `json:"plan_cursor"`
	WeaveFrames  []int           `json:"weave_frames"`
	Stats        PlannerStats    `json:"stats"`
	Frames       []frameSnapshot `json:"frames"`
}

type frameSnapshot struct {
	Frame   int        `json:"frame"`
	Fields  []Field    `json:"fields"`
	Planned bool       `json:"planned"`
	Plan    *FramePlan `json:"plan,omitempty"`
}
