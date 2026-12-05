package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while submitting fields and planning frame output.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrFieldOrder      = errors.New("field parity out of order")
	ErrFrameOutOfOrder = errors.New("frame out of order")
	ErrFrameMissing    = errors.New("frame fields missing")
	ErrFieldExists     = errors.New("field already submitted")
	ErrBadSnapshot     = errors.New("malformed planner snapshot")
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

// FieldWeavePlanner owns submitted fields, frame plans and the rolling weave
// window.
type FieldWeavePlanner struct {
	cfg WeaveConfig
	mu  sync.Mutex
}

// NewFieldWeavePlanner builds an empty planner from the given config.
func NewFieldWeavePlanner(cfg WeaveConfig) (*FieldWeavePlanner, error) {
	return nil, errNotImplemented
}

// Config returns the configuration the planner was built with.
func (p *FieldWeavePlanner) Config() WeaveConfig {
	return WeaveConfig{}
}

// SubmitField records one field of one frame.
func (p *FieldWeavePlanner) SubmitField(field Field) error {
	return errNotImplemented
}

// PlanFrame decides the output mode for one frame.
func (p *FieldWeavePlanner) PlanFrame(frame int) (FramePlan, error) {
	return FramePlan{}, errNotImplemented
}

// PlanRange plans a contiguous frame range atomically.
func (p *FieldWeavePlanner) PlanRange(from, to int) ([]FramePlan, error) {
	return nil, errNotImplemented
}

// Pending reports how many complete frames wait for a plan.
func (p *FieldWeavePlanner) Pending() int {
	return 0
}

// Stats reports plan, weave and budget counters.
func (p *FieldWeavePlanner) Stats() PlannerStats {
	return PlannerStats{}
}

// Reset clears fields, plans and counters but keeps the configuration.
func (p *FieldWeavePlanner) Reset() {}

// Snapshot exports fields, plans, the weave window and counters.
func (p *FieldWeavePlanner) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the planner state from a snapshot.
func (p *FieldWeavePlanner) Restore(data []byte) error {
	return errNotImplemented
}
