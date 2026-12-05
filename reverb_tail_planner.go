package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

// Errors reported while planning reverb tails.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrSourceExists   = errors.New("source already registered")
	ErrSourceNotFound = errors.New("source not found")
	ErrAlreadyDry     = errors.New("source is already dry")
	ErrNotDry         = errors.New("source is not dry")
	ErrBlockOrder     = errors.New("block order violated")
	ErrBadSnapshot    = errors.New("malformed reverb tail snapshot")
)

// TailConfig carries the send ceiling, the tail length in blocks and the
// number of concurrently live tails.
type TailConfig struct {
	SendMax    int
	TailBlocks int
	MaxTails   int
}

// TailStats reports the planner occupancy.
type TailStats struct {
	Sources     int
	DrySources  int
	ActiveTails int
	EndedTails  int
	LastBlock   uint64
}

// tail is one live reverb tail owned by a source.
type tail struct {
	startBlock uint64
	remaining  int
	send       int
}

// source tracks the send level, the dry state and the optional live tail of
// one registered source.
type source struct {
	send int
	dry  bool
	tail *tail
}

// ReverbTailPlanner owns per-source send levels, dry states and the live reverb
// tails advanced by consecutive block numbers.
type ReverbTailPlanner struct {
	cfg        TailConfig
	mu         sync.Mutex
	sources    map[string]*source
	endedTails int
	lastBlock  uint64
	hasBlock   bool
}

// NewReverbTailPlanner builds an empty planner with the given limits.
func NewReverbTailPlanner(cfg TailConfig) *ReverbTailPlanner {
	return &ReverbTailPlanner{cfg: cfg, sources: make(map[string]*source)}
}

// Config returns the limits the planner was built with.
func (p *ReverbTailPlanner) Config() TailConfig {
	return p.cfg
}

func (p *ReverbTailPlanner) validConfig() bool {
	return p.cfg.SendMax > 0 && p.cfg.TailBlocks > 0 && p.cfg.MaxTails > 0
}

func (p *ReverbTailPlanner) validSend(send int) bool {
	return send >= 0 && send <= p.cfg.SendMax
}

// RegisterSource adds a source with an initial send level.
func (p *ReverbTailPlanner) RegisterSource(sourceID string, send int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.validConfig() || strings.TrimSpace(sourceID) == "" || !p.validSend(send) {
		return ErrInvalidRequest
	}
	if _, ok := p.sources[sourceID]; ok {
		return ErrSourceExists
	}
	p.sources[sourceID] = &source{send: send}
	return nil
}

// SetSend replaces the send level of a registered source. A live tail follows
// the new level; dropping the send to zero ends the tail at once.
func (p *ReverbTailPlanner) SetSend(sourceID string, send int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	src, ok := p.sources[sourceID]
	if !ok {
		return ErrSourceNotFound
	}
	if !p.validSend(send) {
		return ErrInvalidRequest
	}
	src.send = send
	if src.tail != nil {
		if send == 0 {
			src.tail = nil
			p.endedTails++
		} else {
			src.tail.send = send
		}
	}
	return nil
}

// StartDry marks a source as contributing dry sound from the given block on.
func (p *ReverbTailPlanner) StartDry(sourceID string, block uint64) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	src, ok := p.sources[sourceID]
	if !ok {
		return ErrSourceNotFound
	}
	if src.dry {
		return ErrAlreadyDry
	}
	src.dry = true
	p.lastBlock = block
	p.hasBlock = true
	return nil
}

// StopDry stops dry sound and plans the tail of the source.
func (p *ReverbTailPlanner) StopDry(sourceID string, block uint64) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	src, ok := p.sources[sourceID]
	if !ok {
		return ErrSourceNotFound
	}
	if !src.dry {
		return ErrNotDry
	}
	src.dry = false
	p.lastBlock = block
	p.hasBlock = true
	if src.send == 0 {
		return nil
	}
	if src.tail != nil {
		src.tail.remaining = p.cfg.TailBlocks
		src.tail.send = src.send
		return nil
	}
	if p.activeTailsLocked() >= p.cfg.MaxTails {
		p.evictOldestLocked()
	}
	src.tail = &tail{startBlock: block, remaining: p.cfg.TailBlocks, send: src.send}
	return nil
}

// evictOldestLocked ends the live tail with the earliest start block; ties are
// broken by the lexicographically smallest source identifier.
func (p *ReverbTailPlanner) evictOldestLocked() {
	victim := ""
	var victimTail *tail
	for id, src := range p.sources {
		if src.tail == nil {
			continue
		}
		if victim == "" || src.tail.startBlock < victimTail.startBlock ||
			(src.tail.startBlock == victimTail.startBlock && id < victim) {
			victim = id
			victimTail = src.tail
		}
	}
	if victim != "" {
		p.sources[victim].tail = nil
		p.endedTails++
	}
}

