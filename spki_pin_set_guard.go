package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Pin set states reported by State.
const (
	PinEmpty        = "empty"
	PinConfigured   = "configured"
	PinRotating     = "rotating"
	PinFailedClosed = "failed-closed"
)

// Errors reported while loading, rotating and checking a pin set.
var (
	ErrPinSetTooSmall   = errors.New("pin set requires a current pin and a backup pin")
	ErrPinDuplicate     = errors.New("pin already in set")
	ErrPinSetEmpty      = errors.New("pin set is empty")
	ErrInvalidChain     = errors.New("invalid certificate chain")
	ErrChainMismatch    = errors.New("certificate chain does not match pin set")
	ErrPinFailedClosed  = errors.New("pin set is failed closed")
	ErrInvalidPin       = errors.New("invalid pin")
	ErrPinBudget        = errors.New("pin budget exhausted")
	ErrInvalidPinConfig = errors.New("invalid pin configuration")
	ErrInvalidAdvance   = errors.New("invalid round advance")
	ErrPinNotPinned     = errors.New("pin not in current set")
	ErrBadSnapshot      = errors.New("malformed pin snapshot")
)

// PinConfig carries the pin bound and the coverage length in logical rounds.
type PinConfig struct {
	MaxPins     int
	CoverRounds int
}

// PinVerdict records one chain check outcome.
type PinVerdict struct {
	Matched    bool
	MatchedPin string
	Round      int
}

// Rotation describes the overlap window created by one rotation.
type Rotation struct {
	ActivePin     string
	RetiringPin   string
	RemoveAtRound int
	Pins          []string
}

// PinStats reports the pin set and chain check counters.
type PinStats struct {
	Pins         int
	Round        int
	Rotations    int
	Matches      int
	Mismatches   int
	FailedClosed bool
}

// retiringPin tracks a former active pin until its coverage window ends.
type retiringPin struct {
	Pin           string `json:"pin"`
	RemoveAtRound int    `json:"remove_at_round"`
}

// pinSnapshot is the on-wire representation used by Snapshot and Restore.
type pinSnapshot struct {
	Version      int           `json:"version"`
	Loaded       bool          `json:"loaded"`
	Pins         []string      `json:"pins"`
	Active       string        `json:"active"`
	Backup       string        `json:"backup"`
	Retiring     []retiringPin `json:"retiring"`
	Round        int           `json:"round"`
	State        string        `json:"state"`
	Rotations    int           `json:"rotations"`
	Matches      int           `json:"matches"`
	Mismatches   int           `json:"mismatches"`
	FailedClosed bool          `json:"failed_closed"`
}

const snapshotVersion = 1

// SpkiPinSetGuard owns the public key pin set, the active and backup pins and
// the rotation coverage window.
type SpkiPinSetGuard struct {
	cfg PinConfig
	mu  sync.Mutex

	loaded       bool
	pins         map[string]struct{}
	active       string
	backup       string
	retiring     []retiringPin
	round        int
	rotations    int
	matches      int
	mismatches   int
	failedClosed bool
}

// NewSpkiPinSetGuard builds an empty pin set guard.
func NewSpkiPinSetGuard(cfg PinConfig) *SpkiPinSetGuard {
	return &SpkiPinSetGuard{cfg: cfg}
}

// Config returns the configuration the guard was built with.
func (g *SpkiPinSetGuard) Config() PinConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

func isBlankPin(pin string) bool {
	return strings.TrimSpace(pin) == ""
}

func (g *SpkiPinSetGuard) stateLocked() string {
	switch {
	case !g.loaded:
		return PinEmpty
	case g.failedClosed:
		return PinFailedClosed
	case len(g.retiring) > 0:
		return PinRotating
	default:
		return PinConfigured
	}
}

func (g *SpkiPinSetGuard) sortedPinsLocked() []string {
	pins := make([]string, 0, len(g.pins))
	for pin := range g.pins {
		pins = append(pins, pin)
	}
	sort.Strings(pins)
	return pins
}

