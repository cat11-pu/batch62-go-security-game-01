package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// ReverbTailPlanner owns per-source send levels, dry states and the live reverb
// tails advanced by consecutive block numbers.
type ReverbTailPlanner struct {
	cfg TailConfig
	mu  sync.Mutex
}

// NewReverbTailPlanner builds an empty planner with the given limits.
func NewReverbTailPlanner(cfg TailConfig) *ReverbTailPlanner {
	return &ReverbTailPlanner{cfg: cfg}
}

// Config returns the limits the planner was built with.
func (p *ReverbTailPlanner) Config() TailConfig {
	return p.cfg
}

// RegisterSource adds a source with an initial send level.
func (p *ReverbTailPlanner) RegisterSource(sourceID string, send int) error {
	return errNotImplemented
}

// SetSend replaces the send level of a registered source.
func (p *ReverbTailPlanner) SetSend(sourceID string, send int) error {
	return errNotImplemented
}

// StartDry marks a source as contributing dry sound from the given block on.
func (p *ReverbTailPlanner) StartDry(sourceID string, block uint64) error {
	return errNotImplemented
}

// StopDry stops dry sound and plans the tail of the source.
func (p *ReverbTailPlanner) StopDry(sourceID string, block uint64) error {
	return errNotImplemented
}

// AdvanceBlock advances the planner by one consecutive logical block.
func (p *ReverbTailPlanner) AdvanceBlock(block uint64) error {
	return errNotImplemented
}

// TailRemaining reports the remaining blocks of the live tail of a source.
func (p *ReverbTailPlanner) TailRemaining(sourceID string) (int, bool) {
	return 0, false
}

// DryBusLevel returns the sum of send levels of sources currently dry.
func (p *ReverbTailPlanner) DryBusLevel() int {
	return 0
}

// ActiveTails returns the number of live tails.
func (p *ReverbTailPlanner) ActiveTails() int {
	return 0
}

// Stats reports sources, dry sources, live tails, ended tails and the block
// water mark.
func (p *ReverbTailPlanner) Stats() TailStats {
	return TailStats{}
}

// Snapshot exports send levels, dry states, tails and the block water mark.
func (p *ReverbTailPlanner) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole planner state from a snapshot.
func (p *ReverbTailPlanner) Restore(data []byte) error {
	return errNotImplemented
}
