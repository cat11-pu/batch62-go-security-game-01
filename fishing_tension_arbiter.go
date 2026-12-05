package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
)

// Errors reported while casting, hooking, collecting frame operations and
// resolving line tension.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrInvalidConfig   = errors.New("invalid phase table")
	ErrAlreadyFishing  = errors.New("player already has an active fishing session")
	ErrSessionNotFound = errors.New("fishing session not found")
	ErrNotWaiting      = errors.New("fishing session is not waiting for a bite")
	ErrNotFighting     = errors.New("fishing session is not in the fighting phase")
	ErrSessionClosed   = errors.New("fishing session is already closed")
	ErrOutOfOrder      = errors.New("operation number moved backwards")
	ErrOpBudget        = errors.New("frame operation budget exhausted")
	ErrFrameBackwards  = errors.New("frame moved backwards")
	ErrBadSnapshot     = errors.New("malformed fishing snapshot")
)

// Fish phase kinds used by the derivation table.
const (
	PhaseStruggle = "struggle"
	PhaseRest     = "rest"
)

// Fishing session states reported by FishingSession.State.
const (
	FishWaiting  = "waiting"
	FishFighting = "fighting"
	FishCaught   = "caught"
	FishBroken   = "broken"
	FishEnded    = "ended"
)

const (
	snapshotMagic   = "fishing-tension-arbiter"
	snapshotVersion = 1
)

// PhaseSpan is one entry of the deterministic fish phase table.
type PhaseSpan struct {
	Kind   string
	Frames int64
}

// FishingConfig carries the tension and reel budgets plus the phase table.
type FishingConfig struct {
	TensionLimit    int
	ReelTarget      int
	ReelGain        int
	StruggleTension int
	MaxOpsPerFrame  int
	PhaseTable      []PhaseSpan
}

// FishingSession is one cast and the fight that follows the bite.
type FishingSession struct {
	PlayerID   string
	CastID     string
	State      string
	CastFrame  int64
	HookFrame  int64
	Phase      string
	Tension    int
	Reel       int
	SettledOps int
	LastOpNo   int64
	PendingOps int
}

// FishingStats reports sessions by state and settled operation counts.
type FishingStats struct {
	Casts    int
	Waiting  int
	Fighting int
	Caught   int
	Broken   int
	Ended    int
	Ops      int
}

type fishingSession struct {
	data    FishingSession
	pending map[int64][]int64
}

// FishingTensionArbiter owns casts, bites and the frame operations that drive
// line tension and reel progress.
type FishingTensionArbiter struct {
	cfg      FishingConfig
	mu       sync.Mutex
	frame    int64
	sessions map[string]*fishingSession
	stats    FishingStats
}

// NewFishingTensionArbiter builds an empty arbiter with the given budgets.
func NewFishingTensionArbiter(cfg FishingConfig) *FishingTensionArbiter {
	return &FishingTensionArbiter{
		cfg:      cloneConfig(cfg),
		sessions: make(map[string]*fishingSession),
	}
}

// Config returns the budgets the arbiter was built with.
func (a *FishingTensionArbiter) Config() FishingConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return cloneConfig(a.cfg)
}

// SetFrame moves the deterministic frame clock forward. Pending operations in
// intervening frames are resolved in the same way as AdvanceTo.
func (a *FishingTensionArbiter) SetFrame(frame int64) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, err := a.advanceTo(frame)
	return err
}

// Cast opens one waiting session for a player.
func (a *FishingTensionArbiter) Cast(playerID, castID string) (FishingSession, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if strings.TrimSpace(playerID) == "" || strings.TrimSpace(castID) == "" {
		return FishingSession{}, ErrInvalidRequest
	}
	if err := validateConfig(a.cfg); err != nil {
		return FishingSession{}, err
	}
	if existing, ok := a.sessions[playerID]; ok && isActive(existing.data.State) {
		return cloneSession(existing.data), ErrAlreadyFishing
	}

	state := &fishingSession{
		data: FishingSession{
			PlayerID:  playerID,
			CastID:    castID,
			State:     FishWaiting,
			CastFrame: a.frame,
		},
		pending: make(map[int64][]int64),
	}
	a.sessions[playerID] = state
	a.stats.Casts++
	a.stats.Waiting++
	return cloneSession(state.data), nil
}