// Load installs the current chain pin and the off-chain backup pin.
func (g *SpkiPinSetGuard) Load(chainPin, backupPin string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.cfg.MaxPins < 2 {
		return ErrPinSetTooSmall
	}
	if isBlankPin(chainPin) || isBlankPin(backupPin) || chainPin == backupPin {
		return ErrPinSetTooSmall
	}

	next := map[string]struct{}{
		chainPin:  {},
		backupPin: {},
	}
	g.pins = next
	g.active = chainPin
	g.backup = backupPin
	g.retiring = nil
	g.round = 0
	g.rotations = 0
	g.matches = 0
	g.mismatches = 0
	g.failedClosed = false
	g.loaded = true
	return nil
}

// Pins returns the current pin set in dictionary order.
func (g *SpkiPinSetGuard) Pins() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.loaded {
		return []string{}
	}
	return g.sortedPinsLocked()
}

// ActivePin returns the pin currently expected on the chain.
func (g *SpkiPinSetGuard) ActivePin() (string, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.loaded {
		return "", false
	}
	return g.active, true
}

// BackupPin returns the off-chain backup pin.
func (g *SpkiPinSetGuard) BackupPin() (string, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.loaded {
		return "", false
	}
	return g.backup, true
}

// VerifyChain checks one certificate chain against the pin set.
func (g *SpkiPinSetGuard) VerifyChain(chainPins []string) (PinVerdict, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !g.loaded {
		return PinVerdict{}, ErrPinSetEmpty
	}
	if len(chainPins) == 0 {
		return PinVerdict{}, ErrInvalidChain
	}
	if g.failedClosed {
		return PinVerdict{}, ErrPinFailedClosed
	}

	for _, pin := range chainPins {
		if _, ok := g.pins[pin]; ok {
			g.matches++
			return PinVerdict{Matched: true, MatchedPin: pin, Round: g.round}, nil
		}
	}

	g.failedClosed = true
	g.mismatches++
	return PinVerdict{Matched: false, Round: g.round}, ErrChainMismatch
}

// Rotate adds a new pin before retiring the previous active pin.
func (g *SpkiPinSetGuard) Rotate(newPin string) (Rotation, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !g.loaded {
		return Rotation{}, ErrPinSetEmpty
	}
	if g.failedClosed {
		return Rotation{}, ErrPinFailedClosed
	}
	if g.cfg.CoverRounds <= 0 {
		return Rotation{}, ErrInvalidPinConfig
	}
	if isBlankPin(newPin) {
		return Rotation{}, ErrInvalidPin
	}
	if _, ok := g.pins[newPin]; ok {
		return Rotation{}, ErrPinDuplicate
	}
	if len(g.pins)+1 > g.cfg.MaxPins {
		return Rotation{}, ErrPinBudget
	}

	retiring := g.active
	removeAt := g.round + g.cfg.CoverRounds

	g.pins[newPin] = struct{}{}
	g.active = newPin
	g.retiring = append(g.retiring, retiringPin{Pin: retiring, RemoveAtRound: removeAt})
	g.rotations++

	return Rotation{
		ActivePin:     newPin,
		RetiringPin:   retiring,
		RemoveAtRound: removeAt,
		Pins:          g.sortedPinsLocked(),
	}, nil
}

// Advance moves the logical round and removes expired retiring pins.
func (g *SpkiPinSetGuard) Advance(rounds int) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if rounds < 0 {
		return g.round, ErrInvalidAdvance
	}
	if !g.loaded {
		return g.round, ErrPinSetEmpty
	}

	g.round += rounds
	if len(g.retiring) > 0 {
		remaining := g.retiring[:0]
		for _, entry := range g.retiring {
			if entry.RemoveAtRound <= g.round {
				delete(g.pins, entry.Pin)
				continue
			}
			remaining = append(remaining, entry)
		}
		g.retiring = remaining
	}
	return g.round, nil
}

// VerifyConnection checks the pin used by an established connection.
func (g *SpkiPinSetGuard) VerifyConnection(connPin string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !g.loaded {
		return ErrPinSetEmpty
	}
	if g.failedClosed {
		return ErrPinFailedClosed
	}
	if _, ok := g.pins[connPin]; !ok {
		return ErrPinNotPinned
	}
	return nil
}