// AdvanceBlock advances the planner by one consecutive logical block.
func (p *ReverbTailPlanner) AdvanceBlock(block uint64) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.hasBlock && block != p.lastBlock+1 {
		return ErrBlockOrder
	}
	p.lastBlock = block
	p.hasBlock = true
	for _, src := range p.sources {
		if src.tail == nil {
			continue
		}
		src.tail.remaining--
		if src.tail.remaining <= 0 {
			src.tail = nil
			p.endedTails++
		}
	}
	return nil
}

// TailRemaining reports the remaining blocks of the live tail of a source.
func (p *ReverbTailPlanner) TailRemaining(sourceID string) (int, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	src, ok := p.sources[sourceID]
	if !ok || src.tail == nil {
		return 0, false
	}
	return src.tail.remaining, true
}

// DryBusLevel returns the sum of send levels of sources currently dry.
func (p *ReverbTailPlanner) DryBusLevel() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	level := 0
	for _, src := range p.sources {
		if src.dry {
			level += src.send
		}
	}
	return level
}

func (p *ReverbTailPlanner) activeTailsLocked() int {
	count := 0
	for _, src := range p.sources {
		if src.tail != nil {
			count++
		}
	}
	return count
}

// ActiveTails returns the number of live tails.
func (p *ReverbTailPlanner) ActiveTails() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.activeTailsLocked()
}

// Stats reports sources, dry sources, live tails, ended tails and the block
// water mark.
func (p *ReverbTailPlanner) Stats() TailStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	stats := TailStats{
		Sources:     len(p.sources),
		ActiveTails: p.activeTailsLocked(),
		EndedTails:  p.endedTails,
		LastBlock:   p.lastBlock,
	}
	for _, src := range p.sources {
		if src.dry {
			stats.DrySources++
		}
	}
	return stats
}

const snapshotVersion = 1

type snapshotTail struct {
	StartBlock uint64 `json:"startBlock"`
	Remaining  int    `json:"remaining"`
	Send       int    `json:"send"`
}

type snapshotSource struct {
	Send int           `json:"send"`
	Dry  bool          `json:"dry"`
	Tail *snapshotTail `json:"tail,omitempty"`
}

type snapshot struct {
	Version    int                       `json:"version"`
	LastBlock  uint64                    `json:"lastBlock"`
	HasBlock   bool                      `json:"hasBlock"`
	EndedTails int                       `json:"endedTails"`
	Sources    map[string]snapshotSource `json:"sources"`
}

// Snapshot exports send levels, dry states, tails and the block water mark.
func (p *ReverbTailPlanner) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	snap := snapshot{
		Version:    snapshotVersion,
		LastBlock:  p.lastBlock,
		HasBlock:   p.hasBlock,
		EndedTails: p.endedTails,
		Sources:    make(map[string]snapshotSource, len(p.sources)),
	}
	for id, src := range p.sources {
		entry := snapshotSource{Send: src.send, Dry: src.dry}
		if src.tail != nil {
			entry.Tail = &snapshotTail{
				StartBlock: src.tail.startBlock,
				Remaining:  src.tail.remaining,
				Send:       src.tail.send,
			}
		}
		snap.Sources[id] = entry
	}
	return json.Marshal(snap)
}

// Restore replaces the whole planner state from a snapshot.
func (p *ReverbTailPlanner) Restore(data []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snap snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Version != snapshotVersion || snap.EndedTails < 0 {
		return ErrBadSnapshot
	}
	sources := make(map[string]*source, len(snap.Sources))
	for id, entry := range snap.Sources {
		if strings.TrimSpace(id) == "" || !p.validSend(entry.Send) {
			return ErrBadSnapshot
		}
		src := &source{send: entry.Send, dry: entry.Dry}
		if entry.Tail != nil {
			if entry.Tail.Remaining < 1 || entry.Tail.Remaining > p.cfg.TailBlocks ||
				!p.validSend(entry.Tail.Send) {
				return ErrBadSnapshot
			}
			src.tail = &tail{
				startBlock: entry.Tail.StartBlock,
				remaining:  entry.Tail.Remaining,
				send:       entry.Tail.Send,
			}
		}
		sources[id] = src
	}
	p.sources = sources
	p.endedTails = snap.EndedTails
	p.lastBlock = snap.LastBlock
	p.hasBlock = snap.HasBlock
	return nil
}
