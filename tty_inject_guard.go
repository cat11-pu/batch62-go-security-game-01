package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Errors reported while registering terminals, checking injection ownership
// and advancing the per-window budgets.
var (
	ErrInvalidRequest   = errors.New("invalid terminal request")
	ErrTerminalExists   = errors.New("terminal already exists")
	ErrTerminalUnknown  = errors.New("terminal not found")
	ErrTerminalClosed   = errors.New("terminal is closed")
	ErrNoControllingTTY = errors.New("process has no controlling terminal")
	ErrSessionMismatch  = errors.New("process session does not match the terminal")
	ErrNotOwner         = errors.New("process user does not own the terminal")
	ErrNotForeground    = errors.New("process group is not in the foreground")
	ErrBudgetExhausted  = errors.New("injection byte budget exhausted")
	ErrRequestBudget    = errors.New("injection request budget exhausted")
	ErrBadSnapshot      = errors.New("malformed terminal snapshot")
)

// TtyConfig carries the per-window byte and request bounds and the logical
// window span. Non-positive bounds mean no bound; a non-positive span is
// treated as one tick.
type TtyConfig struct {
	MaxBytesPerWindow    int
	MaxRequestsPerWindow int
	WindowTicks          int64
}

// ProcessInfo describes one process that asks to inject input.
type ProcessInfo struct {
	ProcessID         string
	User              string
	SessionID         string
	Pgrp              string
	HasControllingTTY bool
}

// TerminalInfo describes one terminal at registration time.
type TerminalInfo struct {
	TerminalID     string
	Owner          string
	SessionID      string
	ForegroundPgrp string
}

// InjectRequest is one request to inject bytes into a terminal.
type InjectRequest struct {
	TerminalID string
	Process    ProcessInfo
	Data       []byte
}

// InjectReceipt records one accepted injection.
type InjectReceipt struct {
	TerminalID string
	Window     int64
	Bytes      int
	Remaining  int
}

// TtyStats reports terminal, injection and rejection counters.
type TtyStats struct {
	Terminals  int
	Injections int
	Bytes      int
	Rejected   int
}

const (
	snapshotMagic   = "gsb-tty-inject-guard-snapshot/1\n"
	snapshotVersion = 1

	rejectInvalidRequest  = "invalid_request"
	rejectTerminalUnknown = "terminal_unknown"
	rejectTerminalClosed  = "terminal_closed"
	rejectNoControlTTY    = "no_controlling_tty"
	rejectSessionMismatch = "session_mismatch"
	rejectNotOwner        = "not_owner"
	rejectNotForeground   = "not_foreground"
	rejectBudgetExhausted = "byte_budget_exhausted"
	rejectRequestBudget   = "request_budget_exhausted"
)

// terminalState is the mutable per-terminal record: identity and session
// bindings, the closed flag, the byte input buffer and the per-window
// budget counters.
type terminalState struct {
	id             string
	owner          string
	sessionID      string
	foregroundPgrp string
	closed         bool
	buffer         []byte

	window       int64
	bytesUsed    int
	requestsUsed int
}

// snapshotEnvelope is the versioned, self-describing snapshot payload. The
// magic prefix makes unrelated byte streams recognizable as bad snapshots.
type snapshotEnvelope struct {
	Version       int                     `json:"version"`
	Tick          int64                   `json:"tick"`
	Counters      snapshotCounters        `json:"counters"`
	RejectReasons map[string]int          `json:"reject_reasons,omitempty"`
	Terminals     []terminalSnapshotEntry `json:"terminals"`
}

type snapshotCounters struct {
	Injections int `json:"injections"`
	Bytes      int `json:"bytes"`
	Rejected   int `json:"rejected"`
}

type terminalSnapshotEntry struct {
	TerminalID     string `json:"terminal_id"`
	Owner          string `json:"owner"`
	SessionID      string `json:"session_id"`
	ForegroundPgrp string `json:"foreground_pgrp"`
	Closed         bool   `json:"closed"`
	InputBuffer    []byte `json:"input_buffer"`
	Window         int64  `json:"window"`
	BytesUsed      int    `json:"bytes_used"`
	RequestsUsed   int    `json:"requests_used"`
}

