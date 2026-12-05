package task

import (
	"encoding/json"
	"errors"
	"math/bits"
	"sort"
	"sync"
)

// Errors reported while establishing contexts and validating received
// sequence numbers.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrContextExists   = errors.New("context already exists")
	ErrNotEstablished  = errors.New("context not established")
	ErrContextBudget   = errors.New("context budget exhausted")
	ErrContextClosed   = errors.New("context closed")
	ErrEpochRetired    = errors.New("epoch retired")
	ErrEpochUnknown    = errors.New("unknown epoch")
	ErrInvalidSequence = errors.New("invalid sequence number")
	ErrReplay          = errors.New("replayed sequence number")
	ErrWindowJump      = errors.New("sequence jump beyond window")
	ErrPacketBudget    = errors.New("packet budget exhausted")
	ErrBadSnapshot     = errors.New("malformed OSCORE snapshot")
)

// OscoreConfig carries the replay window width, context budget and accepted
// packet budget.
type OscoreConfig struct {
	WindowSize   int
	MaxContexts  int
	PacketBudget int
}

// ReplayWindow is the visible state of one receive window.
type ReplayWindow struct {
	Highest uint64
	Count   int
	Bits    uint64
}

// OscoreContextInfo describes one security context.
type OscoreContextInfo struct {
	ContextID      string
	Epoch          int
	SenderSequence uint64
	PreviousEpoch  int
	Established    bool
	Closed         bool
	Switches       int
}

// ReceiveResult reports one receive attempt.
type ReceiveResult struct {
	Accepted bool
	Replay   bool
	Previous bool
	Epoch    int
	Sequence uint64
	Highest  uint64
}

// OscoreStats reports context and packet counters.
type OscoreStats struct {
	Contexts        int
	Established     int
	Accepted        int
	Rejected        int
	RetiredAccepted int
	Switches        int
}

const maxWindowSize = 64

// replayWindow is a sliding bitmap window. Bit i tracks sequence Highest-i.
type replayWindow struct {
	highest uint64
	bits    uint64
}

func (w replayWindow) count() int {
	return bits.OnesCount64(w.bits)
}

// oscoreContext is the mutable state of one security context.
type oscoreContext struct {
	id              string
	epoch           int
	senderSeq       uint64
	current         replayWindow
	hasPrevious     bool
	previousEpoch   int
	previous        replayWindow
	closed          bool
	switches        int
	accepted        int
	rejected        int
	retiredAccepted int
}

// OscoreContextGuard owns OSCORE security contexts, sender sequences and the
// replay windows used for current and read-only epochs.
type OscoreContextGuard struct {
	cfg      OscoreConfig
	mu       sync.Mutex
	contexts map[string]*oscoreContext
}

// NewOscoreContextGuard builds an empty guard with the given configuration.
func NewOscoreContextGuard(cfg OscoreConfig) *OscoreContextGuard {
	return &OscoreContextGuard{cfg: cfg, contexts: make(map[string]*oscoreContext)}
}

// Config returns the limits the guard was built with.
func (g *OscoreContextGuard) Config() OscoreConfig {
	return g.cfg
}

func (g *OscoreContextGuard) windowSize() uint64 {
	size := g.cfg.WindowSize
	if size <= 0 || size > maxWindowSize {
		return maxWindowSize
	}
	return uint64(size)
}

func (g *OscoreContextGuard) establishedCount() int {
	count := 0
	for _, ctx := range g.contexts {
		if !ctx.closed {
			count++
		}
	}
	return count
}

// Establish creates one security context at the given epoch.
func (g *OscoreContextGuard) Establish(contextID string, epoch int) error {
	if contextID == "" || epoch <= 0 {
		return ErrInvalidRequest
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.contexts[contextID]; ok {
		return ErrContextExists
	}
	if g.cfg.MaxContexts > 0 && g.establishedCount() >= g.cfg.MaxContexts {
		return ErrContextBudget
	}
	g.contexts[contextID] = &oscoreContext{id: contextID, epoch: epoch}
	return nil
}

// SwitchEpoch retires the current epoch into a read-only window and starts the
// next epoch.
func (g *OscoreContextGuard) SwitchEpoch(contextID string) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	ctx, ok := g.contexts[contextID]
	if !ok {
		return 0, ErrNotEstablished
	}
	if ctx.closed {
		return 0, ErrContextClosed
	}
	ctx.previous = ctx.current
	ctx.previousEpoch = ctx.epoch
	ctx.hasPrevious = true
	ctx.epoch++
	ctx.current = replayWindow{}
	ctx.senderSeq = 0
	ctx.switches++
	return ctx.epoch, nil
}