// Bite turns a waiting session into a fighting session.
func (a *FishingTensionArbiter) Bite(playerID string) (FishingSession, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	state, ok := a.sessions[playerID]
	if !ok {
		return FishingSession{}, ErrSessionNotFound
	}
	if state.data.State != FishWaiting {
		return cloneSession(state.data), ErrNotWaiting
	}
	if err := validateConfig(a.cfg); err != nil {
		return FishingSession{}, err
	}

	state.data.State = FishFighting
	state.data.HookFrame = a.frame
	state.data.Phase = a.phaseAt(state.data.HookFrame, a.frame)
	a.stats.Waiting--
	a.stats.Fighting++
	return cloneSession(state.data), nil
}

// Reel records one operation number for the current frame.
func (a *FishingTensionArbiter) Reel(playerID string, opNo int64) (FishingSession, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	state, ok := a.sessions[playerID]
	if !ok {
		return FishingSession{}, ErrSessionNotFound
	}
	switch state.data.State {
	case FishWaiting:
		return cloneSession(state.data), ErrNotFighting
	case FishCaught, FishBroken, FishEnded:
		return cloneSession(state.data), ErrSessionClosed
	case FishFighting:
	default:
		return cloneSession(state.data), ErrSessionClosed
	}
	if opNo <= 0 {
		return cloneSession(state.data), ErrInvalidRequest
	}
	if err := validateConfig(a.cfg); err != nil {
		return FishingSession{}, err
	}
	if opNo <= state.data.LastOpNo {
		if opNo == state.data.LastOpNo {
			return cloneSession(state.data), nil
		}
		return cloneSession(state.data), ErrOutOfOrder
	}

	ops := state.pending[a.frame]
	for _, pendingOp := range ops {
		if pendingOp == opNo {
			return cloneSession(state.data), nil
		}
	}
	if len(ops) >= a.cfg.MaxOpsPerFrame {
		return cloneSession(state.data), ErrOpBudget
	}

	state.pending[a.frame] = append(ops, opNo)
	state.data.PendingOps = pendingCount(state.pending)
	return cloneSession(state.data), nil
}

// EndCast abandons a waiting or fighting session without a catch.
func (a *FishingTensionArbiter) EndCast(playerID string) (FishingSession, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	state, ok := a.sessions[playerID]
	if !ok {
		return FishingSession{}, ErrSessionNotFound
	}
	switch state.data.State {
	case FishWaiting:
		a.stats.Waiting--
	case FishFighting:
		a.stats.Fighting--
	case FishCaught, FishBroken, FishEnded:
		return cloneSession(state.data), ErrSessionClosed
	default:
		return cloneSession(state.data), ErrSessionClosed
	}

	state.data.State = FishEnded
	state.pending = make(map[int64][]int64)
	state.data.PendingOps = 0
	a.stats.Ended++
	return cloneSession(state.data), nil
}

// AdvanceTo resolves frame operations and advances fish phases.
func (a *FishingTensionArbiter) AdvanceTo(frame int64) ([]FishingSession, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.advanceTo(frame)
}

// Session returns the latest session of one player.
func (a *FishingTensionArbiter) Session(playerID string) (FishingSession, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	state, ok := a.sessions[playerID]
	if !ok {
		return FishingSession{}, false
	}
	return cloneSession(state.data), true
}

// Stats reports session counts and settled operation counts.
func (a *FishingTensionArbiter) Stats() FishingStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stats
}

type snapshotPending struct {
	Frame int64
	OpNos []int64
}

type snapshotSession struct {
	Session FishingSession
	Pending []snapshotPending
}

