package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
)

// Errors reported while registering maps and while voting, selecting and
// advancing a round.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrInvalidConfig   = errors.New("invalid rotation config")
	ErrInvalidMap      = errors.New("invalid map")
	ErrMapExists       = errors.New("map already exists")
	ErrMapNotFound     = errors.New("map not found")
	ErrMapNotCandidate = errors.New("map is not a candidate in this round")
	ErrRoundState      = errors.New("operation not allowed in the current round phase")
	ErrRoundLocked     = errors.New("round already has a locked selection")
	ErrNoVote          = errors.New("player has no vote in this round")
	ErrNoMaps          = errors.New("no enabled maps registered")
	ErrFrameOrder      = errors.New("frame order violation")
	ErrBadSnapshot     = errors.New("malformed rotation snapshot")
)

const (
	// PhaseReady means the next round may start.
	PhaseReady = "ready"
	// PhaseVoting means votes are being accepted for the current round.
	PhaseVoting = "voting"
	// PhaseLocked means the current round already has a locked selection.
	PhaseLocked = "locked"
)

// RotationConfig carries the candidate window and the minimum candidate
// count. A non-positive window means that recent maps are not excluded.
type RotationConfig struct {
	NoRepeatWindow int
	MinCandidates  int
}

// MapSpec describes one map and its vote weight.
type MapSpec struct {
	MapID  string
	Weight int
}

// RoundRecord is one completed selection.
type RoundRecord struct {
	Round int
	MapID string
	Frame int64
}

// RoundView is the externally visible state of the current round.
type RoundView struct {
	Round      int
	Phase      string
	Candidates []string
	Scores     map[string]int
	Selected   string
	Widened    bool
	Voters     int
}

// RotationStats reports round and vote counters.
type RotationStats struct {
	Rounds        int
	Votes         int
	Selections    int
	WidenedRounds int
	PlayersLeft   int
}

type mapRecord struct {
	Spec MapSpec
}

type roundState struct {
	Round      int
	Phase      string
	Candidates []string
	Votes      map[string]string
	Selected   string
	Widened    bool
	Frame      int64
}

type mapSnapshot struct {
	MapID  string `json:"map_id"`
	Weight int    `json:"weight"`
}

type roundSnapshot struct {
	Round      int               `json:"round"`
	Phase      string            `json:"phase"`
	Candidates []string          `json:"candidates"`
	Votes      map[string]string `json:"votes"`
	Selected   string            `json:"selected"`
	Widened    bool              `json:"widened"`
	Frame      int64             `json:"frame"`
}

type rotationSnapshot struct {
	Maps      []mapSnapshot  `json:"maps"`
	History   []RoundRecord  `json:"history"`
	Current   *roundSnapshot `json:"current"`
	LastFrame int64          `json:"last_frame"`
	Stats     RotationStats  `json:"stats"`
}

// MapRotationArbiter owns the map table, the recent-use history and the
// voting state of the current round.
type MapRotationArbiter struct {
	cfg       RotationConfig
	mu        sync.Mutex
	maps      map[string]*mapRecord
	order     []string
	history   []RoundRecord
	current   *roundState
	lastFrame int64
	stats     RotationStats
}

// NewMapRotationArbiter builds an arbiter with the first round ready.
func NewMapRotationArbiter(cfg RotationConfig) *MapRotationArbiter {
	return &MapRotationArbiter{
		cfg:     cfg,
		maps:    make(map[string]*mapRecord),
		current: &roundState{Round: 1, Phase: PhaseReady, Votes: make(map[string]string)},
	}
}

// Config returns the rotation bounds.
func (a *MapRotationArbiter) Config() RotationConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

func nonBlankID(id string) bool {
	return strings.TrimSpace(id) != ""
}

func containsID(ids []string, target string) bool {
	for _, id := range ids {
		if id == target {
			return true
		}
	}
	return false
}

// frameAllowed enforces the single monotonic frame sequence shared by every
// framed operation. A frame equal to the largest processed frame is valid.
func (a *MapRotationArbiter) frameAllowed(frame int64) bool {
	return frame >= a.lastFrame
}

// candidatesAtWindow computes the candidate list for one exclusion window:
// registered maps kept in registration order, minus the maps selected in the
// most recent window rounds of history. A non-positive window excludes
// nothing.
func (a *MapRotationArbiter) candidatesAtWindow(window int) []string {
	excluded := make(map[string]struct{})
	if window > 0 {
		start := len(a.history) - window
		if start < 0 {
			start = 0
		}
		for i := start; i < len(a.history); i++ {
			excluded[a.history[i].MapID] = struct{}{}
		}
	}
	candidates := make([]string, 0, len(a.order))
	for _, mapID := range a.order {
		if _, banned := excluded[mapID]; !banned {
			candidates = append(candidates, mapID)
		}
	}
	return candidates
}

