package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering attachments and committing resolve plans.
var (
	ErrInvalidRequest     = errors.New("invalid planner request")
	ErrAttachmentExists   = errors.New("attachment already registered")
	ErrAttachmentNotFound = errors.New("attachment not found")
	ErrFrameOrder         = errors.New("frame order violated")
	ErrFrameActive        = errors.New("frame already active")
	ErrFrameIdle          = errors.New("no active frame")
	ErrChannelExists      = errors.New("channel already active")
	ErrChannelNotFound    = errors.New("channel not active")
	ErrChannelOpen        = errors.New("channel still active")
	ErrBadSnapshot        = errors.New("malformed resolve snapshot")
)

// PlannerConfig carries the per-frame resolve budget.
type PlannerConfig struct {
	ResolveBudget int
}

// Attachment is one multisampled attachment description.
type Attachment struct {
	ID            string
	Samples       int
	TargetSamples int
}

// ResolveItem is one attachment resolve scheduled for a frame.
type ResolveItem struct {
	Frame      int
	Channel    string
	Attachment string
}

// ResolvePlan is the atomically committed plan of one frame.
type ResolvePlan struct {
	Frame      int
	Items      []ResolveItem
	Unresolved []string
}

// PlannerStats reports the counters accumulated across committed frames.
type PlannerStats struct {
	Frames      int
	Attachments int
	Channels    int
	Resolved    int
	Unresolved  int
}

// MsaaResolvePlanner owns the attachment table, the channel writes and the
// committed resolve plan.
type MsaaResolvePlanner struct {
	cfg PlannerConfig
}

// NewMsaaResolvePlanner builds a planner with the given configuration.
func NewMsaaResolvePlanner(cfg PlannerConfig) *MsaaResolvePlanner {
	return &MsaaResolvePlanner{cfg: cfg}
}

// Config returns the configuration the planner was built with.
func (p *MsaaResolvePlanner) Config() PlannerConfig {
	return p.cfg
}

// RegisterAttachment adds one attachment description.
func (p *MsaaResolvePlanner) RegisterAttachment(id string, samples, targetSamples int) error {
	return errNotImplemented
}

// BeginFrame starts one frame with a strictly increasing frame number.
func (p *MsaaResolvePlanner) BeginFrame(frame int) error {
	return errNotImplemented
}

// BeginChannel starts one channel inside the active frame.
func (p *MsaaResolvePlanner) BeginChannel(channelID string) error {
	return errNotImplemented
}

// Write records one channel write against an attachment.
func (p *MsaaResolvePlanner) Write(channelID, attachmentID string) error {
	return errNotImplemented
}

// EndChannel closes a channel and schedules its resolve items.
func (p *MsaaResolvePlanner) EndChannel(channelID string) error {
	return errNotImplemented
}

// EndFrame applies the resolve budget and commits the frame plan.
func (p *MsaaResolvePlanner) EndFrame() (ResolvePlan, error) {
	return ResolvePlan{}, errNotImplemented
}

// Plan returns the last committed resolve plan.
func (p *MsaaResolvePlanner) Plan() ResolvePlan {
	return ResolvePlan{}
}

// SetBudget changes the resolve budget between frames.
func (p *MsaaResolvePlanner) SetBudget(n int) error {
	return errNotImplemented
}

// Stats reports the accumulated planner counters.
func (p *MsaaResolvePlanner) Stats() PlannerStats {
	return PlannerStats{}
}

// Snapshot exports attachments, budget, plan and frame number.
func (p *MsaaResolvePlanner) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole planner state from a snapshot.
func (p *MsaaResolvePlanner) Restore(data []byte) error {
	return errNotImplemented
}
