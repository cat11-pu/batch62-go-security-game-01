package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering signal targets, resolving sender grants
// and delivering signals.
var (
	ErrInvalidRequest      = errors.New("invalid signal request")
	ErrTargetExists        = errors.New("target already exists")
	ErrTargetNotFound      = errors.New("target not found")
	ErrTargetRunning       = errors.New("target has not exited")
	ErrTargetAlreadyExited = errors.New("target already exited")
	ErrTargetExited        = errors.New("target has exited")
	ErrGenerationMismatch  = errors.New("target generation mismatch")
	ErrInvalidSignal       = errors.New("unknown signal class")
	ErrNotPermitted        = errors.New("sender is not permitted")
	ErrQuotaExhausted      = errors.New("signal quota exhausted")
	ErrManagerUnknown      = errors.New("manager grant not found")
	ErrBadSnapshot         = errors.New("malformed signal snapshot")
)

// SignalConfig carries the per-target bounds for terminate and ordinary
// signals. A non-positive bound means no bound for that class.
type SignalConfig struct {
	MaxTermPerTarget   int
	MaxNormalPerTarget int
}

// ProcCredential identifies the sender of one signal request.
type ProcCredential struct {
	User    string
	Session string
}

// TargetState describes one signal target at registration time.
type TargetState struct {
	TargetID string
	User     string
	Session  string
}

// TargetRecord is one registered target.
type TargetRecord struct {
	TargetID   string
	User       string
	Session    string
	Generation int
	Exited     bool
}

// SignalRequest is one request to deliver a signal.
type SignalRequest struct {
	Sender     ProcCredential
	TargetID   string
	Generation int
	Signal     string
}

// DeliveryReceipt records one successful delivery.
type DeliveryReceipt struct {
	TargetID   string
	Generation int
	Signal     string
	Sequence   int
	TermUsed   int
	NormalUsed int
}

// QuotaState reports the quotas of one target generation.
type QuotaState struct {
	Generation  int
	TermUsed    int
	NormalUsed  int
	TermLimit   int
	NormalLimit int
}

// SignalStats reports target and delivery counts.
type SignalStats struct {
	Targets          int
	Exited           int
	TermDeliveries   int
	NormalDeliveries int
	Rejected         int
}

// SignalDeliveryGuard owns the target table, manager grants and per-target
// quotas.
type SignalDeliveryGuard struct {
	cfg SignalConfig
	mu  sync.Mutex
}

// NewSignalDeliveryGuard builds an empty guard with the given quotas.
func NewSignalDeliveryGuard(cfg SignalConfig) *SignalDeliveryGuard {
	return &SignalDeliveryGuard{cfg: cfg}
}

// Config returns the quotas the guard was built with.
func (g *SignalDeliveryGuard) Config() SignalConfig {
	return g.cfg
}

// GrantManager records one manager credential.
func (g *SignalDeliveryGuard) GrantManager(cred ProcCredential) error {
	return errNotImplemented
}

// RevokeManager removes one manager credential.
func (g *SignalDeliveryGuard) RevokeManager(cred ProcCredential) error {
	return errNotImplemented
}

// RegisterTarget registers one signal target.
func (g *SignalDeliveryGuard) RegisterTarget(state TargetState) (TargetRecord, error) {
	return TargetRecord{}, errNotImplemented
}

// Target returns the current record of one target.
func (g *SignalDeliveryGuard) Target(targetID string) (TargetRecord, bool) {
	return TargetRecord{}, false
}

// MarkExited marks one target as exited but not yet reaped.
func (g *SignalDeliveryGuard) MarkExited(targetID string) error {
	return errNotImplemented
}

// Reap removes one exited target.
func (g *SignalDeliveryGuard) Reap(targetID string) error {
	return errNotImplemented
}

// Deliver validates and delivers one signal.
func (g *SignalDeliveryGuard) Deliver(req SignalRequest) (DeliveryReceipt, error) {
	return DeliveryReceipt{}, errNotImplemented
}

// Quota reports the quota counters of one target.
func (g *SignalDeliveryGuard) Quota(targetID string) (QuotaState, bool) {
	return QuotaState{}, false
}

// Stats reports active targets, exited targets and delivery counters.
func (g *SignalDeliveryGuard) Stats() SignalStats {
	return SignalStats{}
}

// Snapshot exports targets, generations, grants, quotas and counters.
func (g *SignalDeliveryGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot.
func (g *SignalDeliveryGuard) Restore(data []byte) error {
	return errNotImplemented
}
