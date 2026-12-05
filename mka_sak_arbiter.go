package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Errors reported while enrolling participants and while electing the key
// server and distributing security association keys.
var (
	ErrInvalidPeer           = errors.New("invalid peer credential")
	ErrPeerExists            = errors.New("peer already joined")
	ErrPeerBudget            = errors.New("peer budget exhausted")
	ErrPeerUnknown           = errors.New("peer unknown")
	ErrBadCredential         = errors.New("credential mismatch")
	ErrNoCandidate           = errors.New("no key server candidate")
	ErrNotKeyServer          = errors.New("not the elected key server")
	ErrNoElection            = errors.New("no election result")
	ErrInvalidRecipient      = errors.New("invalid recipient list")
	ErrPeerUnauthenticated   = errors.New("peer not authenticated")
	ErrSAKAlreadyDistributed = errors.New("security association key already distributed")
	ErrNotRecipient          = errors.New("grant not addressed to peer")
	ErrSAKRollback           = errors.New("security association key rollback")
	ErrSAKConflict           = errors.New("security association key conflict")
	ErrBadSnapshot           = errors.New("malformed mka snapshot")
)

// MkaConfig carries the participant bound. A non-positive value means no
// bound.
type MkaConfig struct {
	MaxPeers int
}

// PeerCredential describes one participant offered to the key agreement
// instance. Lower Priority values are preferred.
type PeerCredential struct {
	PeerID     string
	Priority   int
	CanServe   bool
	Credential string
}

// ElectionResult records the elected key server and the round it serves.
type ElectionResult struct {
	KeyServerID string
	Round       int
	Candidates  int
}

// SAKGrant is one security association key handed to a recipient.
type SAKGrant struct {
	KeyNumber     int
	SAKID         string
	DistributorID string
	Recipients    []string
}

// PeerState reports one participant's authentication and channel state.
type PeerState struct {
	PeerID        string
	Authenticated bool
	KeyServer     bool
	InstalledKey  int
	ChannelReady  bool
}

// MkaStats reports the current arbitration occupancy.
type MkaStats struct {
	Peers             int
	Authenticated     int
	Round             int
	KeyServer         string
	DistributedGrants int
	ActiveChannels    int
	RejectedRollbacks int
}

// peerRecord is the internal per-participant state.
type peerRecord struct {
	credential    PeerCredential
	authenticated bool
	installedKey  int
	installedSAK  string
	channelReady  bool
}

// MkaSakArbiter owns participant credentials, the key server election and the
// per-round distribution of security association keys.
type MkaSakArbiter struct {
	cfg MkaConfig
	mu  sync.Mutex

	peers                map[string]*peerRecord
	keyServer            string
	hasElection          bool
	round                int
	lastDistributedRound int
	distributedGrants    int
	rejectedRollbacks    int
}

// NewMkaSakArbiter builds an empty arbiter with the given participant bound.
func NewMkaSakArbiter(cfg MkaConfig) *MkaSakArbiter {
	return &MkaSakArbiter{cfg: cfg, peers: make(map[string]*peerRecord)}
}

// Config returns the participant bound the arbiter was built with.
func (a *MkaSakArbiter) Config() MkaConfig {
	return a.cfg
}