// resolveCandidates starts at the configured window and relaxes it one round
// at a time until at least MinCandidates maps remain or the window reaches
// zero. Shrinking the window by exactly one round admits the map selected
// window rounds ago first; the map from the most recent round is admitted
// last, at window zero.
func (a *MapRotationArbiter) resolveCandidates() (candidates []string, effectiveWindow int, widened bool) {
	baseWindow := a.cfg.NoRepeatWindow
	if baseWindow < 0 {
		baseWindow = 0
	}
	minCandidates := a.cfg.MinCandidates
	if minCandidates < 1 {
		minCandidates = 1
	}
	window := baseWindow
	for {
		candidates = a.candidatesAtWindow(window)
		if len(candidates) >= minCandidates || window == 0 {
			effectiveWindow = window
			break
		}
		window--
	}
	widened = effectiveWindow < baseWindow
	return candidates, effectiveWindow, widened
}

// tallyLocked counts ballots per candidate and applies each map's weight.
// The caller must hold a.mu.
func (a *MapRotationArbiter) tallyLocked(current *roundState) (scores map[string]int, voteCounts map[string]int) {
	voteCounts = make(map[string]int)
	for _, mapID := range current.Votes {
		voteCounts[mapID]++
	}
	scores = make(map[string]int, len(current.Candidates))
	for _, mapID := range current.Candidates {
		weight := 0
		if record, ok := a.maps[mapID]; ok {
			weight = record.Spec.Weight
		}
		scores[mapID] = voteCounts[mapID] * weight
	}
	return scores, voteCounts
}

// pickWinner returns the deterministic locked map. The highest weighted score
// wins; equal scores break by ascending map identifier. With no ballots at
// all the rotation-table order decides and the first candidate is returned.
func pickWinner(candidates []string, scores map[string]int, voteCounts map[string]int) string {
	if len(candidates) == 0 {
		return ""
	}
	winner := candidates[0]
	if len(voteCounts) == 0 {
		return winner
	}
	for _, mapID := range candidates[1:] {
		switch {
		case scores[mapID] > scores[winner]:
			winner = mapID
		case scores[mapID] == scores[winner] && mapID < winner:
			winner = mapID
		}
	}
	return winner
}

// viewLocked builds a defensive copy of the current round as a RoundView.
// The caller must hold a.mu.
func (a *MapRotationArbiter) viewLocked() RoundView {
	view := RoundView{Scores: make(map[string]int)}
	current := a.current
	if current == nil {
		return view
	}
	scores, _ := a.tallyLocked(current)
	view.Round = current.Round
	view.Phase = current.Phase
	view.Candidates = append([]string(nil), current.Candidates...)
	view.Scores = scores
	view.Selected = current.Selected
	view.Widened = current.Widened
	view.Voters = len(current.Votes)
	return view
}

// RegisterMap adds one map to the rotation table. Registration order is the
// stable rotation order; a failed validation or duplicate changes nothing.
func (a *MapRotationArbiter) RegisterMap(spec MapSpec) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !nonBlankID(spec.MapID) || spec.Weight <= 0 {
		return ErrInvalidMap
	}
	if _, exists := a.maps[spec.MapID]; exists {
		return ErrMapExists
	}
	a.maps[spec.MapID] = &mapRecord{Spec: spec}
	a.order = append(a.order, spec.MapID)
	return nil
}

// BeginRound opens voting for the current round and fixes its candidate set.
func (a *MapRotationArbiter) BeginRound(frame int64) (RoundView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.frameAllowed(frame) {
		return RoundView{}, ErrFrameOrder
	}
	if a.current == nil || a.current.Phase != PhaseReady {
		return RoundView{}, ErrRoundState
	}
	if len(a.order) == 0 {
		return RoundView{}, ErrNoMaps
	}
	candidates, _, widened := a.resolveCandidates()
	a.current = &roundState{
		Round:      a.current.Round,
		Phase:      PhaseVoting,
		Candidates: candidates,
		Votes:      make(map[string]string),
		Widened:    widened,
		Frame:      frame,
	}
	a.lastFrame = frame
	if widened {
		a.stats.WidenedRounds++
	}
	return a.viewLocked(), nil
}