type fishingSnapshot struct {
	Magic    string
	Version  int
	Frame    int64
	Config   FishingConfig
	Stats    FishingStats
	Sessions []snapshotSession
}

// Snapshot exports frame position, sessions, pending operations and counters.
func (a *FishingTensionArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if err := validateConfig(a.cfg); err != nil {
		return nil, err
	}

	playerIDs := make([]string, 0, len(a.sessions))
	for playerID := range a.sessions {
		playerIDs = append(playerIDs, playerID)
	}
	sort.Strings(playerIDs)

	out := fishingSnapshot{
		Magic:    snapshotMagic,
		Version:  snapshotVersion,
		Frame:    a.frame,
		Config:   cloneConfig(a.cfg),
		Stats:    a.stats,
		Sessions: make([]snapshotSession, 0, len(playerIDs)),
	}
	for _, playerID := range playerIDs {
		state := a.sessions[playerID]
		ss := snapshotSession{Session: cloneSession(state.data)}
		for frame, ops := range state.pending {
			copied := append([]int64(nil), ops...)
			sort.Slice(copied, func(i, j int) bool { return copied[i] < copied[j] })
			ss.Pending = append(ss.Pending, snapshotPending{Frame: frame, OpNos: copied})
		}
		sort.Slice(ss.Pending, func(i, j int) bool { return ss.Pending[i].Frame < ss.Pending[j].Frame })
		out.Sessions = append(out.Sessions, ss)
	}
	return json.Marshal(out)
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *FishingTensionArbiter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snap fishingSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snap); err != nil {
		return ErrBadSnapshot
	}
	if err := ensureJSONEOF(decoder); err != nil {
		return ErrBadSnapshot
	}
	if snap.Magic != snapshotMagic || snap.Version != snapshotVersion || snap.Frame < 0 {
		return ErrBadSnapshot
	}
	if err := validateConfig(snap.Config); err != nil {
		return ErrBadSnapshot
	}

	sessions := make(map[string]*fishingSession, len(snap.Sessions))
	for _, stored := range snap.Sessions {
		if !validSession(stored.Session) {
			return ErrBadSnapshot
		}
		if _, exists := sessions[stored.Session.PlayerID]; exists {
			return ErrBadSnapshot
		}
		state := &fishingSession{
			data:    cloneSession(stored.Session),
			pending: make(map[int64][]int64),
		}
		seen := make(map[int64]struct{})
		for _, pending := range stored.Pending {
			if pending.Frame != snap.Frame {
				return ErrBadSnapshot
			}
			for _, opNo := range pending.OpNos {
				if opNo <= 0 || opNo <= state.data.LastOpNo {
					return ErrBadSnapshot
				}
				if _, duplicate := seen[opNo]; duplicate {
					return ErrBadSnapshot
				}
				seen[opNo] = struct{}{}
				state.pending[pending.Frame] = append(state.pending[pending.Frame], opNo)
			}
			if len(state.pending[pending.Frame]) > snap.Config.MaxOpsPerFrame {
				return ErrBadSnapshot
			}
		}
		state.data.PendingOps = pendingCount(state.pending)
		if stored.Session.PendingOps != state.data.PendingOps {
			return ErrBadSnapshot
		}
		if err := validateSessionForSnapshot(state, snap.Frame, snap.Config); err != nil {
			return ErrBadSnapshot
		}
		sessions[state.data.PlayerID] = state
	}

	if err := validateSnapshotStats(snap.Stats, sessions); err != nil {
		return ErrBadSnapshot
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg = cloneConfig(snap.Config)
	a.frame = snap.Frame
	a.sessions = sessions
	a.stats = snap.Stats
	return nil
}

