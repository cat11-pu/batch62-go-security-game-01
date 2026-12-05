package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

// Errors reported while starting guards and settling incoming hits.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrAlreadyGuarding = errors.New("defender is already guarding")
	ErrNotGuarding     = errors.New("defender is not guarding")
	ErrGuardExpired    = errors.New("guard window elapsed")
	ErrAttackConflict  = errors.New("attack number already settled for another defender")
	ErrFrameBackwards  = errors.New("frame moved backwards")
	ErrBadSnapshot     = errors.New("malformed parry snapshot")
)

// Guard phases reported by GuardState.Phase.
const (
	GuardPhaseParry   = "parry"
	GuardPhaseBlock   = "block"
	GuardPhaseExpired = "expired"
	GuardPhaseEnded   = "ended"
)

// Hit kinds reported by HitResult.Kind.
const (
	HitParry      = "parry"
	HitBlock      = "block"
	HitGuardBreak = "guard_break"
)

// ParryConfig carries the frame windows and guard value budgets.
type ParryConfig struct {
	ParryFrames      int
	BlockFrames      int
	GuardLimit       int
	BlockCost        int
	ParryCost        int
	ConsecutiveLimit int
	CounterFrames    int64
}

// GuardState is the observable defence state of one defender.
type GuardState struct {
	DefenderID         string
	StartFrame         int64
	Phase              string
	Active             bool
	GuardValue         int
	ConsecutiveParries int
	CounterUntilFrame  int64
}

// HitResult is the outcome of one incoming attack.
type HitResult struct {
	DefenderID         string
	AttackNo           int64
	Kind               string
	Frame              int64
	GuardValue         int
	CounterUntilFrame  int64
	ConsecutiveParries int
}

// ParryStats reports guards and settled hit counts.
type ParryStats struct {
	Guarding int
	Parries  int
	Blocks   int
	Breaks   int
	Expired  int
}

// ParryWindowArbiter owns per-frame guard windows, parry counts, counter
// windows and guard value.
type ParryWindowArbiter struct {
	cfg     ParryConfig
	frame   int64
	guards  map[string]*guardRecord
	attacks map[int64]settledAttack
	stats   ParryStats
	mu      sync.Mutex
}

type guardRecord struct {
	startFrame         int64
	guardValue         int
	consecutiveParries int
	counterUntilFrame  int64
	counterOpen        bool
	active             bool
	phase              string
	broken             bool
}

type settledAttack struct {
	defenderID string
	result     HitResult
}

// NewParryWindowArbiter builds an empty arbiter with the given windows.
func NewParryWindowArbiter(cfg ParryConfig) *ParryWindowArbiter {
	return &ParryWindowArbiter{
		cfg:     cfg,
		guards:  make(map[string]*guardRecord),
		attacks: make(map[int64]settledAttack),
	}
}

// Config returns the windows the arbiter was built with.
func (a *ParryWindowArbiter) Config() ParryConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// SetFrame moves the deterministic frame clock forward.
func (a *ParryWindowArbiter) SetFrame(frame int64) error {
	return a.moveFrame(frame)
}