// Join enrolls one participant.
func (a *MkaSakArbiter) Join(peer PeerCredential) error {
	if strings.TrimSpace(peer.PeerID) == "" || strings.TrimSpace(peer.Credential) == "" {
		return ErrInvalidPeer
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.peers[peer.PeerID]; ok {
		return ErrPeerExists
	}
	if a.cfg.MaxPeers > 0 && len(a.peers) >= a.cfg.MaxPeers {
		return ErrPeerBudget
	}
	a.peers[peer.PeerID] = &peerRecord{credential: peer}
	return nil
}

// Authenticate proves the participant credential.
func (a *MkaSakArbiter) Authenticate(peerID, credential string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	rec, ok := a.peers[peerID]
	if !ok {
		return ErrPeerUnknown
	}
	if rec.credential.Credential != credential {
		return ErrBadCredential
	}
	rec.authenticated = true
	return nil
}

// Leave removes one participant.
func (a *MkaSakArbiter) Leave(peerID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.peers[peerID]; !ok {
		return ErrPeerUnknown
	}
	delete(a.peers, peerID)
	if a.hasElection && a.keyServer == peerID {
		a.hasElection = false
		a.keyServer = ""
		for _, rec := range a.peers {
			rec.installedKey = 0
			rec.installedSAK = ""
			rec.channelReady = false
		}
	}
	return nil
}

// Elect chooses the key server for the next round.
func (a *MkaSakArbiter) Elect() (ElectionResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var candidates []PeerCredential
	for _, rec := range a.peers {
		if rec.authenticated && rec.credential.CanServe {
			candidates = append(candidates, rec.credential)
		}
	}
	if len(candidates) == 0 {
		return ElectionResult{}, ErrNoCandidate
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].Priority != candidates[j].Priority {
			return candidates[i].Priority < candidates[j].Priority
		}
		return candidates[i].PeerID < candidates[j].PeerID
	})
	a.round++
	a.keyServer = candidates[0].PeerID
	a.hasElection = true
	for _, rec := range a.peers {
		rec.channelReady = false
	}
	return ElectionResult{
		KeyServerID: a.keyServer,
		Round:       a.round,
		Candidates:  len(candidates),
	}, nil
}

// KeyServer returns the currently elected key server.
func (a *MkaSakArbiter) KeyServer() (string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.keyServer, a.hasElection
}

// DistributeSAK hands one security association key to the recipients.
func (a *MkaSakArbiter) DistributeSAK(distributorID string, recipients []string) ([]SAKGrant, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.hasElection {
		return nil, ErrNoElection
	}
	if distributorID != a.keyServer {
		return nil, ErrNotKeyServer
	}
	if len(recipients) == 0 {
		return nil, ErrInvalidRecipient
	}
	seen := make(map[string]struct{}, len(recipients))
	for _, id := range recipients {
		if _, dup := seen[id]; dup {
			return nil, ErrInvalidRecipient
		}
		seen[id] = struct{}{}
	}
	for _, id := range recipients {
		rec, ok := a.peers[id]
		if !ok {
			return nil, ErrPeerUnknown
		}
		if !rec.authenticated {
			return nil, ErrPeerUnauthenticated
		}
	}
	if a.lastDistributedRound == a.round {
		return nil, ErrSAKAlreadyDistributed
	}
	sorted := make([]string, len(recipients))
	copy(sorted, recipients)
	sort.Strings(sorted)
	sakID := fmt.Sprintf("sak-%s-%08x", distributorID, a.round)
	grants := make([]SAKGrant, len(sorted))
	for i, id := range sorted {
		grants[i] = SAKGrant{
			KeyNumber:     a.round,
			SAKID:         sakID,
			DistributorID: distributorID,
			Recipients:    sorted,
		}
		_ = id
	}
	a.lastDistributedRound = a.round
	a.distributedGrants += len(grants)
	return grants, nil
}

// ReceiveSAK installs a grant on one recipient.
func (a *MkaSakArbiter) ReceiveSAK(peerID string, grant SAKGrant) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	rec, ok := a.peers[peerID]
	if !ok {
		return ErrPeerUnknown
	}
	addressed := false
	for _, id := range grant.Recipients {
		if id == peerID {
			addressed = true
			break
		}
	}
	if !addressed {
		return ErrNotRecipient
	}
	if grant.KeyNumber < rec.installedKey {
		a.rejectedRollbacks++
		return ErrSAKRollback
	}
	if grant.KeyNumber == rec.installedKey && rec.installedKey > 0 {
		if grant.SAKID != rec.installedSAK {
			return ErrSAKConflict
		}
		return nil
	}
	rec.installedKey = grant.KeyNumber
	rec.installedSAK = grant.SAKID
	rec.channelReady = true
	return nil
}

// PeerStatus returns one participant's state.
func (a *MkaSakArbiter) PeerStatus(peerID string) (PeerState, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	rec, ok := a.peers[peerID]
	if !ok {
		return PeerState{}, false
	}
	return PeerState{
		PeerID:        peerID,
		Authenticated: rec.authenticated,
		KeyServer:     a.hasElection && a.keyServer == peerID,
		InstalledKey:  rec.installedKey,
		ChannelReady:  rec.channelReady,
	}, true
}

