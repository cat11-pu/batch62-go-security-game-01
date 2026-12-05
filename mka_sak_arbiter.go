package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// MkaSakArbiter owns participant credentials, the key server election and the
// per-round distribution of security association keys.
type MkaSakArbiter struct {
	cfg MkaConfig
	mu  sync.Mutex
}

// NewMkaSakArbiter builds an empty arbiter with the given participant bound.
func NewMkaSakArbiter(cfg MkaConfig) *MkaSakArbiter {
	return &MkaSakArbiter{cfg: cfg}
}

// Config returns the participant bound the arbiter was built with.
func (a *MkaSakArbiter) Config() MkaConfig {
	return a.cfg
}

// Join enrolls one participant.
func (a *MkaSakArbiter) Join(peer PeerCredential) error {
	return errNotImplemented
}

// Authenticate proves the participant credential.
func (a *MkaSakArbiter) Authenticate(peerID, credential string) error {
	return errNotImplemented
}

// Leave removes one participant.
func (a *MkaSakArbiter) Leave(peerID string) error {
	return errNotImplemented
}

// Elect chooses the key server for the next round.
func (a *MkaSakArbiter) Elect() (ElectionResult, error) {
	return ElectionResult{}, errNotImplemented
}

// KeyServer returns the currently elected key server.
func (a *MkaSakArbiter) KeyServer() (string, bool) {
	return "", false
}

// DistributeSAK hands one security association key to the recipients.
func (a *MkaSakArbiter) DistributeSAK(distributorID string, recipients []string) ([]SAKGrant, error) {
	return nil, errNotImplemented
}

// ReceiveSAK installs a grant on one recipient.
func (a *MkaSakArbiter) ReceiveSAK(peerID string, grant SAKGrant) error {
	return errNotImplemented
}

// PeerStatus returns one participant's state.
func (a *MkaSakArbiter) PeerStatus(peerID string) (PeerState, bool) {
	return PeerState{}, false
}

// Stats reports participants, rounds, grants and channels.
func (a *MkaSakArbiter) Stats() MkaStats {
	return MkaStats{}
}

// Snapshot exports participants, the election, grants and channel state.
func (a *MkaSakArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *MkaSakArbiter) Restore(data []byte) error {
	return errNotImplemented
}
