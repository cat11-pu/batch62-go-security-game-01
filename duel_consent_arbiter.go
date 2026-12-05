package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while opening, confirming, voiding and settling duel
// contracts.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrDuplicateInvite  = errors.New("invite number already used")
	ErrPlayerBusy       = errors.New("player already holds an active contract")
	ErrContractNotFound = errors.New("duel contract not found")
	ErrNotParticipant   = errors.New("player is not a participant")
	ErrInviteExpired    = errors.New("invite window elapsed")
	ErrAlreadyConfirmed = errors.New("player already confirmed with another request")
	ErrNotActive        = errors.New("duel contract is not active")
	ErrNotFighting      = errors.New("duel contract is not in battle")
	ErrFrameBackwards   = errors.New("frame moved backwards")
	ErrBadSnapshot      = errors.New("malformed duel snapshot")
)

// Contract states reported by DuelContract.State.
const (
	DuelPending   = "pending"
	DuelCountdown = "countdown"
	DuelFighting  = "fighting"
	DuelSettled   = "settled"
	DuelExpired   = "expired"
	DuelCanceled  = "canceled"
)

// DuelConfig carries the frame budgets used by the arbiter.
type DuelConfig struct {
	InviteWindowFrames int64
	CountdownFrames    int64
	GraceFrames        int64
	MaxActivePerPlayer int
}

// DuelContract is one duel agreement between two players.
type DuelContract struct {
	ContractID           string
	InviteNo             int64
	ChallengerID         string
	OpponentID           string
	State                string
	CreatedFrame         int64
	ConfirmFrame         int64
	StartFrame           int64
	EndFrame             int64
	ChallengerConfirmed  bool
	OpponentConfirmed    bool
	ChallengerRequestNo  int64
	OpponentRequestNo    int64
	CancelRequestNo      int64
	DisconnectedPlayerID string
	GraceUntilFrame      int64
	SettledFrame         int64
}

// DuelStats reports contracts by state.
type DuelStats struct {
	Pending      int
	Countdown    int
	Fighting     int
	Settled      int
	Expired      int
	Canceled     int
	Disconnected int
}

// DuelConsentArbiter owns duel invitations, confirmations, countdowns and
// settlements.
type DuelConsentArbiter struct {
	cfg DuelConfig
	mu  sync.Mutex
}

// NewDuelConsentArbiter builds an empty arbiter with the given frame budgets.
func NewDuelConsentArbiter(cfg DuelConfig) *DuelConsentArbiter {
	return &DuelConsentArbiter{cfg: cfg}
}

// Config returns the budgets the arbiter was built with.
func (a *DuelConsentArbiter) Config() DuelConfig {
	return a.cfg
}

// SetFrame moves the deterministic module clock to the given frame.
func (a *DuelConsentArbiter) SetFrame(frame int64) error {
	return errNotImplemented
}

// Invite opens one pending duel contract between two distinct players.
func (a *DuelConsentArbiter) Invite(inviteNo int64, challengerID, opponentID string) (DuelContract, error) {
	return DuelContract{}, errNotImplemented
}

// Confirm records one player confirmation for a pending contract.
func (a *DuelConsentArbiter) Confirm(contractID, playerID string, requestNo int64) (DuelContract, error) {
	return DuelContract{}, errNotImplemented
}

// Cancel voids a pending or counting-down contract.
func (a *DuelConsentArbiter) Cancel(contractID, playerID string, requestNo int64) (DuelContract, error) {
	return DuelContract{}, errNotImplemented
}

// Disconnect marks one fighter as offline and starts the grace window.
func (a *DuelConsentArbiter) Disconnect(contractID, playerID string) (DuelContract, error) {
	return DuelContract{}, errNotImplemented
}

// Reconnect clears the offline mark of one fighter.
func (a *DuelConsentArbiter) Reconnect(contractID, playerID string) (DuelContract, error) {
	return DuelContract{}, errNotImplemented
}

// AdvanceTo applies every transition due at the given frame.
func (a *DuelConsentArbiter) AdvanceTo(frame int64) ([]DuelContract, error) {
	return nil, errNotImplemented
}

// Settle closes a fighting contract.
func (a *DuelConsentArbiter) Settle(contractID string) (DuelContract, error) {
	return DuelContract{}, errNotImplemented
}

// Contract returns one contract by identifier.
func (a *DuelConsentArbiter) Contract(contractID string) (DuelContract, bool) {
	return DuelContract{}, false
}

// ActiveFor returns the active contract of one player.
func (a *DuelConsentArbiter) ActiveFor(playerID string) (DuelContract, bool) {
	return DuelContract{}, false
}

// Stats reports contract counts by state.
func (a *DuelConsentArbiter) Stats() DuelStats {
	return DuelStats{}
}

// Snapshot exports frame position, contracts and invite numbers.
func (a *DuelConsentArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *DuelConsentArbiter) Restore(data []byte) error {
	return errNotImplemented
}