// StartBlock begins one guard window for a defender.
func (a *ParryWindowArbiter) StartBlock(defenderID string) (GuardState, error) {
	if strings.TrimSpace(defenderID) == "" {
		return GuardState{}, ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if current, ok := a.guards[defenderID]; ok {
		a.expireGuardLocked(current)
		if current.active {
			return GuardState{}, ErrAlreadyGuarding
		}
	}

	record := &guardRecord{
		startFrame:         a.frame,
		guardValue:         a.cfg.GuardLimit,
		consecutiveParries: 0,
		counterUntilFrame:  0,
		counterOpen:        false,
		active:             true,
		phase:              GuardPhaseParry,
	}
	a.guards[defenderID] = record
	return a.guardStateLocked(defenderID, record), nil
}

// EndGuard closes the current guard window.
func (a *ParryWindowArbiter) EndGuard(defenderID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	record, ok := a.guards[defenderID]
	if !ok {
		return ErrNotGuarding
	}
	a.expireGuardLocked(record)
	if !record.active {
		return ErrNotGuarding
	}

	record.active = false
	record.phase = GuardPhaseEnded
	return nil
}

// IncomingHit settles one attack against the defender guard window.
func (a *ParryWindowArbiter) IncomingHit(defenderID string, attackNo int64) (HitResult, error) {
	if attackNo <= 0 {
		return HitResult{}, ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if settled, ok := a.attacks[attackNo]; ok {
		if settled.defenderID != defenderID {
			return HitResult{}, ErrAttackConflict
		}
		return settled.result, nil
	}

	record, ok := a.guards[defenderID]
	if !ok {
		return HitResult{}, ErrNotGuarding
	}
	a.expireGuardLocked(record)
	if !record.active {
		if record.phase == GuardPhaseExpired && !record.broken {
			return HitResult{}, ErrGuardExpired
		}
		return HitResult{}, ErrNotGuarding
	}

	result := HitResult{
		DefenderID: defenderID,
		AttackNo:   attackNo,
		Frame:      a.frame,
	}

	switch a.windowLocked(record) {
	case GuardPhaseParry:
		if record.consecutiveParries < a.cfg.ConsecutiveLimit {
			nextValue := spend(record.guardValue, a.cfg.ParryCost, a.cfg.GuardLimit)
			if nextValue <= 0 {
				a.breakGuardLocked(record)
				result.Kind = HitGuardBreak
				result.GuardValue = 0
				result.ConsecutiveParries = record.consecutiveParries
				break
			}

			record.guardValue = nextValue
			record.consecutiveParries++
			record.counterUntilFrame = a.frame + a.cfg.CounterFrames
			record.counterOpen = true
			record.phase = GuardPhaseParry
			a.stats.Parries++

			result.Kind = HitParry
			result.GuardValue = record.guardValue
			result.CounterUntilFrame = record.counterUntilFrame
			result.ConsecutiveParries = record.consecutiveParries
			break
		}
		a.settleBlockLocked(record, &result)
	case GuardPhaseBlock:
		a.settleBlockLocked(record, &result)
	}

	a.attacks[attackNo] = settledAttack{defenderID: defenderID, result: result}
	return result, nil
}

// GuardState returns the current guard state of one defender.
func (a *ParryWindowArbiter) GuardState(defenderID string) (GuardState, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	record, ok := a.guards[defenderID]
	if !ok {
		return GuardState{}, false
	}
	a.expireGuardLocked(record)
	return a.guardStateLocked(defenderID, record), true
}

// CounterUntil reports whether a counter window is open and its end frame.
func (a *ParryWindowArbiter) CounterUntil(defenderID string) (int64, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	record, ok := a.guards[defenderID]
	if !ok || !record.counterOpen || a.frame > record.counterUntilFrame {
		return 0, false
	}
	return record.counterUntilFrame, true
}

// AdvanceTo moves the frame clock and expires finished guard windows.
func (a *ParryWindowArbiter) AdvanceTo(frame int64) error {
	return a.moveFrame(frame)
}

// Stats reports guard and settled hit counts.
func (a *ParryWindowArbiter) Stats() ParryStats {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.expireAllGuardsLocked()
	return a.currentStatsLocked()
}

// Snapshot exports frame position, guards and settled attack numbers.
func (a *ParryWindowArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.expireAllGuardsLocked()

	snapshot := parrySnapshot{
		Version: snapshotVersion,
		Config:  a.cfg,
		Frame:   a.frame,
		Stats:   a.currentStatsLocked(),
	}
	for defenderID, record := range a.guards {
		snapshot.Guards = append(snapshot.Guards, guardSnapshot{
			DefenderID:         defenderID,
			StartFrame:         record.startFrame,
			GuardValue:         record.guardValue,
			ConsecutiveParries: record.consecutiveParries,
			CounterUntilFrame:  record.counterUntilFrame,
			CounterOpen:        record.counterOpen,
			Active:             record.active,
			Phase:              record.phase,
			Broken:             record.broken,
		})
	}
	for attackNo, settled := range a.attacks {
		snapshot.Attacks = append(snapshot.Attacks, attackSnapshot{
			AttackNo:   attackNo,
			DefenderID: settled.defenderID,
			Result:     settled.result,
		})
	}
	sortGuards(snapshot.Guards)
	sortAttacks(snapshot.Attacks)

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *ParryWindowArbiter) Restore(data []byte) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return ErrBadSnapshot
	}

	var snapshot parrySnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	guards := make(map[string]*guardRecord, len(snapshot.Guards))
	for _, saved := range snapshot.Guards {
		if strings.TrimSpace(saved.DefenderID) == "" {
			return ErrBadSnapshot
		}
		if _, exists := guards[saved.DefenderID]; exists {
			return ErrBadSnapshot
		}
		if !validPhase(saved.Phase) {
			return ErrBadSnapshot
		}
		if saved.GuardValue < 0 || saved.ConsecutiveParries < 0 {
			return ErrBadSnapshot
		}
		if snapshot.Config.GuardLimit >= 0 && saved.GuardValue > snapshot.Config.GuardLimit {
			return ErrBadSnapshot
		}
		if snapshot.Config.ConsecutiveLimit >= 0 &&
			saved.ConsecutiveParries > snapshot.Config.ConsecutiveLimit {
			return ErrBadSnapshot
		}
		if saved.Active && (saved.Phase == GuardPhaseExpired || saved.Phase == GuardPhaseEnded) {
			return ErrBadSnapshot
		}
		if !saved.CounterOpen && saved.CounterUntilFrame != 0 {
			return ErrBadSnapshot
		}

		guards[saved.DefenderID] = &guardRecord{
			startFrame:         saved.StartFrame,
			guardValue:         saved.GuardValue,
			consecutiveParries: saved.ConsecutiveParries,
			counterUntilFrame:  saved.CounterUntilFrame,
			counterOpen:        saved.CounterOpen,
			active:             saved.Active,
			phase:              saved.Phase,
			broken:             saved.Broken,
		}
	}

	attacks := make(map[int64]settledAttack, len(snapshot.Attacks))
	for _, saved := range snapshot.Attacks {
		if saved.AttackNo <= 0 || strings.TrimSpace(saved.DefenderID) == "" {
			return ErrBadSnapshot
		}
		if _, exists := attacks[saved.AttackNo]; exists {
			return ErrBadSnapshot
		}
		if saved.Result.DefenderID != saved.DefenderID || saved.Result.AttackNo != saved.AttackNo {
			return ErrBadSnapshot
		}
		if !validHitKind(saved.Result.Kind) {
			return ErrBadSnapshot
		}
		attacks[saved.AttackNo] = settledAttack{
			defenderID: saved.DefenderID,
			result:     saved.Result,
		}
	}

	stats := snapshot.Stats
	stats.Guarding = 0

	a.mu.Lock()
	a.cfg = snapshot.Config
	a.frame = snapshot.Frame
	a.guards = guards
	a.attacks = attacks
	a.stats = stats
	a.mu.Unlock()
	return nil
}

