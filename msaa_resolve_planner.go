package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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

type channelState struct {
	active  bool
	writes  []string
	written map[string]struct{}
}

type resolveCandidate struct {
	channel    string
	attachment string
}

const snapshotMagic = "msaa-resolve-planner-v1"

type plannerSnapshot struct {
	Magic       string        `json:"magic"`
	Version     int           `json:"version"`
	Config      PlannerConfig `json:"config"`
	Attachments []Attachment  `json:"attachments"`
	LastFrame   int           `json:"lastFrame"`
	Plan        ResolvePlan   `json:"plan"`
	Stats       PlannerStats  `json:"stats"`
}

// MsaaResolvePlanner owns the attachment table, the channel writes and the
// committed resolve plan.
type MsaaResolvePlanner struct {
	mu sync.Mutex

	cfg PlannerConfig

	attachments map[string]Attachment
	attachOrder []string
	attachIndex map[string]int

	lastFrame int

	active   bool
	frame    int
	channels map[string]*channelState

	pending []resolveCandidate
	claimed map[string]struct{}

	plan  ResolvePlan
	stats PlannerStats
}

// NewMsaaResolvePlanner builds a planner with the given configuration.
func NewMsaaResolvePlanner(cfg PlannerConfig) *MsaaResolvePlanner {
	if cfg.ResolveBudget < 0 {
		cfg.ResolveBudget = 0
	}
	return &MsaaResolvePlanner{
		cfg:         cfg,
		attachments: make(map[string]Attachment),
		attachIndex: make(map[string]int),
		lastFrame:   -1,
	}
}

// Config returns the configuration the planner was built with.
func (p *MsaaResolvePlanner) Config() PlannerConfig {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cfg
}

// RegisterAttachment adds one attachment description.
func (p *MsaaResolvePlanner) RegisterAttachment(id string, samples, targetSamples int) error {
	if strings.TrimSpace(id) == "" || samples < 1 || targetSamples < 0 {
		return ErrInvalidRequest
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if p.active {
		return ErrFrameActive
	}
	if _, exists := p.attachments[id]; exists {
		return ErrAttachmentExists
	}

	p.attachments[id] = Attachment{ID: id, Samples: samples, TargetSamples: targetSamples}
	p.attachIndex[id] = len(p.attachOrder)
	p.attachOrder = append(p.attachOrder, id)
	return nil
}

// BeginFrame starts one frame with a strictly increasing frame number.
func (p *MsaaResolvePlanner) BeginFrame(frame int) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.active {
		return ErrFrameActive
	}
	if frame <= p.lastFrame {
		return ErrFrameOrder
	}

	p.active = true
	p.frame = frame
	p.channels = make(map[string]*channelState)
	p.pending = nil
	p.claimed = make(map[string]struct{})
	return nil
}