// TtyInjectGuard owns terminal state, input buffers and per-window budgets.
type TtyInjectGuard struct {
	cfg TtyConfig

	mu        sync.Mutex
	tick      int64
	terminals map[string]*terminalState

	injections    int
	bytesAccepted int
	rejected      int

	rejectReasons map[string]int
}

// NewTtyInjectGuard builds an empty guard with the given bounds.
func NewTtyInjectGuard(cfg TtyConfig) *TtyInjectGuard {
	return &TtyInjectGuard{
		cfg:           cfg,
		terminals:     make(map[string]*terminalState),
		rejectReasons: make(map[string]int),
	}
}

// Config returns the bounds the guard was built with.
func (g *TtyInjectGuard) Config() TtyConfig {
	return g.cfg
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

// windowSpan returns the effective logical window span. A non-positive span
// is treated as one tick, as documented on TtyConfig.
func (g *TtyInjectGuard) windowSpan() int64 {
	if g.cfg.WindowTicks <= 0 {
		return 1
	}
	return g.cfg.WindowTicks
}

// windowNumber maps a logical tick to its window index. Negative time is
// clamped to zero before integer division.
func windowNumber(tick, span int64) int64 {
	if tick < 0 {
		tick = 0
	}
	return tick / span
}

func (g *TtyInjectGuard) currentWindowLocked() int64 {
	return windowNumber(g.tick, g.windowSpan())
}

// rollWindowLocked moves the terminal's budget counters into the given
// window, resetting both budgets exactly once on a window crossing.
func (t *terminalState) rollWindowLocked(window int64) {
	if t.window != window {
		t.window = window
		t.bytesUsed = 0
		t.requestsUsed = 0
	}
}

// recordRejectionLocked accounts for one rejected injection. The caller must
// hold g.mu. The returned receipt is always the zero value.
func (g *TtyInjectGuard) recordRejectionLocked(reason string, err error) (InjectReceipt, error) {
	g.rejected++
	g.rejectReasons[reason]++
	return InjectReceipt{}, err
}

// remainingBytesLocked reports the byte quota still available in the current
// window after the terminal's recorded usage. Non-positive byte bounds mean
// unlimited, in which case the receipt reports zero remaining quota.
func (g *TtyInjectGuard) remainingBytesLocked(terminal *terminalState) int {
	if g.cfg.MaxBytesPerWindow <= 0 {
		return 0
	}
	remaining := g.cfg.MaxBytesPerWindow - terminal.bytesUsed
	if remaining < 0 {
		return 0
	}
	return remaining
}

// SetTick moves the logical clock that defines the current window. Windows
// advance only here; crossing into a new window clears both per-terminal
// budgets.
func (g *TtyInjectGuard) SetTick(tick int64) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if tick < 0 {
		tick = 0
	}
	g.tick = tick

	window := g.currentWindowLocked()
	for _, terminal := range g.terminals {
		terminal.rollWindowLocked(window)
	}
}