// NextSenderSequence consumes and returns the next sending sequence number of
// the current epoch.
func (g *OscoreContextGuard) NextSenderSequence(contextID string) (uint64, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	ctx, ok := g.contexts[contextID]
	if !ok {
		return 0, ErrNotEstablished
	}
	if ctx.closed {
		return 0, ErrContextClosed
	}
	ctx.senderSeq++
	return ctx.senderSeq, nil
}

func (g *OscoreContextGuard) budgetExceeded(ctx *oscoreContext) bool {
	return g.cfg.PacketBudget > 0 && ctx.accepted+ctx.retiredAccepted >= g.cfg.PacketBudget
}

// Receive validates one received sequence number for the given epoch.
func (g *OscoreContextGuard) Receive(contextID string, epoch int, sequence uint64) (ReceiveResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	ctx, ok := g.contexts[contextID]
	if !ok {
		return ReceiveResult{}, ErrNotEstablished
	}
	if ctx.closed {
		return ReceiveResult{}, ErrContextClosed
	}
	result := ReceiveResult{Epoch: epoch, Sequence: sequence}
	if sequence == 0 {
		ctx.rejected++
		return result, ErrInvalidSequence
	}
	window := g.windowSize()
	switch {
	case epoch == ctx.epoch:
		return g.receiveCurrent(ctx, sequence, window, result)
	case ctx.hasPrevious && epoch == ctx.previousEpoch:
		return g.receivePrevious(ctx, sequence, window, result)
	case epoch < ctx.epoch:
		ctx.rejected++
		return result, ErrEpochRetired
	default:
		ctx.rejected++
		return result, ErrEpochUnknown
	}
}

func (g *OscoreContextGuard) receiveCurrent(ctx *oscoreContext, sequence uint64, window uint64, result ReceiveResult) (ReceiveResult, error) {
	if sequence > ctx.current.highest {
		jump := sequence - ctx.current.highest
		if jump > window {
			ctx.rejected++
			return result, ErrWindowJump
		}
		if g.budgetExceeded(ctx) {
			ctx.rejected++
			return result, ErrPacketBudget
		}
		ctx.current.bits = (ctx.current.bits << jump) | 1
		ctx.current.highest = sequence
		ctx.accepted++
		result.Accepted = true
		result.Highest = ctx.current.highest
		return result, nil
	}
	offset := ctx.current.highest - sequence
	if offset >= window {
		ctx.rejected++
		result.Replay = true
		return result, ErrReplay
	}
	mask := uint64(1) << offset
	if ctx.current.bits&mask != 0 {
		ctx.rejected++
		result.Replay = true
		return result, ErrReplay
	}
	if g.budgetExceeded(ctx) {
		ctx.rejected++
		return result, ErrPacketBudget
	}
	ctx.current.bits |= mask
	ctx.accepted++
	result.Accepted = true
	result.Highest = ctx.current.highest
	return result, nil
}

func (g *OscoreContextGuard) receivePrevious(ctx *oscoreContext, sequence uint64, window uint64, result ReceiveResult) (ReceiveResult, error) {
	if sequence > ctx.previous.highest {
		ctx.rejected++
		return result, ErrEpochRetired
	}
	offset := ctx.previous.highest - sequence
	if offset >= window {
		ctx.rejected++
		return result, ErrEpochRetired
	}
	mask := uint64(1) << offset
	if ctx.previous.bits&mask != 0 {
		ctx.rejected++
		return result, ErrEpochRetired
	}
	if g.budgetExceeded(ctx) {
		ctx.rejected++
		return result, ErrPacketBudget
	}
	ctx.previous.bits |= mask
	ctx.retiredAccepted++
	result.Accepted = true
	result.Previous = true
	result.Highest = ctx.previous.highest
	return result, nil
}

// Window returns the current receive window of one context.
func (g *OscoreContextGuard) Window(contextID string) (ReplayWindow, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	ctx, ok := g.contexts[contextID]
	if !ok || ctx.closed {
		return ReplayWindow{}, false
	}
	return ReplayWindow{
		Highest: ctx.current.highest,
		Count:   ctx.current.count(),
		Bits:    ctx.current.bits,
	}, true
}

// Lookup returns the state summary of one context.
func (g *OscoreContextGuard) Lookup(contextID string) (OscoreContextInfo, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	ctx, ok := g.contexts[contextID]
	if !ok {
		return OscoreContextInfo{}, false
	}
	return OscoreContextInfo{
		ContextID:      ctx.id,
		Epoch:          ctx.epoch,
		SenderSequence: ctx.senderSeq,
		PreviousEpoch:  ctx.previousEpoch,
		Established:    !ctx.closed,
		Closed:         ctx.closed,
		Switches:       ctx.switches,
	}, true
}

// Close closes one context. Closing twice is accepted.
func (g *OscoreContextGuard) Close(contextID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	ctx, ok := g.contexts[contextID]
	if !ok {
		return ErrNotEstablished
	}
	ctx.closed = true
	return nil
}