// Vote records or replaces one player's vote in the current round.
func (a *MapRotationArbiter) Vote(playerID, mapID string, frame int64) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.frameAllowed(frame) {
		return ErrFrameOrder
	}
	current := a.current
	if current == nil || current.Phase != PhaseVoting {
		return ErrRoundState
	}
	if !nonBlankID(playerID) || !nonBlankID(mapID) {
		return ErrInvalidRequest
	}
	if !containsID(current.Candidates, mapID) {
		return ErrMapNotCandidate
	}
	// Replacing the player's previous ballot keeps one vote per player and
	// never accumulates.
	current.Votes[playerID] = mapID
	a.stats.Votes++
	a.lastFrame = frame
	return nil
}

// Leave records that a player left during the round. The player's ballot is
// retained for the final tally; a player without a vote gets ErrNoVote.
func (a *MapRotationArbiter) Leave(playerID string, frame int64) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.frameAllowed(frame) {
		return ErrFrameOrder
	}
	current := a.current
	if current == nil {
		return ErrNoVote
	}
	if _, voted := current.Votes[playerID]; !voted {
		return ErrNoVote
	}
	a.stats.PlayersLeft++
	a.lastFrame = frame
	return nil
}

// Select locks one map for the current round inside a single critical
// section. A round can be locked exactly once.
func (a *MapRotationArbiter) Select(frame int64) (RoundView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.frameAllowed(frame) {
		return RoundView{}, ErrFrameOrder
	}
	current := a.current
	if current == nil {
		return RoundView{}, ErrRoundState
	}
	if current.Phase == PhaseLocked {
		return RoundView{}, ErrRoundLocked
	}
	if current.Phase != PhaseVoting {
		return RoundView{}, ErrRoundState
	}
	scores, voteCounts := a.tallyLocked(current)
	selected := pickWinner(current.Candidates, scores, voteCounts)
	current.Selected = selected
	current.Phase = PhaseLocked
	a.history = append(a.history, RoundRecord{
		Round: current.Round,
		MapID: selected,
		Frame: frame,
	})
	a.stats.Selections++
	a.lastFrame = frame
	return a.viewLocked(), nil
}

// Advance completes loading of the locked map and moves to the next ready
// round. It is the only transition that increments the round number.
func (a *MapRotationArbiter) Advance(frame int64) (RoundView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.frameAllowed(frame) {
		return RoundView{}, ErrFrameOrder
	}
	current := a.current
	if current == nil || current.Phase != PhaseLocked {
		return RoundView{}, ErrRoundState
	}
	a.stats.Rounds++
	a.current = &roundState{
		Round: current.Round + 1,
		Phase: PhaseReady,
		Votes: make(map[string]string),
		Frame: frame,
	}
	a.lastFrame = frame
	return a.viewLocked(), nil
}

// CurrentRound returns the current round state.
func (a *MapRotationArbiter) CurrentRound() RoundView {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.viewLocked()
}

// History returns completed selections in round order.
func (a *MapRotationArbiter) History() []RoundRecord {
	a.mu.Lock()
	defer a.mu.Unlock()
	history := make([]RoundRecord, 0, len(a.history))
	history = append(history, a.history...)
	return history
}

// Stats reports round and vote counters.
func (a *MapRotationArbiter) Stats() RotationStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stats
}

// Snapshot exports the map table, history and current round.
func (a *MapRotationArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	snapshot := rotationSnapshot{
		Maps:      make([]mapSnapshot, 0, len(a.order)),
		History:   make([]RoundRecord, 0, len(a.history)),
		LastFrame: a.lastFrame,
		Stats:     a.stats,
	}
	for _, mapID := range a.order {
		snapshot.Maps = append(snapshot.Maps, mapSnapshot{
			MapID:  mapID,
			Weight: a.maps[mapID].Spec.Weight,
		})
	}
	snapshot.History = append(snapshot.History, a.history...)
	if a.current != nil {
		votes := make(map[string]string, len(a.current.Votes))
		for playerID, mapID := range a.current.Votes {
			votes[playerID] = mapID
		}
		snapshot.Current = &roundSnapshot{
			Round:      a.current.Round,
			Phase:      a.current.Phase,
			Candidates: append([]string(nil), a.current.Candidates...),
			Votes:      votes,
			Selected:   a.current.Selected,
			Widened:    a.current.Widened,
			Frame:      a.current.Frame,
		}
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("marshal rotation snapshot: %w", err)
	}
	return data, nil
}