func (a *FishingTensionArbiter) advanceTo(target int64) ([]FishingSession, error) {
	if err := validateConfig(a.cfg); err != nil {
		return nil, err
	}
	if target < a.frame {
		return nil, ErrFrameBackwards
	}
	if target == a.frame {
		return []FishingSession{}, nil
	}

	changed := make([]FishingSession, 0)
	changedPlayers := make(map[string]struct{})
	playerIDs := make([]string, 0, len(a.sessions))
	for playerID := range a.sessions {
		playerIDs = append(playerIDs, playerID)
	}
	sort.Strings(playerIDs)

	frame := a.frame
	for _, playerID := range playerIDs {
		state := a.sessions[playerID]
		if state.data.State != FishFighting {
			delete(state.pending, frame)
			continue
		}

		state.data.Phase = a.phaseAt(state.data.HookFrame, frame)
		if ops := state.pending[frame]; len(ops) > 0 {
			if a.settleOperation(state, minimumOp(ops)) {
				changedPlayers[playerID] = struct{}{}
			}
		}
		delete(state.pending, frame)
		state.data.PendingOps = pendingCount(state.pending)
	}

	// Operations are only accepted at the current frame, so there can be no
	// cached work in the frames between the old and new clock positions. The
	// phase at the destination is still derived from the full phase table,
	// including every wrap that an intermediate frame walk would perform.
	a.frame = target
	for _, playerID := range playerIDs {
		state := a.sessions[playerID]
		if state.data.State == FishFighting {
			state.data.Phase = a.phaseAt(state.data.HookFrame, a.frame)
		}
	}

	if len(changedPlayers) > 0 {
		playerIDs := make([]string, 0, len(changedPlayers))
		for playerID := range changedPlayers {
			playerIDs = append(playerIDs, playerID)
		}
		sort.Strings(playerIDs)
		for _, playerID := range playerIDs {
			changed = append(changed, cloneSession(a.sessions[playerID].data))
		}
	}
	return changed, nil
}

// settleOperation applies one operation at the session's current settlement
// frame. It returns true when the operation was settled.
func (a *FishingTensionArbiter) settleOperation(state *fishingSession, opNo int64) bool {
	if opNo <= state.data.LastOpNo {
		return false
	}

	if state.data.Phase == PhaseStruggle {
		state.data.Tension += a.cfg.StruggleTension
	}
	state.data.Reel += a.cfg.ReelGain
	state.data.SettledOps++
	state.data.LastOpNo = opNo
	a.stats.Ops++

	if state.data.Tension >= a.cfg.TensionLimit {
		state.data.State = FishBroken
		state.pending = make(map[int64][]int64)
		state.data.PendingOps = 0
		a.stats.Fighting--
		a.stats.Broken++
		return true
	}
	if state.data.Reel >= a.cfg.ReelTarget {
		state.data.State = FishCaught
		state.pending = make(map[int64][]int64)
		state.data.PendingOps = 0
		a.stats.Fighting--
		a.stats.Caught++
		return true
	}
	return true
}

func (a *FishingTensionArbiter) phaseAt(hookFrame, frame int64) string {
	offset := frame - hookFrame
	if offset < 0 {
		offset = 0
	}
	var total int64
	for _, span := range a.cfg.PhaseTable {
		total += span.Frames
	}
	position := offset % total
	for _, span := range a.cfg.PhaseTable {
		if position < span.Frames {
			return span.Kind
		}
		position -= span.Frames
	}
	return a.cfg.PhaseTable[0].Kind
}

func cloneConfig(cfg FishingConfig) FishingConfig {
	cloned := cfg
	cloned.PhaseTable = append([]PhaseSpan(nil), cfg.PhaseTable...)
	return cloned
}

func cloneSession(session FishingSession) FishingSession {
	return session
}

func isActive(state string) bool {
	return state == FishWaiting || state == FishFighting
}

func pendingCount(pending map[int64][]int64) int {
	count := 0
	for _, ops := range pending {
		count += len(ops)
	}
	return count
}

func minimumOp(ops []int64) int64 {
	min := ops[0]
	for _, op := range ops[1:] {
		if op < min {
			min = op
		}
	}
	return min
}