// State returns one of the pin set state constants.
func (g *SpkiPinSetGuard) State() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stateLocked()
}

// Stats reports the pin set and chain check counters.
func (g *SpkiPinSetGuard) Stats() PinStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return PinStats{
		Pins:         len(g.pins),
		Round:        g.round,
		Rotations:    g.rotations,
		Matches:      g.matches,
		Mismatches:   g.mismatches,
		FailedClosed: g.failedClosed,
	}
}

// Snapshot exports the pin set, round, retiring pins and counters.
func (g *SpkiPinSetGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snap := pinSnapshot{
		Version:      snapshotVersion,
		Loaded:       g.loaded,
		Pins:         g.sortedPinsLocked(),
		Active:       g.active,
		Backup:       g.backup,
		Retiring:     append([]retiringPin(nil), g.retiring...),
		Round:        g.round,
		State:        g.stateLocked(),
		Rotations:    g.rotations,
		Matches:      g.matches,
		Mismatches:   g.mismatches,
		FailedClosed: g.failedClosed,
	}
	return json.Marshal(snap)
}

// Restore replaces the whole pin set state from a snapshot.
func (g *SpkiPinSetGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snap pinSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(snap); err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if !snap.Loaded {
		g.loaded = false
		g.pins = nil
		g.active = ""
		g.backup = ""
		g.retiring = nil
		g.round = 0
		g.rotations = 0
		g.matches = 0
		g.mismatches = 0
		g.failedClosed = false
		return nil
	}

	pins := make(map[string]struct{}, len(snap.Pins))
	for _, pin := range snap.Pins {
		pins[pin] = struct{}{}
	}
	g.loaded = true
	g.pins = pins
	g.active = snap.Active
	g.backup = snap.Backup
	g.retiring = append([]retiringPin(nil), snap.Retiring...)
	g.round = snap.Round
	g.rotations = snap.Rotations
	g.matches = snap.Matches
	g.mismatches = snap.Mismatches
	g.failedClosed = snap.FailedClosed
	return nil
}

func validateSnapshot(snap pinSnapshot) error {
	if snap.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	switch snap.State {
	case PinEmpty, PinConfigured, PinRotating, PinFailedClosed:
	default:
		return ErrBadSnapshot
	}
	if snap.Round < 0 || snap.Rotations < 0 || snap.Matches < 0 || snap.Mismatches < 0 {
		return ErrBadSnapshot
	}
	if !snap.Loaded {
		if len(snap.Pins) != 0 || snap.Active != "" || snap.Backup != "" || len(snap.Retiring) != 0 ||
			snap.State != PinEmpty || snap.FailedClosed {
			return ErrBadSnapshot
		}
		return nil
	}
	if len(snap.Pins) < 2 || isBlankPin(snap.Active) || isBlankPin(snap.Backup) ||
		snap.Active == snap.Backup {
		return ErrBadSnapshot
	}

	seen := make(map[string]struct{}, len(snap.Pins))
	for _, pin := range snap.Pins {
		if isBlankPin(pin) {
			return ErrBadSnapshot
		}
		if _, dup := seen[pin]; dup {
			return ErrBadSnapshot
		}
		seen[pin] = struct{}{}
	}
	if _, ok := seen[snap.Active]; !ok {
		return ErrBadSnapshot
	}
	if _, ok := seen[snap.Backup]; !ok {
		return ErrBadSnapshot
	}
	for _, entry := range snap.Retiring {
		if isBlankPin(entry.Pin) || entry.RemoveAtRound < 0 {
			return ErrBadSnapshot
		}
		if _, ok := seen[entry.Pin]; !ok {
			return ErrBadSnapshot
		}
		if entry.Pin == snap.Active || entry.Pin == snap.Backup {
			return ErrBadSnapshot
		}
	}
	switch {
	case snap.FailedClosed && snap.State != PinFailedClosed:
		return ErrBadSnapshot
	case !snap.FailedClosed && len(snap.Retiring) > 0 && snap.State != PinRotating:
		return ErrBadSnapshot
	case !snap.FailedClosed && len(snap.Retiring) == 0 && snap.State != PinConfigured:
		return ErrBadSnapshot
	}
	return nil
}
