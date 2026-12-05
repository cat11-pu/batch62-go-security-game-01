package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
	return a.cfg
}

// RegisterMap adds one map to the rotation table.
func (a *MapRotationArbiter) RegisterMap(spec MapSpec) error {
	return errNotImplemented
}

// BeginRound opens voting for the current round and fixes its candidate set.
func (a *MapRotationArbiter) BeginRound(frame int64) (RoundView, error) {
	return RoundView{}, errNotImplemented
}

// Vote records or replaces one player's vote in the current round.
func (a *MapRotationArbiter) Vote(playerID, mapID string, frame int64) error {
	return errNotImplemented
}

// Leave records that a player left during voting without withdrawing a vote.
func (a *MapRotationArbiter) Leave(playerID string, frame int64) error {
	return errNotImplemented
}

// Select locks one map for the current round.
func (a *MapRotationArbiter) Select(frame int64) (RoundView, error) {
	return RoundView{}, errNotImplemented
}

// Advance completes loading of the locked map and starts the next round.
func (a *MapRotationArbiter) Advance(frame int64) (RoundView, error) {
	return RoundView{}, errNotImplemented
}

// CurrentRound returns the current round state.
func (a *MapRotationArbiter) CurrentRound() RoundView {
	return RoundView{}
}

// History returns completed selections in round order.
func (a *MapRotationArbiter) History() []RoundRecord {
	return nil
}

// Stats reports round and vote counters.
func (a *MapRotationArbiter) Stats() RotationStats {
	return RotationStats{}
}

// Snapshot exports the map table, history and current round.
func (a *MapRotationArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *MapRotationArbiter) Restore(data []byte) error {
	return errNotImplemented
}
