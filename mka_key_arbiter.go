package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while electing the key server, distributing session keys and
// receiving protected frames.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrParticipantBudget  = errors.New("participant budget exhausted")
	ErrParticipantUnknown = errors.New("participant unknown")
	ErrNotKeyServer       = errors.New("not the elected key server")
	ErrKeyRegression      = errors.New("key number regression")
	ErrKeyUnknown         = errors.New("key unknown")
	ErrKeyUnavailable     = errors.New("key not available")
	ErrKeyNotInstalled    = errors.New("key not installed on channel")
	ErrChannelUnknown     = errors.New("channel unknown")
	ErrBadSnapshot        = errors.New("malformed mka snapshot")
)

// MkaConfig carries the per-channel replay window, the participant bound and
// the drain period expressed in logical ticks.
type MkaConfig struct {
	MaxReplayWindow int
	MaxParticipants int
	DrainTicks      int
}

// MkaParticipant is one participant of the connectivity association.
type MkaParticipant struct {
	ID       string
	Priority int
	PortID   int
	Active   bool
}

// MkaElection reports the current key server election.
type MkaElection struct {
	ServerID     string
	PortID       int
	Priority     int
	Generation   int
	Participants int
}

// MkaKey is one session key distributed by the elected server.
type MkaKey struct {
	KeyNumber     int
	ServerID      string
	DistributedAt int
	State         string
	DrainUntil    int
}

// MkaChannel tracks the installed key and the message number window of one
// secure channel.
type MkaChannel struct {
	ChannelID string
	KeyNumber int
	Watermark int
	Window    int
}

// MkaFrame is one received protected frame.
type MkaFrame struct {
	ChannelID     string
	KeyNumber     int
	MessageNumber int
}

// MkaDecision reports the receive decision for one frame.
type MkaDecision struct {
	Accepted  bool
	Reason    string
	KeyNumber int
	Watermark int
}

// MkaStats reports election, key and receive totals.
type MkaStats struct {
	Participants int
	Elections    int
	Keys         int
	Installed    int
	Draining     int
	Retired      int
	Received     int
	Accepted     int
	Dropped      int
	Rejected     int
}

// MkaKeyArbiter owns participants, the elected key server, distributed keys and
// the per-channel replay windows.
type MkaKeyArbiter struct {
	cfg MkaConfig
	mu  sync.Mutex
}

// NewMkaKeyArbiter builds an empty arbiter with the given limits.
func NewMkaKeyArbiter(cfg MkaConfig) *MkaKeyArbiter {
	return &MkaKeyArbiter{cfg: cfg}
}

// Config returns the limits the arbiter was built with.
func (a *MkaKeyArbiter) Config() MkaConfig {
	return a.cfg
}

// Join adds or updates one participant and returns the new election.
func (a *MkaKeyArbiter) Join(p MkaParticipant) (MkaElection, error) {
	return MkaElection{}, errNotImplemented
}

// Leave removes one participant and returns the new election.
func (a *MkaKeyArbiter) Leave(participantID string, portID int) (MkaElection, error) {
	return MkaElection{}, errNotImplemented
}

// Election returns the current key server election.
func (a *MkaKeyArbiter) Election() MkaElection {
	return MkaElection{}
}

// DistributeKey records one session key distributed by the elected server.
func (a *MkaKeyArbiter) DistributeKey(serverID string, keyNumber, now int) (MkaKey, error) {
	return MkaKey{}, errNotImplemented
}

// InstallKey installs one distributed key on a channel and moves the previous
// key into the draining state.
func (a *MkaKeyArbiter) InstallKey(channelID string, keyNumber, now int) error {
	return errNotImplemented
}

// Tick retires draining keys whose deadline passed and returns how many keys
// were retired.
func (a *MkaKeyArbiter) Tick(now int) (int, error) {
	return 0, errNotImplemented
}

// KeyInfo returns one distributed key.
func (a *MkaKeyArbiter) KeyInfo(keyNumber int) (MkaKey, bool) {
	return MkaKey{}, false
}

// ChannelInfo returns one secure channel.
func (a *MkaKeyArbiter) ChannelInfo(channelID string) (MkaChannel, bool) {
	return MkaChannel{}, false
}

// Receive decides one protected frame against the channel key and window.
func (a *MkaKeyArbiter) Receive(frame MkaFrame, now int) (MkaDecision, error) {
	return MkaDecision{}, errNotImplemented
}

// Stats reports the accumulated counters.
func (a *MkaKeyArbiter) Stats() MkaStats {
	return MkaStats{}
}

// Snapshot exports participants, keys, channels, windows and counters.
func (a *MkaKeyArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *MkaKeyArbiter) Restore(data []byte) error {
	return errNotImplemented
}
