package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// TtyInjectGuard owns terminal state, input buffers and per-window budgets.
type TtyInjectGuard struct {
	cfg TtyConfig
	mu  sync.Mutex
}

// NewTtyInjectGuard builds an empty guard with the given bounds.
func NewTtyInjectGuard(cfg TtyConfig) *TtyInjectGuard {
	return &TtyInjectGuard{cfg: cfg}
}

// Config returns the bounds the guard was built with.
func (g *TtyInjectGuard) Config() TtyConfig {
	return g.cfg
}

// SetTick moves the logical clock that defines the current window.
func (g *TtyInjectGuard) SetTick(tick int64) {
}

// RegisterTerminal registers one terminal.
func (g *TtyInjectGuard) RegisterTerminal(info TerminalInfo) error {
	return errNotImplemented
}

// ChangeOwner moves a terminal to a new owner and session.
func (g *TtyInjectGuard) ChangeOwner(terminalID, newOwner, newSession string) error {
	return errNotImplemented
}

// SetForeground changes the foreground process group of a terminal.
func (g *TtyInjectGuard) SetForeground(terminalID, pgrp string) error {
	return errNotImplemented
}

// CloseTerminal closes one terminal permanently.
func (g *TtyInjectGuard) CloseTerminal(terminalID string) error {
	return errNotImplemented
}

// Inject validates and applies one injection request.
func (g *TtyInjectGuard) Inject(req InjectRequest) (InjectReceipt, error) {
	return InjectReceipt{}, errNotImplemented
}

// Input returns a copy of the input buffer of one terminal.
func (g *TtyInjectGuard) Input(terminalID string) ([]byte, error) {
	return nil, errNotImplemented
}

// Stats reports terminal, injection and rejection counters.
func (g *TtyInjectGuard) Stats() TtyStats {
	return TtyStats{}
}

// Snapshot exports terminals, buffers, window budgets and counters.
func (g *TtyInjectGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot.
func (g *TtyInjectGuard) Restore(data []byte) error {
	return errNotImplemented
}