const snapshotVersion = 1

type parrySnapshot struct {
	Version int              `json:"version"`
	Config  ParryConfig      `json:"config"`
	Frame   int64            `json:"frame"`
	Guards  []guardSnapshot  `json:"guards"`
	Attacks []attackSnapshot `json:"attacks"`
	Stats   ParryStats       `json:"stats"`
}

type guardSnapshot struct {
	DefenderID         string `json:"defender_id"`
	StartFrame         int64  `json:"start_frame"`
	GuardValue         int    `json:"guard_value"`
	ConsecutiveParries int    `json:"consecutive_parries"`
	CounterUntilFrame  int64  `json:"counter_until_frame"`
	CounterOpen        bool   `json:"counter_open"`
	Active             bool   `json:"active"`
	Phase              string `json:"phase"`
	Broken             bool   `json:"broken"`
}

type attackSnapshot struct {
	AttackNo   int64     `json:"attack_no"`
	DefenderID string    `json:"defender_id"`
	Result     HitResult `json:"result"`
}

func (a *ParryWindowArbiter) moveFrame(frame int64) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if frame < a.frame {
		return ErrFrameBackwards
	}
	a.frame = frame
	a.expireAllGuardsLocked()
	return nil
}

func (a *ParryWindowArbiter) expireGuardLocked(record *guardRecord) {
	if record == nil || !record.active {
		return
	}
	windowFrames := int64(a.cfg.ParryFrames) + int64(a.cfg.BlockFrames)
	if a.frame-record.startFrame >= windowFrames {
		record.active = false
		record.phase = GuardPhaseExpired
		record.broken = false
		a.stats.Expired++
	}
}