func validateConfig(cfg FishingConfig) error {
	if cfg.TensionLimit <= 0 || cfg.ReelTarget <= 0 || cfg.ReelGain <= 0 ||
		cfg.StruggleTension <= 0 || cfg.MaxOpsPerFrame <= 0 ||
		len(cfg.PhaseTable) == 0 {
		return ErrInvalidConfig
	}

	var total int64
	previousKind := ""
	for _, span := range cfg.PhaseTable {
		if span.Frames <= 0 {
			return ErrInvalidConfig
		}
		if span.Kind != PhaseStruggle && span.Kind != PhaseRest {
			return ErrInvalidConfig
		}
		if previousKind != "" && previousKind == span.Kind {
			return ErrInvalidConfig
		}
		if total > (1<<63-1)-span.Frames {
			return ErrInvalidConfig
		}
		total += span.Frames
		previousKind = span.Kind
	}
	return nil
}

func validSession(session FishingSession) bool {
	if strings.TrimSpace(session.PlayerID) == "" || strings.TrimSpace(session.CastID) == "" {
		return false
	}
	if session.CastFrame < 0 || session.Tension < 0 || session.Reel < 0 ||
		session.SettledOps < 0 || session.LastOpNo < 0 || session.PendingOps < 0 {
		return false
	}
	switch session.State {
	case FishWaiting:
		return session.HookFrame == 0 && session.Phase == "" &&
			session.Tension == 0 && session.Reel == 0 &&
			session.SettledOps == 0 && session.LastOpNo == 0 &&
			session.PendingOps == 0
	case FishEnded:
		if session.HookFrame == 0 && session.Phase == "" {
			return session.Tension == 0 && session.Reel == 0 &&
				session.SettledOps == 0 && session.LastOpNo == 0 &&
				session.PendingOps == 0
		}
		return session.HookFrame >= session.CastFrame && session.Phase != ""
	case FishFighting, FishCaught, FishBroken:
		return session.HookFrame >= session.CastFrame && session.Phase != ""
	default:
		return false
	}
}

func validateSessionForSnapshot(state *fishingSession, frame int64, cfg FishingConfig) error {
	session := state.data
	if session.CastFrame > frame || session.HookFrame > frame {
		return ErrBadSnapshot
	}
	if len(state.pending) > 0 && session.State != FishFighting {
		return ErrBadSnapshot
	}
	if session.State == FishFighting {
		if phaseAtConfig(cfg, session.HookFrame, frame) != session.Phase {
			return ErrBadSnapshot
		}
	}
	return nil
}

func phaseAtConfig(cfg FishingConfig, hookFrame, frame int64) string {
	offset := frame - hookFrame
	if offset < 0 {
		offset = 0
	}
	var total int64
	for _, span := range cfg.PhaseTable {
		total += span.Frames
	}
	position := offset % total
	for _, span := range cfg.PhaseTable {
		if position < span.Frames {
			return span.Kind
		}
		position -= span.Frames
	}
	return cfg.PhaseTable[0].Kind
}

func validateSnapshotStats(stats FishingStats, sessions map[string]*fishingSession) error {
	if stats.Casts < 0 || stats.Waiting < 0 || stats.Fighting < 0 ||
		stats.Caught < 0 || stats.Broken < 0 || stats.Ended < 0 || stats.Ops < 0 {
		return ErrBadSnapshot
	}
	waiting, fighting := 0, 0
	for _, state := range sessions {
		switch state.data.State {
		case FishWaiting:
			waiting++
		case FishFighting:
			fighting++
		}
	}
	if waiting != stats.Waiting || fighting != stats.Fighting {
		return ErrBadSnapshot
	}
	return nil
}

func ensureJSONEOF(decoder *json.Decoder) error {
	var trailing any
	err := decoder.Decode(&trailing)
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err == nil {
		return errors.New("trailing JSON value")
	}
	return err
}