// validateSnapshot checks the structural invariants of a decoded snapshot
// before any live state is touched.
func validateSnapshot(snapshot *rotationSnapshot) error {
	if snapshot == nil || snapshot.Current == nil {
		return errors.New("missing current round")
	}
	if snapshot.LastFrame < 0 {
		return errors.New("negative last frame")
	}
	maps := make(map[string]struct{}, len(snapshot.Maps))
	for _, mapEntry := range snapshot.Maps {
		if !nonBlankID(mapEntry.MapID) || mapEntry.Weight <= 0 {
			return errors.New("invalid map entry")
		}
		if _, duplicate := maps[mapEntry.MapID]; duplicate {
			return errors.New("duplicate map entry")
		}
		maps[mapEntry.MapID] = struct{}{}
	}
	for _, record := range snapshot.History {
		if record.Round <= 0 || !nonBlankID(record.MapID) {
			return errors.New("invalid history record")
		}
		if _, known := maps[record.MapID]; !known {
			return errors.New("history references unknown map")
		}
	}
	current := snapshot.Current
	if current.Round <= 0 {
		return errors.New("invalid current round number")
	}
	switch current.Phase {
	case PhaseReady, PhaseVoting, PhaseLocked:
	default:
		return errors.New("invalid round phase")
	}
	candidates := make(map[string]struct{}, len(current.Candidates))
	for _, candidate := range current.Candidates {
		if !nonBlankID(candidate) {
			return errors.New("blank candidate")
		}
		if _, known := maps[candidate]; !known {
			return errors.New("candidate references unknown map")
		}
		if _, duplicate := candidates[candidate]; duplicate {
			return errors.New("duplicate candidate")
		}
		candidates[candidate] = struct{}{}
	}
	for playerID, mapID := range current.Votes {
		if !nonBlankID(playerID) || !nonBlankID(mapID) {
			return errors.New("invalid vote entry")
		}
		if _, candidate := candidates[mapID]; !candidate {
			return errors.New("vote references non-candidate")
		}
	}
	switch current.Phase {
	case PhaseVoting:
		if current.Selected != "" {
			return errors.New("voting round carries a selection")
		}
		if len(current.Candidates) == 0 {
			return errors.New("voting round without candidates")
		}
	case PhaseLocked:
		if !nonBlankID(current.Selected) {
			return errors.New("locked round without selection")
		}
		if _, candidate := candidates[current.Selected]; !candidate {
			return errors.New("selection is not a candidate")
		}
	}
	if snapshot.Stats.Rounds < 0 || snapshot.Stats.Votes < 0 ||
		snapshot.Stats.Selections < 0 || snapshot.Stats.WidenedRounds < 0 ||
		snapshot.Stats.PlayersLeft < 0 {
		return errors.New("negative stats")
	}
	return nil
}

// Restore replaces the whole arbiter state from a snapshot. A malformed or
// internally inconsistent payload returns ErrBadSnapshot and leaves the
// existing state untouched.
func (a *MapRotationArbiter) Restore(data []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(strings.TrimSpace(string(data))) == 0 {
		return ErrBadSnapshot
	}
	var snapshot rotationSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(&snapshot); err != nil {
		return ErrBadSnapshot
	}

	maps := make(map[string]*mapRecord, len(snapshot.Maps))
	order := make([]string, 0, len(snapshot.Maps))
	for _, mapEntry := range snapshot.Maps {
		maps[mapEntry.MapID] = &mapRecord{Spec: MapSpec{MapID: mapEntry.MapID, Weight: mapEntry.Weight}}
		order = append(order, mapEntry.MapID)
	}
	history := make([]RoundRecord, 0, len(snapshot.History))
	history = append(history, snapshot.History...)

	current := &roundState{
		Round:      snapshot.Current.Round,
		Phase:      snapshot.Current.Phase,
		Candidates: append([]string(nil), snapshot.Current.Candidates...),
		Votes:      make(map[string]string, len(snapshot.Current.Votes)),
		Selected:   snapshot.Current.Selected,
		Widened:    snapshot.Current.Widened,
		Frame:      snapshot.Current.Frame,
	}
	for playerID, mapID := range snapshot.Current.Votes {
		current.Votes[playerID] = mapID
	}

	a.maps = maps
	a.order = order
	a.history = history
	a.current = current
	a.lastFrame = snapshot.LastFrame
	a.stats = snapshot.Stats
	return nil
}