func (a *ParryWindowArbiter) expireAllGuardsLocked() {
	for _, record := range a.guards {
		a.expireGuardLocked(record)
	}
}

func (a *ParryWindowArbiter) currentStatsLocked() ParryStats {
	stats := a.stats
	stats.Guarding = 0
	for _, record := range a.guards {
		if record.active {
			stats.Guarding++
		}
	}
	return stats
}

func (a *ParryWindowArbiter) windowLocked(record *guardRecord) string {
	relativeFrame := a.frame - record.startFrame
	windowFrames := int64(a.cfg.ParryFrames) + int64(a.cfg.BlockFrames)
	if relativeFrame >= windowFrames {
		return GuardPhaseExpired
	}
	if relativeFrame >= 0 && relativeFrame < int64(a.cfg.ParryFrames)-1 {
		return GuardPhaseParry
	}
	return GuardPhaseBlock
}

func (a *ParryWindowArbiter) settleBlockLocked(record *guardRecord, result *HitResult) {
	record.guardValue = spend(record.guardValue, a.cfg.BlockCost, a.cfg.GuardLimit)
	if record.guardValue <= 0 {
		a.breakGuardLocked(record)
		result.Kind = HitGuardBreak
		result.GuardValue = 0
		result.CounterUntilFrame = 0
		result.ConsecutiveParries = record.consecutiveParries
		return
	}

	record.phase = GuardPhaseBlock
	a.stats.Blocks++
	result.Kind = HitBlock
	result.GuardValue = record.guardValue
	result.CounterUntilFrame = 0
	result.ConsecutiveParries = record.consecutiveParries
}

func (a *ParryWindowArbiter) breakGuardLocked(record *guardRecord) {
	record.guardValue = 0
	record.active = false
	record.phase = GuardPhaseExpired
	record.broken = true
	a.stats.Breaks++
}

func (a *ParryWindowArbiter) guardStateLocked(defenderID string, record *guardRecord) GuardState {
	phase := record.phase
	if record.active {
		phase = a.windowLocked(record)
	}
	counterUntil := int64(0)
	if record.counterOpen {
		counterUntil = record.counterUntilFrame
	}
	return GuardState{
		DefenderID:         defenderID,
		StartFrame:         record.startFrame,
		Phase:              phase,
		Active:             record.active,
		GuardValue:         record.guardValue,
		ConsecutiveParries: record.consecutiveParries,
		CounterUntilFrame:  counterUntil,
	}
}

func spend(value, cost, limit int) int {
	if cost < 0 {
		cost = 0
	}
	if value > limit && limit >= 0 {
		value = limit
	}
	value -= cost
	if value < 0 {
		return 0
	}
	if limit >= 0 && value > limit {
		return limit
	}
	return value
}

func validPhase(phase string) bool {
	switch phase {
	case GuardPhaseParry, GuardPhaseBlock, GuardPhaseExpired, GuardPhaseEnded:
		return true
	default:
		return false
	}
}

func validHitKind(kind string) bool {
	switch kind {
	case HitParry, HitBlock, HitGuardBreak:
		return true
	default:
		return false
	}
}

func sortGuards(guards []guardSnapshot) {
	for i := 1; i < len(guards); i++ {
		for j := i; j > 0 && guards[j].DefenderID < guards[j-1].DefenderID; j-- {
			guards[j], guards[j-1] = guards[j-1], guards[j]
		}
	}
}

func sortAttacks(attacks []attackSnapshot) {
	for i := 1; i < len(attacks); i++ {
		for j := i; j > 0 && attacks[j].AttackNo < attacks[j-1].AttackNo; j-- {
			attacks[j], attacks[j-1] = attacks[j-1], attacks[j]
		}
	}
}