// RegisterTerminal registers one terminal.
func (g *TtyInjectGuard) RegisterTerminal(info TerminalInfo) error {
	if isBlank(info.TerminalID) || isBlank(info.Owner) ||
		isBlank(info.SessionID) || isBlank(info.ForegroundPgrp) {
		return ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if _, exists := g.terminals[info.TerminalID]; exists {
		return ErrTerminalExists
	}

	g.terminals[info.TerminalID] = &terminalState{
		id:             info.TerminalID,
		owner:          info.Owner,
		sessionID:      info.SessionID,
		foregroundPgrp: info.ForegroundPgrp,
		window:         g.currentWindowLocked(),
	}
	return nil
}

// ChangeOwner moves a terminal to a new owner and session.
func (g *TtyInjectGuard) ChangeOwner(terminalID, newOwner, newSession string) error {
	if isBlank(terminalID) || isBlank(newOwner) || isBlank(newSession) {
		return ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	terminal, ok := g.terminals[terminalID]
	if !ok {
		return ErrTerminalUnknown
	}
	if terminal.closed {
		return ErrTerminalClosed
	}

	terminal.owner = newOwner
	terminal.sessionID = newSession
	return nil
}

// SetForeground changes the foreground process group of a terminal.
func (g *TtyInjectGuard) SetForeground(terminalID, pgrp string) error {
	if isBlank(terminalID) || isBlank(pgrp) {
		return ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	terminal, ok := g.terminals[terminalID]
	if !ok {
		return ErrTerminalUnknown
	}
	if terminal.closed {
		return ErrTerminalClosed
	}

	terminal.foregroundPgrp = pgrp
	return nil
}

// CloseTerminal closes one terminal permanently.
func (g *TtyInjectGuard) CloseTerminal(terminalID string) error {
	if isBlank(terminalID) {
		return ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	terminal, ok := g.terminals[terminalID]
	if !ok {
		return ErrTerminalUnknown
	}
	if terminal.closed {
		return ErrTerminalClosed
	}

	terminal.closed = true
	return nil
}

// Inject validates and applies one injection request. All identity, session,
// ownership and foreground-group checks together with the window budget
// decision and the buffer append happen under one mutex, so concurrent
// injections can never overshoot the per-window limits. A rejection never
// mutates the buffer or the budget counters.
func (g *TtyInjectGuard) Inject(req InjectRequest) (InjectReceipt, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	process := req.Process
	if isBlank(req.TerminalID) || isBlank(process.ProcessID) ||
		isBlank(process.User) || isBlank(process.SessionID) || isBlank(process.Pgrp) {
		return g.recordRejectionLocked(rejectInvalidRequest, ErrInvalidRequest)
	}

	terminal, ok := g.terminals[req.TerminalID]
	if !ok {
		return g.recordRejectionLocked(rejectTerminalUnknown, ErrTerminalUnknown)
	}
	if terminal.closed {
		return g.recordRejectionLocked(rejectTerminalClosed, ErrTerminalClosed)
	}

	// A process without a controlling terminal can never inject, even when
	// its user happens to match the terminal owner.
	if !process.HasControllingTTY {
		return g.recordRejectionLocked(rejectNoControlTTY, ErrNoControllingTTY)
	}
	if process.SessionID != terminal.sessionID {
		return g.recordRejectionLocked(rejectSessionMismatch, ErrSessionMismatch)
	}
	if process.User != terminal.owner {
		return g.recordRejectionLocked(rejectNotOwner, ErrNotOwner)
	}
	if process.Pgrp != terminal.foregroundPgrp {
		return g.recordRejectionLocked(rejectNotForeground, ErrNotForeground)
	}

	window := g.currentWindowLocked()
	terminal.rollWindowLocked(window)

	dataLength := len(req.Data)
	if dataLength == 0 {
		// Zero-byte injection succeeds as a no-op: it writes nothing, does
		// not consume byte budget and does not advance the request count.
		g.injections++
		return InjectReceipt{
			TerminalID: terminal.id,
			Window:     window,
			Bytes:      0,
			Remaining:  g.remainingBytesLocked(terminal),
		}, nil
	}

	if g.cfg.MaxBytesPerWindow > 0 && terminal.bytesUsed+dataLength > g.cfg.MaxBytesPerWindow {
		return g.recordRejectionLocked(rejectBudgetExhausted, ErrBudgetExhausted)
	}
	if g.cfg.MaxRequestsPerWindow > 0 && terminal.requestsUsed >= g.cfg.MaxRequestsPerWindow {
		return g.recordRejectionLocked(rejectRequestBudget, ErrRequestBudget)
	}

	// Every gate passed: append the whole payload and only then advance the
	// window counters. There is no partial-write path.
	terminal.buffer = append(terminal.buffer, req.Data...)
	terminal.bytesUsed += dataLength
	terminal.requestsUsed++
	g.injections++
	g.bytesAccepted += dataLength

	return InjectReceipt{
		TerminalID: terminal.id,
		Window:     window,
		Bytes:      dataLength,
		Remaining:  g.remainingBytesLocked(terminal),
	}, nil
}

// Input returns a copy of the input buffer of one terminal.
func (g *TtyInjectGuard) Input(terminalID string) ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	terminal, ok := g.terminals[terminalID]
	if !ok {
		return nil, ErrTerminalUnknown
	}

	buffer := make([]byte, len(terminal.buffer))
	copy(buffer, terminal.buffer)
	return buffer, nil
}

// Stats reports terminal, injection and rejection counters.
func (g *TtyInjectGuard) Stats() TtyStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	return TtyStats{
		Terminals:  len(g.terminals),
		Injections: g.injections,
		Bytes:      g.bytesAccepted,
		Rejected:   g.rejected,
	}
}

// Snapshot exports terminals, buffers, window budgets, the logical clock and
// the cumulative counters as a versioned, self-describing byte payload.
func (g *TtyInjectGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	ids := make([]string, 0, len(g.terminals))
	for terminalID := range g.terminals {
		ids = append(ids, terminalID)
	}
	sort.Strings(ids)

	snap := snapshotEnvelope{
		Version:       snapshotVersion,
		Tick:          g.tick,
		Counters:      snapshotCounters{Injections: g.injections, Bytes: g.bytesAccepted, Rejected: g.rejected},
		RejectReasons: g.rejectReasons,
		Terminals:     make([]terminalSnapshotEntry, 0, len(ids)),
	}

	for _, terminalID := range ids {
		terminal := g.terminals[terminalID]
		bufferCopy := append([]byte(nil), terminal.buffer...)
		snap.Terminals = append(snap.Terminals, terminalSnapshotEntry{
			TerminalID:     terminal.id,
			Owner:          terminal.owner,
			SessionID:      terminal.sessionID,
			ForegroundPgrp: terminal.foregroundPgrp,
			Closed:         terminal.closed,
			InputBuffer:    bufferCopy,
			Window:         terminal.window,
			BytesUsed:      terminal.bytesUsed,
			RequestsUsed:   terminal.requestsUsed,
		})
	}

	payload, err := json.Marshal(&snap)
	if err != nil {
		return nil, err
	}

	snapshot := make([]byte, 0, len(snapshotMagic)+len(payload))
	snapshot = append(snapshot, snapshotMagic...)
	snapshot = append(snapshot, payload...)
	return snapshot, nil
}

// Restore replaces the whole guard state from a snapshot. Empty or
// unrecognizable payloads are rejected with ErrBadSnapshot and leave the
// current state untouched.
func (g *TtyInjectGuard) Restore(data []byte) error {
	if len(data) == 0 || !bytes.HasPrefix(data, []byte(snapshotMagic)) {
		return ErrBadSnapshot
	}

	var snap snapshotEnvelope
	if err := json.Unmarshal(data[len(snapshotMagic):], &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if snap.Tick < 0 || snap.Counters.Injections < 0 ||
		snap.Counters.Bytes < 0 || snap.Counters.Rejected < 0 {
		return ErrBadSnapshot
	}

	restoredTerminals := make(map[string]*terminalState, len(snap.Terminals))
	for _, entry := range snap.Terminals {
		if isBlank(entry.TerminalID) || isBlank(entry.Owner) ||
			isBlank(entry.SessionID) || isBlank(entry.ForegroundPgrp) {
			return ErrBadSnapshot
		}
		if entry.Window < 0 || entry.BytesUsed < 0 || entry.RequestsUsed < 0 {
			return ErrBadSnapshot
		}
		if _, duplicate := restoredTerminals[entry.TerminalID]; duplicate {
			return ErrBadSnapshot
		}

		restoredTerminals[entry.TerminalID] = &terminalState{
			id:             entry.TerminalID,
			owner:          entry.Owner,
			sessionID:      entry.SessionID,
			foregroundPgrp: entry.ForegroundPgrp,
			closed:         entry.Closed,
			buffer:         append([]byte(nil), entry.InputBuffer...),
			window:         entry.Window,
			bytesUsed:      entry.BytesUsed,
			requestsUsed:   entry.RequestsUsed,
		}
	}

	restoredReasons := make(map[string]int, len(snap.RejectReasons))
	for reason, count := range snap.RejectReasons {
		if count < 0 {
			return ErrBadSnapshot
		}
		restoredReasons[reason] = count
	}

	// The payload is fully validated before any live state is replaced, so
	// a bad restore cannot corrupt or partially reset the guard.
	g.mu.Lock()
	defer g.mu.Unlock()

	g.tick = snap.Tick
	g.terminals = restoredTerminals
	g.injections = snap.Counters.Injections
	g.bytesAccepted = snap.Counters.Bytes
	g.rejected = snap.Counters.Rejected
	g.rejectReasons = restoredReasons
	return nil
}
