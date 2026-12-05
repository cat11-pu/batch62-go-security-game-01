package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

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

const (
	signalTerminate = "TERM"
	signalOrdinary  = "USR1"

	snapshotFormat  = "gsb/batch62-go-safety-sys-08/signal-delivery-guard"
	snapshotVersion = 1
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

type signalClass int

const (
	signalClassTerminate signalClass = iota + 1
	signalClassOrdinary
)

type targetRuntime struct {
	record      TargetRecord
	termUsed    int
	normalUsed  int
	lastTerm    DeliveryReceipt
	hasLastTerm bool
}

type snapshotTarget struct {
	Record      TargetRecord    `json:"record"`
	Quota       QuotaState      `json:"quota"`
	LastTerm    DeliveryReceipt `json:"last_term"`
	HasLastTerm bool            `json:"has_last_term"`
}

type snapshotData struct {
	Format      string           `json:"format"`
	Version     int              `json:"version"`
	Generations map[string]int   `json:"generations"`
	Managers    []ProcCredential `json:"managers"`
	Targets     []snapshotTarget `json:"targets"`
	Stats       SignalStats      `json:"stats"`
}

// SignalDeliveryGuard owns the target table, manager grants and per-target
// quotas.
type SignalDeliveryGuard struct {
	cfg         SignalConfig
	mu          sync.Mutex
	targets     map[string]*targetRuntime
	generations map[string]int
	managers    map[ProcCredential]struct{}
	stats       SignalStats
}

// NewSignalDeliveryGuard builds an empty guard with the given quotas.
func NewSignalDeliveryGuard(cfg SignalConfig) *SignalDeliveryGuard {
	return &SignalDeliveryGuard{
		cfg:         cfg,
		targets:     make(map[string]*targetRuntime),
		generations: make(map[string]int),
		managers:    make(map[ProcCredential]struct{}),
	}
}

// Config returns the quotas the guard was built with.
func (g *SignalDeliveryGuard) Config() SignalConfig {
	return g.cfg
}

func (g *SignalDeliveryGuard) ensureLocked() {
	if g.targets == nil {
		g.targets = make(map[string]*targetRuntime)
	}
	if g.generations == nil {
		g.generations = make(map[string]int)
	}
	if g.managers == nil {
		g.managers = make(map[ProcCredential]struct{})
	}
}

func nonEmpty(value string) bool {
	return value != ""
}

func validateTargetState(state TargetState) error {
	if !nonEmpty(state.TargetID) || !nonEmpty(state.User) || !nonEmpty(state.Session) {
		return ErrInvalidRequest
	}
	return nil
}

func validateRequest(req SignalRequest) error {
	if !nonEmpty(req.TargetID) ||
		!nonEmpty(req.Sender.User) ||
		!nonEmpty(req.Sender.Session) ||
		req.Generation <= 0 ||
		!nonEmpty(req.Signal) {
		return ErrInvalidRequest
	}
	return nil
}

func classifySignal(signal string) (signalClass, bool) {
	switch signal {
	case signalTerminate:
		return signalClassTerminate, true
	case signalOrdinary:
		return signalClassOrdinary, true
	default:
		return 0, false
	}
}

func quotaAvailable(used, limit int) bool {
	return limit <= 0 || used < limit
}

func (g *SignalDeliveryGuard) quotaStateLocked(target *targetRuntime) QuotaState {
	return QuotaState{
		Generation:  target.record.Generation,
		TermUsed:    target.termUsed,
		NormalUsed:  target.normalUsed,
		TermLimit:   g.cfg.MaxTermPerTarget,
		NormalLimit: g.cfg.MaxNormalPerTarget,
	}
}

func (g *SignalDeliveryGuard) rejectLocked(err error) (DeliveryReceipt, error) {
	g.stats.Rejected++
	return DeliveryReceipt{}, err
}

func (g *SignalDeliveryGuard) authorizeLocked(sender ProcCredential, target TargetRecord, class signalClass) bool {
	if _, manager := g.managers[sender]; manager {
		return true
	}

	switch class {
	case signalClassTerminate:
		return sender.Session == target.Session
	case signalClassOrdinary:
		return sender.User == target.User
	default:
		return false
	}
}

// GrantManager records one manager credential.
func (g *SignalDeliveryGuard) GrantManager(cred ProcCredential) error {
	if !nonEmpty(cred.User) || !nonEmpty(cred.Session) {
		return ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureLocked()
	g.managers[cred] = struct{}{}
	return nil
}

// RevokeManager removes one manager credential.
func (g *SignalDeliveryGuard) RevokeManager(cred ProcCredential) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureLocked()

	if _, ok := g.managers[cred]; !ok {
		return ErrManagerUnknown
	}
	delete(g.managers, cred)
	return nil
}

// RegisterTarget registers one signal target.
func (g *SignalDeliveryGuard) RegisterTarget(state TargetState) (TargetRecord, error) {
	if err := validateTargetState(state); err != nil {
		return TargetRecord{}, err
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureLocked()

	if _, exists := g.targets[state.TargetID]; exists {
		return TargetRecord{}, ErrTargetExists
	}

	generation := g.generations[state.TargetID] + 1
	g.generations[state.TargetID] = generation

	record := TargetRecord{
		TargetID:   state.TargetID,
		User:       state.User,
		Session:    state.Session,
		Generation: generation,
	}
	g.targets[state.TargetID] = &targetRuntime{record: record}
	return record, nil
}

// Target returns the current record of one target.
func (g *SignalDeliveryGuard) Target(targetID string) (TargetRecord, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	target, ok := g.targets[targetID]
	if !ok {
		return TargetRecord{}, false
	}
	return target.record, true
}

// MarkExited marks one target as exited but not yet reaped.
func (g *SignalDeliveryGuard) MarkExited(targetID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	target, ok := g.targets[targetID]
	if !ok {
		return ErrTargetNotFound
	}
	if target.record.Exited {
		return ErrTargetAlreadyExited
	}

	target.record.Exited = true
	return nil
}

// Reap removes one exited target.
func (g *SignalDeliveryGuard) Reap(targetID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	target, ok := g.targets[targetID]
	if !ok {
		return ErrTargetNotFound
	}
	if !target.record.Exited {
		return ErrTargetRunning
	}

	delete(g.targets, targetID)
	return nil
}

// Deliver validates and delivers one signal. Generation comparison,
// credential adjudication and quota advancement share one critical section.
func (g *SignalDeliveryGuard) Deliver(req SignalRequest) (DeliveryReceipt, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureLocked()

	if err := validateRequest(req); err != nil {
		return g.rejectLocked(err)
	}

	class, knownSignal := classifySignal(req.Signal)
	if !knownSignal {
		return g.rejectLocked(ErrInvalidSignal)
	}

	target, ok := g.targets[req.TargetID]
	if !ok {
		return g.rejectLocked(ErrTargetNotFound)
	}

	if req.Generation != target.record.Generation {
		return g.rejectLocked(ErrGenerationMismatch)
	}

	if !g.authorizeLocked(req.Sender, target.record, class) {
		return g.rejectLocked(ErrNotPermitted)
	}

	if target.record.Exited {
		if class == signalClassTerminate {
			if target.hasLastTerm {
				return target.lastTerm, nil
			}
			return DeliveryReceipt{
				TargetID:   target.record.TargetID,
				Generation: target.record.Generation,
				Signal:     req.Signal,
				TermUsed:   target.termUsed,
				NormalUsed: target.normalUsed,
			}, nil
		}
		return g.rejectLocked(ErrTargetExited)
	}

	if class == signalClassTerminate {
		if !quotaAvailable(target.termUsed, g.cfg.MaxTermPerTarget) {
			return g.rejectLocked(ErrQuotaExhausted)
		}

		target.termUsed++
		g.stats.TermDeliveries++
		receipt := DeliveryReceipt{
			TargetID:   target.record.TargetID,
			Generation: target.record.Generation,
			Signal:     req.Signal,
			Sequence:   g.stats.TermDeliveries + g.stats.NormalDeliveries,
			TermUsed:   target.termUsed,
			NormalUsed: target.normalUsed,
		}
		target.lastTerm = receipt
		target.hasLastTerm = true
		return receipt, nil
	}

	if !quotaAvailable(target.normalUsed, g.cfg.MaxNormalPerTarget) {
		return g.rejectLocked(ErrQuotaExhausted)
	}

	target.normalUsed++
	g.stats.NormalDeliveries++
	return DeliveryReceipt{
		TargetID:   target.record.TargetID,
		Generation: target.record.Generation,
		Signal:     req.Signal,
		Sequence:   g.stats.TermDeliveries + g.stats.NormalDeliveries,
		TermUsed:   target.termUsed,
		NormalUsed: target.normalUsed,
	}, nil
}

// Quota reports the quota counters of one target.
func (g *SignalDeliveryGuard) Quota(targetID string) (QuotaState, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	target, ok := g.targets[targetID]
	if !ok {
		return QuotaState{}, false
	}
	return g.quotaStateLocked(target), true
}

// Stats reports active targets, exited targets and delivery counters.
func (g *SignalDeliveryGuard) Stats() SignalStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := g.stats
	stats.Targets = len(g.targets)
	for _, target := range g.targets {
		if target.record.Exited {
			stats.Exited++
		}
	}
	return stats
}

// Snapshot exports targets, generations, grants, quotas and counters.
func (g *SignalDeliveryGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureLocked()

	targetIDs := make([]string, 0, len(g.targets))
	for targetID := range g.targets {
		targetIDs = append(targetIDs, targetID)
	}
	sort.Strings(targetIDs)

	snapshot := snapshotData{
		Format:      snapshotFormat,
		Version:     snapshotVersion,
		Generations: make(map[string]int, len(g.generations)),
		Managers:    make([]ProcCredential, 0, len(g.managers)),
		Targets:     make([]snapshotTarget, 0, len(g.targets)),
		Stats:       g.stats,
	}
	for targetID, generation := range g.generations {
		snapshot.Generations[targetID] = generation
	}

	for _, targetID := range targetIDs {
		target := g.targets[targetID]
		snapshot.Targets = append(snapshot.Targets, snapshotTarget{
			Record:      target.record,
			Quota:       g.quotaStateLocked(target),
			LastTerm:    target.lastTerm,
			HasLastTerm: target.hasLastTerm,
		})
	}

	managers := make([]ProcCredential, 0, len(g.managers))
	for credential := range g.managers {
		managers = append(managers, credential)
	}
	sort.Slice(managers, func(i, j int) bool {
		if managers[i].User != managers[j].User {
			return managers[i].User < managers[j].User
		}
		return managers[i].Session < managers[j].Session
	})
	snapshot.Managers = managers

	return json.Marshal(snapshot)
}

// Restore replaces the whole guard state from a validated snapshot.
func (g *SignalDeliveryGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Format != snapshotFormat || snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	generations := make(map[string]int, len(snapshot.Generations))
	for targetID, generation := range snapshot.Generations {
		if !nonEmpty(targetID) || generation <= 0 {
			return ErrBadSnapshot
		}
		generations[targetID] = generation
	}

	targets := make(map[string]*targetRuntime, len(snapshot.Targets))
	for _, item := range snapshot.Targets {
		record := item.Record
		if !nonEmpty(record.TargetID) ||
			!nonEmpty(record.User) ||
			!nonEmpty(record.Session) ||
			record.Generation <= 0 {
			return ErrBadSnapshot
		}
		if _, duplicate := targets[record.TargetID]; duplicate {
			return ErrBadSnapshot
		}
		if item.Quota.Generation != record.Generation ||
			item.Quota.TermUsed < 0 ||
			item.Quota.NormalUsed < 0 {
			return ErrBadSnapshot
		}

		if generations[record.TargetID] < record.Generation {
			generations[record.TargetID] = record.Generation
		}
		targets[record.TargetID] = &targetRuntime{
			record:      record,
			termUsed:    item.Quota.TermUsed,
			normalUsed:  item.Quota.NormalUsed,
			lastTerm:    item.LastTerm,
			hasLastTerm: item.HasLastTerm,
		}
	}

	managers := make(map[ProcCredential]struct{}, len(snapshot.Managers))
	for _, credential := range snapshot.Managers {
		if !nonEmpty(credential.User) || !nonEmpty(credential.Session) {
			return ErrBadSnapshot
		}
		managers[credential] = struct{}{}
	}

	stats := snapshot.Stats
	if stats.TermDeliveries < 0 || stats.NormalDeliveries < 0 || stats.Rejected < 0 {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureLocked()

	g.targets = targets
	g.generations = generations
	g.managers = managers
	g.stats = SignalStats{
		TermDeliveries:   stats.TermDeliveries,
		NormalDeliveries: stats.NormalDeliveries,
		Rejected:         stats.Rejected,
	}
	return nil
}