// Stats reports context, packet and epoch counters.
func (g *OscoreContextGuard) Stats() OscoreStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	stats := OscoreStats{Contexts: len(g.contexts)}
	for _, ctx := range g.contexts {
		if !ctx.closed {
			stats.Established++
		}
		stats.Accepted += ctx.accepted
		stats.Rejected += ctx.rejected
		stats.RetiredAccepted += ctx.retiredAccepted
		stats.Switches += ctx.switches
	}
	return stats
}

const snapshotMagic = "oscore-context-guard/v1"

type snapshotWindow struct {
	Highest uint64 `json:"highest"`
	Bits    uint64 `json:"bits"`
}

type snapshotContext struct {
	ContextID       string         `json:"context_id"`
	Epoch           int            `json:"epoch"`
	SenderSequence  uint64         `json:"sender_sequence"`
	Current         snapshotWindow `json:"current"`
	HasPrevious     bool           `json:"has_previous"`
	PreviousEpoch   int            `json:"previous_epoch"`
	Previous        snapshotWindow `json:"previous"`
	Closed          bool           `json:"closed"`
	Switches        int            `json:"switches"`
	Accepted        int            `json:"accepted"`
	Rejected        int            `json:"rejected"`
	RetiredAccepted int            `json:"retired_accepted"`
}

type snapshot struct {
	Magic    string            `json:"magic"`
	Config   OscoreConfig      `json:"config"`
	Contexts []snapshotContext `json:"contexts"`
}

// Snapshot exports contexts, epochs, sender sequences, windows and counters.
func (g *OscoreContextGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	ids := make([]string, 0, len(g.contexts))
	for id := range g.contexts {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	snap := snapshot{
		Magic:    snapshotMagic,
		Config:   g.cfg,
		Contexts: make([]snapshotContext, 0, len(ids)),
	}
	for _, id := range ids {
		ctx := g.contexts[id]
		snap.Contexts = append(snap.Contexts, snapshotContext{
			ContextID:      ctx.id,
			Epoch:          ctx.epoch,
			SenderSequence: ctx.senderSeq,
			Current: snapshotWindow{
				Highest: ctx.current.highest,
				Bits:    ctx.current.bits,
			},
			HasPrevious:   ctx.hasPrevious,
			PreviousEpoch: ctx.previousEpoch,
			Previous: snapshotWindow{
				Highest: ctx.previous.highest,
				Bits:    ctx.previous.bits,
			},
			Closed:          ctx.closed,
			Switches:        ctx.switches,
			Accepted:        ctx.accepted,
			Rejected:        ctx.rejected,
			RetiredAccepted: ctx.retiredAccepted,
		})
	}
	return json.Marshal(snap)
}

func validSnapshotWindow(w snapshotWindow, window uint64) bool {
	if w.Highest == 0 {
		return w.Bits == 0
	}
	if w.Bits&1 == 0 {
		return false
	}
	if window < maxWindowSize && w.Bits>>window != 0 {
		return false
	}
	return true
}

// Restore replaces the whole guard state from a snapshot.
func (g *OscoreContextGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snap snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Magic != snapshotMagic {
		return ErrBadSnapshot
	}
	window := snap.Config.WindowSize
	if window <= 0 || window > maxWindowSize {
		window = maxWindowSize
	}
	contexts := make(map[string]*oscoreContext, len(snap.Contexts))
	for _, entry := range snap.Contexts {
		if entry.ContextID == "" || entry.Epoch <= 0 {
			return ErrBadSnapshot
		}
		if _, ok := contexts[entry.ContextID]; ok {
			return ErrBadSnapshot
		}
		if entry.HasPrevious && (entry.PreviousEpoch <= 0 || entry.PreviousEpoch >= entry.Epoch) {
			return ErrBadSnapshot
		}
		if !validSnapshotWindow(entry.Current, uint64(window)) ||
			(entry.HasPrevious && !validSnapshotWindow(entry.Previous, uint64(window))) {
			return ErrBadSnapshot
		}
		contexts[entry.ContextID] = &oscoreContext{
			id:        entry.ContextID,
			epoch:     entry.Epoch,
			senderSeq: entry.SenderSequence,
			current: replayWindow{
				highest: entry.Current.Highest,
				bits:    entry.Current.Bits,
			},
			hasPrevious:   entry.HasPrevious,
			previousEpoch: entry.PreviousEpoch,
			previous: replayWindow{
				highest: entry.Previous.Highest,
				bits:    entry.Previous.Bits,
			},
			closed:          entry.Closed,
			switches:        entry.Switches,
			accepted:        entry.Accepted,
			rejected:        entry.Rejected,
			retiredAccepted: entry.RetiredAccepted,
		}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = snap.Config
	g.contexts = contexts
	return nil
}