// BeginChannel starts one channel inside the active frame.
func (p *MsaaResolvePlanner) BeginChannel(channelID string) error {
	if strings.TrimSpace(channelID) == "" {
		return ErrInvalidRequest
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if !p.active {
		return ErrFrameIdle
	}
	if _, exists := p.channels[channelID]; exists {
		return ErrChannelExists
	}

	p.channels[channelID] = &channelState{
		active:  true,
		written: make(map[string]struct{}),
	}
	return nil
}

// Write records one channel write against an attachment.
func (p *MsaaResolvePlanner) Write(channelID, attachmentID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if !p.active {
		return ErrFrameIdle
	}
	ch, ok := p.channels[channelID]
	if !ok || !ch.active {
		return ErrChannelNotFound
	}
	if _, exists := p.attachments[attachmentID]; !exists {
		return ErrAttachmentNotFound
	}
	if _, exists := ch.written[attachmentID]; exists {
		return nil
	}

	ch.written[attachmentID] = struct{}{}
	ch.writes = append(ch.writes, attachmentID)
	return nil
}

// EndChannel closes a channel and schedules its resolve items.
func (p *MsaaResolvePlanner) EndChannel(channelID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if !p.active {
		return ErrFrameIdle
	}
	ch, ok := p.channels[channelID]
	if !ok || !ch.active {
		return ErrChannelNotFound
	}
	ch.active = false

	ids := append([]string(nil), ch.writes...)
	sort.Slice(ids, func(i, j int) bool {
		return p.attachIndex[ids[i]] < p.attachIndex[ids[j]]
	})

	for _, id := range ids {
		att := p.attachments[id]
		if att.Samples <= att.TargetSamples {
			continue
		}
		if _, done := p.claimed[id]; done {
			continue
		}
		p.claimed[id] = struct{}{}
		p.pending = append(p.pending, resolveCandidate{
			channel:    channelID,
			attachment: id,
		})
	}
	return nil
}

// EndFrame applies the resolve budget and commits the frame plan.
func (p *MsaaResolvePlanner) EndFrame() (ResolvePlan, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if !p.active {
		return ResolvePlan{}, ErrFrameIdle
	}
	for _, ch := range p.channels {
		if ch.active {
			return ResolvePlan{}, ErrChannelOpen
		}
	}

	limit := p.cfg.ResolveBudget
	if limit > len(p.pending) {
		limit = len(p.pending)
	}

	var items []ResolveItem
	if limit > 0 {
		items = make([]ResolveItem, 0, limit)
		for _, cand := range p.pending[:limit] {
			items = append(items, ResolveItem{
				Frame:      p.frame,
				Channel:    cand.channel,
				Attachment: cand.attachment,
			})
		}
	}

	var unresolved []string
	if limit < len(p.pending) {
		unresolved = make([]string, 0, len(p.pending)-limit)
		for _, cand := range p.pending[limit:] {
			unresolved = append(unresolved, cand.attachment)
		}
	}

	committed := ResolvePlan{
		Frame:      p.frame,
		Items:      items,
		Unresolved: unresolved,
	}

	p.plan = clonePlan(committed)
	p.lastFrame = p.frame
	p.stats.Frames++
	p.stats.Channels += len(p.channels)
	p.stats.Resolved += len(items)
	p.stats.Unresolved += len(unresolved)

	p.active = false
	p.channels = nil
	p.pending = nil
	p.claimed = nil

	return clonePlan(committed), nil
}

// Plan returns the last committed resolve plan.
func (p *MsaaResolvePlanner) Plan() ResolvePlan {
	p.mu.Lock()
	defer p.mu.Unlock()
	return clonePlan(p.plan)
}

// SetBudget changes the resolve budget between frames.
func (p *MsaaResolvePlanner) SetBudget(n int) error {
	if n < 0 {
		return ErrInvalidRequest
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if p.active {
		return ErrFrameActive
	}
	p.cfg.ResolveBudget = n
	return nil
}

// Stats reports the accumulated planner counters.
func (p *MsaaResolvePlanner) Stats() PlannerStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	stats := p.stats
	stats.Attachments = len(p.attachments)
	return stats
}

// Snapshot exports attachments, budget, plan and frame number.
func (p *MsaaResolvePlanner) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.active {
		return nil, ErrFrameActive
	}

	attachments := make([]Attachment, 0, len(p.attachOrder))
	for _, id := range p.attachOrder {
		attachments = append(attachments, p.attachments[id])
	}

	snap := plannerSnapshot{
		Magic:       snapshotMagic,
		Version:     1,
		Config:      p.cfg,
		Attachments: attachments,
		LastFrame:   p.lastFrame,
		Plan:        clonePlan(p.plan),
		Stats:       p.stats,
	}
	data, err := json.Marshal(snap)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore replaces the whole planner state from a snapshot.
func (p *MsaaResolvePlanner) Restore(data []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snap plannerSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Magic != snapshotMagic || snap.Version != 1 {
		return ErrBadSnapshot
	}
	if snap.Config.ResolveBudget < 0 {
		return ErrBadSnapshot
	}

	attachments := make(map[string]Attachment, len(snap.Attachments))
	order := make([]string, 0, len(snap.Attachments))
	index := make(map[string]int, len(snap.Attachments))
	for _, att := range snap.Attachments {
		if strings.TrimSpace(att.ID) == "" || att.Samples < 1 || att.TargetSamples < 0 {
			return ErrBadSnapshot
		}
		if _, exists := attachments[att.ID]; exists {
			return ErrBadSnapshot
		}
		attachments[att.ID] = att
		index[att.ID] = len(order)
		order = append(order, att.ID)
	}

	if p.active {
		return ErrFrameActive
	}

	p.cfg = snap.Config
	p.attachments = attachments
	p.attachOrder = order
	p.attachIndex = index
	p.lastFrame = snap.LastFrame
	p.plan = clonePlan(snap.Plan)
	p.stats = snap.Stats
	p.stats.Attachments = len(attachments)

	p.active = false
	p.frame = 0
	p.channels = nil
	p.pending = nil
	p.claimed = nil
	return nil
}

func clonePlan(plan ResolvePlan) ResolvePlan {
	var items []ResolveItem
	if len(plan.Items) > 0 {
		items = make([]ResolveItem, len(plan.Items))
		copy(items, plan.Items)
	}
	var unresolved []string
	if len(plan.Unresolved) > 0 {
		unresolved = make([]string, len(plan.Unresolved))
		copy(unresolved, plan.Unresolved)
	}
	return ResolvePlan{Frame: plan.Frame, Items: items, Unresolved: unresolved}
}
