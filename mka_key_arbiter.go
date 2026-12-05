package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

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

const (
	keyStateDistributed = "distributed"
	keyStateInstalled   = "installed"
	keyStateDraining    = "draining"
	keyStateRetired     = "retired"

	snapshotMagic   = "MKASNAP1"
	snapshotVersion = uint32(1)
	snapshotHeader  = 8 + 4 + 4 + sha256.Size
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

type participantKey struct {
	id     string
	portID int
}

type channelState struct {
	channel    MkaChannel
	seen       map[int]struct{}
	activeKeys map[int]struct{}
}

// MkaKeyArbiter owns participants, the elected key server, distributed keys and
// the per-channel replay windows.
type MkaKeyArbiter struct {
	cfg MkaConfig

	mu           sync.Mutex
	participants map[participantKey]MkaParticipant
	election     MkaElection
	generation   int
	keys         map[int]MkaKey
	maxKeyNumber int
	channels     map[string]*channelState

	received int
	accepted int
	dropped  int
	rejected int
}

// NewMkaKeyArbiter builds an empty arbiter with the given limits.
func NewMkaKeyArbiter(cfg MkaConfig) *MkaKeyArbiter {
	return &MkaKeyArbiter{
		cfg:          cfg,
		participants: make(map[participantKey]MkaParticipant),
		keys:         make(map[int]MkaKey),
		channels:     make(map[string]*channelState),
	}
}

// Config returns the limits the arbiter was built with.
func (a *MkaKeyArbiter) Config() MkaConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// Join adds or updates one participant and returns the new election.
func (a *MkaKeyArbiter) Join(p MkaParticipant) (MkaElection, error) {
	if p.ID == "" || p.Priority < 0 || p.PortID < 0 {
		return MkaElection{}, ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	key := participantKey{id: p.ID, portID: p.PortID}
	_, exists := a.participants[key]
	if !exists && a.cfg.MaxParticipants > 0 && len(a.participants) >= a.cfg.MaxParticipants {
		return MkaElection{}, ErrParticipantBudget
	}

	a.participants[key] = p
	a.recomputeElectionLocked()
	return a.election, nil
}

// Leave removes one participant and returns the new election.
func (a *MkaKeyArbiter) Leave(participantID string, portID int) (MkaElection, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	key := participantKey{id: participantID, portID: portID}
	if _, ok := a.participants[key]; !ok {
		return MkaElection{}, ErrParticipantUnknown
	}
	delete(a.participants, key)
	a.recomputeElectionLocked()
	return a.election, nil
}

// Election returns the current key server election.
func (a *MkaKeyArbiter) Election() MkaElection {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.election
}

// DistributeKey records one session key distributed by the elected server.
func (a *MkaKeyArbiter) DistributeKey(serverID string, keyNumber, now int) (MkaKey, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.election.ServerID == "" || serverID != a.election.ServerID {
		return MkaKey{}, ErrNotKeyServer
	}
	if keyNumber <= 0 || now < 0 {
		return MkaKey{}, ErrInvalidRequest
	}
	if keyNumber <= a.maxKeyNumber {
		return MkaKey{}, ErrKeyRegression
	}

	key := MkaKey{
		KeyNumber:     keyNumber,
		ServerID:      serverID,
		DistributedAt: now,
		State:         keyStateDistributed,
	}
	a.keys[keyNumber] = key
	a.maxKeyNumber = keyNumber
	return key, nil
}

// InstallKey installs one distributed key on a channel and moves the previous
// key into the draining state.
func (a *MkaKeyArbiter) InstallKey(channelID string, keyNumber, now int) error {
	if channelID == "" || now < 0 {
		return ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	key, ok := a.keys[keyNumber]
	if !ok {
		return ErrKeyUnknown
	}
	if key.State == keyStateRetired {
		return ErrKeyUnavailable
	}

	channel, exists := a.channels[channelID]
	if exists {
		if keyNumber < channel.channel.KeyNumber {
			return ErrKeyRegression
		}
		if keyNumber == channel.channel.KeyNumber {
			return nil
		}
		if key.State == keyStateDraining {
			return ErrKeyUnavailable
		}
	} else if key.State == keyStateDraining {
		return ErrKeyUnavailable
	}

	if !exists {
		channel = &channelState{
			channel: MkaChannel{
				ChannelID: channelID,
				KeyNumber: keyNumber,
				Watermark: 0,
				Window:    a.replayWindowLocked(),
			},
			seen:       make(map[int]struct{}),
			activeKeys: make(map[int]struct{}),
		}
		a.channels[channelID] = channel
	} else {
		oldNumber := channel.channel.KeyNumber
		if old, found := a.keys[oldNumber]; found && old.State != keyStateRetired {
			old.State = keyStateDraining
			old.DrainUntil = now + a.cfg.DrainTicks
			a.keys[oldNumber] = old
		}
		channel.channel.KeyNumber = keyNumber
	}

	key.State = keyStateInstalled
	a.keys[keyNumber] = key
	channel.activeKeys[keyNumber] = struct{}{}
	return nil
}

// Tick retires draining keys whose deadline passed and returns how many keys
// were retired.
func (a *MkaKeyArbiter) Tick(now int) (int, error) {
	if now < 0 {
		return 0, ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	retired := 0
	for number, key := range a.keys {
		if key.State == keyStateDraining && now > key.DrainUntil {
			key.State = keyStateRetired
			a.keys[number] = key
			retired++
		}
	}
	return retired, nil
}

// KeyInfo returns one distributed key.
func (a *MkaKeyArbiter) KeyInfo(keyNumber int) (MkaKey, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	key, ok := a.keys[keyNumber]
	return key, ok
}

// ChannelInfo returns one secure channel.
func (a *MkaKeyArbiter) ChannelInfo(channelID string) (MkaChannel, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	channel, ok := a.channels[channelID]
	if !ok {
		return MkaChannel{}, false
	}
	return channel.channel, true
}

// Receive decides one protected frame against the channel key and window.
func (a *MkaKeyArbiter) Receive(frame MkaFrame, now int) (MkaDecision, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.received++

	channel, ok := a.channels[frame.ChannelID]
	if !ok {
		a.rejected++
		return MkaDecision{}, ErrChannelUnknown
	}

	key, ok := a.keys[frame.KeyNumber]
	if !ok {
		a.rejected++
		return MkaDecision{KeyNumber: frame.KeyNumber, Watermark: channel.channel.Watermark}, ErrKeyUnknown
	}

	if !a.keyUsableForChannelLocked(channel, key, now) {
		a.rejected++
		return MkaDecision{KeyNumber: frame.KeyNumber, Watermark: channel.channel.Watermark}, ErrKeyNotInstalled
	}

	watermark := channel.channel.Watermark
	width := channel.channel.Window
	if width < 1 {
		width = 1
	}
	lower := watermark - width + 1
	upper := watermark + width
	messageNumber := frame.MessageNumber

	if messageNumber <= 0 || messageNumber < lower || messageNumber > upper {
		a.dropped++
		return MkaDecision{
			Accepted:  false,
			Reason:    "outside-window",
			KeyNumber: frame.KeyNumber,
			Watermark: watermark,
		}, nil
	}

	if messageNumber <= watermark {
		if _, seen := channel.seen[messageNumber]; seen {
			a.dropped++
			return MkaDecision{
				Accepted:  false,
				Reason:    "replay",
				KeyNumber: frame.KeyNumber,
				Watermark: watermark,
			}, nil
		}
		channel.seen[messageNumber] = struct{}{}
		a.accepted++
		return MkaDecision{
			Accepted:  true,
			KeyNumber: frame.KeyNumber,
			Watermark: watermark,
		}, nil
	}

	channel.channel.Watermark = messageNumber
	channel.seen[messageNumber] = struct{}{}
	purgeBefore := messageNumber - width + 1
	for seenNumber := range channel.seen {
		if seenNumber < purgeBefore {
			delete(channel.seen, seenNumber)
		}
	}
	a.accepted++
	return MkaDecision{
		Accepted:  true,
		KeyNumber: frame.KeyNumber,
		Watermark: messageNumber,
	}, nil
}

// Stats reports the accumulated counters.
func (a *MkaKeyArbiter) Stats() MkaStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.statsLocked()
}

type channelSnapshot struct {
	ChannelID  string `json:"channel_id"`
	KeyNumber  int    `json:"key_number"`
	Watermark  int    `json:"watermark"`
	Window     int    `json:"window"`
	Seen       []int  `json:"seen,omitempty"`
	ActiveKeys []int  `json:"active_keys,omitempty"`
}

type snapshotState struct {
	Config       MkaConfig         `json:"config"`
	Generation   int               `json:"generation"`
	MaxKeyNumber int               `json:"max_key_number"`
	Participants []MkaParticipant  `json:"participants"`
	Keys         []MkaKey          `json:"keys"`
	Channels     []channelSnapshot `json:"channels"`
	Stats        MkaStats          `json:"stats"`
}

// Snapshot exports participants, keys, channels, windows and counters.
func (a *MkaKeyArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	state := snapshotState{
		Config:       a.cfg,
		Generation:   a.generation,
		MaxKeyNumber: a.maxKeyNumber,
		Participants: make([]MkaParticipant, 0, len(a.participants)),
		Keys:         make([]MkaKey, 0, len(a.keys)),
		Channels:     make([]channelSnapshot, 0, len(a.channels)),
		Stats:        a.statsLocked(),
	}

	for _, participant := range a.participants {
		state.Participants = append(state.Participants, participant)
	}
	sort.Slice(state.Participants, func(i, j int) bool {
		if state.Participants[i].ID != state.Participants[j].ID {
			return state.Participants[i].ID < state.Participants[j].ID
		}
		return state.Participants[i].PortID < state.Participants[j].PortID
	})

	for _, key := range a.keys {
		state.Keys = append(state.Keys, key)
	}
	sort.Slice(state.Keys, func(i, j int) bool {
		return state.Keys[i].KeyNumber < state.Keys[j].KeyNumber
	})

	for _, channel := range a.channels {
		entry := channelSnapshot{
			ChannelID:  channel.channel.ChannelID,
			KeyNumber:  channel.channel.KeyNumber,
			Watermark:  channel.channel.Watermark,
			Window:     channel.channel.Window,
			Seen:       make([]int, 0, len(channel.seen)),
			ActiveKeys: make([]int, 0, len(channel.activeKeys)),
		}
		for number := range channel.seen {
			entry.Seen = append(entry.Seen, number)
		}
		sort.Ints(entry.Seen)
		for number := range channel.activeKeys {
			entry.ActiveKeys = append(entry.ActiveKeys, number)
		}
		sort.Ints(entry.ActiveKeys)
		state.Channels = append(state.Channels, entry)
	}
	sort.Slice(state.Channels, func(i, j int) bool {
		return state.Channels[i].ChannelID < state.Channels[j].ChannelID
	})

	payload, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(payload)
	data := make([]byte, snapshotHeader+len(payload))
	copy(data[0:8], snapshotMagic)
	binary.BigEndian.PutUint32(data[8:12], snapshotVersion)
	binary.BigEndian.PutUint32(data[12:16], uint32(len(payload)))
	copy(data[16:16+sha256.Size], sum[:])
	copy(data[snapshotHeader:], payload)
	return data, nil
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *MkaKeyArbiter) Restore(data []byte) error {
	payload, err := decodeSnapshot(data)
	if err != nil {
		return err
	}

	var state snapshotState
	if err := json.Unmarshal(payload, &state); err != nil {
		return ErrBadSnapshot
	}

	participants := make(map[participantKey]MkaParticipant, len(state.Participants))
	for _, participant := range state.Participants {
		if participant.ID == "" || participant.Priority < 0 || participant.PortID < 0 {
			return ErrBadSnapshot
		}
		key := participantKey{id: participant.ID, portID: participant.PortID}
		if _, exists := participants[key]; exists {
			return ErrBadSnapshot
		}
		participants[key] = participant
	}

	keys := make(map[int]MkaKey, len(state.Keys))
	maxKeyNumber := state.MaxKeyNumber
	if maxKeyNumber < 0 {
		return ErrBadSnapshot
	}
	for _, key := range state.Keys {
		if key.KeyNumber <= 0 || key.ServerID == "" {
			return ErrBadSnapshot
		}
		if _, exists := keys[key.KeyNumber]; exists {
			return ErrBadSnapshot
		}
		switch key.State {
		case keyStateDistributed, keyStateInstalled, keyStateDraining, keyStateRetired:
		default:
			return ErrBadSnapshot
		}
		keys[key.KeyNumber] = key
		if key.KeyNumber > maxKeyNumber {
			maxKeyNumber = key.KeyNumber
		}
	}

	channels := make(map[string]*channelState, len(state.Channels))
	for _, entry := range state.Channels {
		if entry.ChannelID == "" || entry.KeyNumber <= 0 || entry.Watermark < 0 || entry.Window < 1 {
			return ErrBadSnapshot
		}
		if _, exists := channels[entry.ChannelID]; exists {
			return ErrBadSnapshot
		}
		if _, exists := keys[entry.KeyNumber]; !exists {
			return ErrBadSnapshot
		}
		channel := &channelState{
			channel: MkaChannel{
				ChannelID: entry.ChannelID,
				KeyNumber: entry.KeyNumber,
				Watermark: entry.Watermark,
				Window:    entry.Window,
			},
			seen:       make(map[int]struct{}, len(entry.Seen)),
			activeKeys: make(map[int]struct{}, len(entry.ActiveKeys)),
		}
		for _, number := range entry.Seen {
			if number <= 0 {
				return ErrBadSnapshot
			}
			channel.seen[number] = struct{}{}
		}
		for _, number := range entry.ActiveKeys {
			if number <= 0 {
				return ErrBadSnapshot
			}
			if _, exists := keys[number]; !exists {
				return ErrBadSnapshot
			}
			channel.activeKeys[number] = struct{}{}
		}
		if _, exists := channel.activeKeys[entry.KeyNumber]; !exists {
			channel.activeKeys[entry.KeyNumber] = struct{}{}
		}
		channels[entry.ChannelID] = channel
	}

	if state.Generation < 0 || state.Stats.Received < 0 || state.Stats.Accepted < 0 ||
		state.Stats.Dropped < 0 || state.Stats.Rejected < 0 {
		return ErrBadSnapshot
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	a.cfg = state.Config
	a.participants = participants
	a.generation = state.Generation
	a.keys = keys
	a.maxKeyNumber = maxKeyNumber
	a.channels = channels
	a.received = state.Stats.Received
	a.accepted = state.Stats.Accepted
	a.dropped = state.Stats.Dropped
	a.rejected = state.Stats.Rejected
	a.recomputeElectionLockedNoGeneration()
	return nil
}

func decodeSnapshot(data []byte) ([]byte, error) {
	if len(data) < snapshotHeader {
		return nil, ErrBadSnapshot
	}
	if string(data[0:8]) != snapshotMagic {
		return nil, ErrBadSnapshot
	}
	if binary.BigEndian.Uint32(data[8:12]) != snapshotVersion {
		return nil, ErrBadSnapshot
	}
	length := binary.BigEndian.Uint32(data[12:16])
	if uint64(length) != uint64(len(data)-snapshotHeader) {
		return nil, ErrBadSnapshot
	}
	payload := data[snapshotHeader:]
	sum := sha256.Sum256(payload)
	if !bytes.Equal(data[16:16+sha256.Size], sum[:]) {
		return nil, ErrBadSnapshot
	}
	return payload, nil
}

func (a *MkaKeyArbiter) recomputeElectionLocked() {
	a.generation++
	a.recomputeElectionLockedNoGeneration()
}

func (a *MkaKeyArbiter) recomputeElectionLockedNoGeneration() {
	election := MkaElection{
		Generation:   a.generation,
		Participants: len(a.participants),
	}
	var best MkaParticipant
	hasBest := false
	for _, participant := range a.participants {
		if !participant.Active {
			continue
		}
		if !hasBest ||
			participant.Priority > best.Priority ||
			(participant.Priority == best.Priority && participant.ID < best.ID) ||
			(participant.Priority == best.Priority && participant.ID == best.ID && participant.PortID < best.PortID) {
			best = participant
			hasBest = true
		}
	}
	if hasBest {
		election.ServerID = best.ID
		election.PortID = best.PortID
		election.Priority = best.Priority
	}
	a.election = election
}

func (a *MkaKeyArbiter) replayWindowLocked() int {
	if a.cfg.MaxReplayWindow < 1 {
		return 1
	}
	return a.cfg.MaxReplayWindow
}

func (a *MkaKeyArbiter) keyUsableForChannelLocked(channel *channelState, key MkaKey, now int) bool {
	if _, active := channel.activeKeys[key.KeyNumber]; !active {
		return false
	}
	switch key.State {
	case keyStateInstalled:
		return true
	case keyStateDraining:
		return now <= key.DrainUntil
	default:
		return false
	}
}

func (a *MkaKeyArbiter) statsLocked() MkaStats {
	stats := MkaStats{
		Participants: len(a.participants),
		Elections:    a.generation,
		Keys:         len(a.keys),
		Received:     a.received,
		Accepted:     a.accepted,
		Dropped:      a.dropped,
		Rejected:     a.rejected,
	}
	for _, key := range a.keys {
		switch key.State {
		case keyStateInstalled:
			stats.Installed++
		case keyStateDraining:
			stats.Draining++
		case keyStateRetired:
			stats.Retired++
		}
	}
	return stats
}