// Stats reports participants, rounds, grants and channels.
func (a *MkaSakArbiter) Stats() MkaStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	stats := MkaStats{
		Peers:             len(a.peers),
		Round:             a.round,
		DistributedGrants: a.distributedGrants,
		RejectedRollbacks: a.rejectedRollbacks,
	}
	if a.hasElection {
		stats.KeyServer = a.keyServer
	}
	for _, rec := range a.peers {
		if rec.authenticated {
			stats.Authenticated++
		}
		if rec.channelReady {
			stats.ActiveChannels++
		}
	}
	return stats
}

// snapshotPeer is the serialized form of one participant.
type snapshotPeer struct {
	PeerID        string `json:"peer_id"`
	Priority      int    `json:"priority"`
	CanServe      bool   `json:"can_serve"`
	Credential    string `json:"credential"`
	Authenticated bool   `json:"authenticated"`
	InstalledKey  int    `json:"installed_key"`
	InstalledSAK  string `json:"installed_sak"`
	ChannelReady  bool   `json:"channel_ready"`
}

// snapshotState is the serialized form of the whole arbiter.
type snapshotState struct {
	Version              int            `json:"version"`
	MaxPeers             int            `json:"max_peers"`
	KeyServer            string         `json:"key_server"`
	HasElection          bool           `json:"has_election"`
	Round                int            `json:"round"`
	LastDistributedRound int            `json:"last_distributed_round"`
	DistributedGrants    int            `json:"distributed_grants"`
	RejectedRollbacks    int            `json:"rejected_rollbacks"`
	Peers                []snapshotPeer `json:"peers"`
}

const snapshotVersion = 1

// Snapshot exports participants, the election, grants and channel state.
func (a *MkaSakArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	state := snapshotState{
		Version:              snapshotVersion,
		MaxPeers:             a.cfg.MaxPeers,
		KeyServer:            a.keyServer,
		HasElection:          a.hasElection,
		Round:                a.round,
		LastDistributedRound: a.lastDistributedRound,
		DistributedGrants:    a.distributedGrants,
		RejectedRollbacks:    a.rejectedRollbacks,
	}
	ids := make([]string, 0, len(a.peers))
	for id := range a.peers {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		rec := a.peers[id]
		state.Peers = append(state.Peers, snapshotPeer{
			PeerID:        id,
			Priority:      rec.credential.Priority,
			CanServe:      rec.credential.CanServe,
			Credential:    rec.credential.Credential,
			Authenticated: rec.authenticated,
			InstalledKey:  rec.installedKey,
			InstalledSAK:  rec.installedSAK,
			ChannelReady:  rec.channelReady,
		})
	}
	return json.Marshal(state)
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *MkaSakArbiter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var state snapshotState
	if err := json.Unmarshal(data, &state); err != nil {
		return ErrBadSnapshot
	}
	if state.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	peers := make(map[string]*peerRecord, len(state.Peers))
	for _, sp := range state.Peers {
		if sp.PeerID == "" {
			return ErrBadSnapshot
		}
		if _, dup := peers[sp.PeerID]; dup {
			return ErrBadSnapshot
		}
		peers[sp.PeerID] = &peerRecord{
			credential: PeerCredential{
				PeerID:     sp.PeerID,
				Priority:   sp.Priority,
				CanServe:   sp.CanServe,
				Credential: sp.Credential,
			},
			authenticated: sp.Authenticated,
			installedKey:  sp.InstalledKey,
			installedSAK:  sp.InstalledSAK,
			channelReady:  sp.ChannelReady,
		}
	}
	if state.HasElection {
		if _, ok := peers[state.KeyServer]; !ok {
			return ErrBadSnapshot
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg.MaxPeers = state.MaxPeers
	a.peers = peers
	a.keyServer = state.KeyServer
	a.hasElection = state.HasElection
	a.round = state.Round
	a.lastDistributedRound = state.LastDistributedRound
	a.distributedGrants = state.DistributedGrants
	a.rejectedRollbacks = state.RejectedRollbacks
	return nil
}
