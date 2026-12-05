package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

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

const duelSnapshotMagic = "gsb/batch62-go-game-dev-12/duel-consent-arbiter/v1"

// duelSnapshot is the versioned, self-describing snapshot payload. Contract
// and request slices are ordered so identical state encodes deterministically.
type duelSnapshot struct {
	Magic     string         `json:"magic"`
	Version   int            `json:"version"`
	Frame     int64          `json:"frame"`
	Seq       int64          `json:"seq"`
	Config    DuelConfig     `json:"config"`
	Order     []string       `json:"order"`
	Contracts []DuelContract `json:"contracts"`
	InviteNos []int64        `json:"invite_nos"`
}

// DuelConsentArbiter owns duel invitations, confirmations, countdowns and
// settlements. Every state transition happens under one mutex; the slot
// occupancy is derived from contract states so a terminal contract can never
// keep a player's quota occupied.
type DuelConsentArbiter struct {
	cfg DuelConfig
	mu  sync.Mutex

	frame     int64
	seq       int64
	contracts map[string]*DuelContract
	order     []string
	inviteNos map[int64]struct{}
}

// NewDuelConsentArbiter builds an empty arbiter with the given frame budgets.
func NewDuelConsentArbiter(cfg DuelConfig) *DuelConsentArbiter {
	return &DuelConsentArbiter{
		cfg:       cfg,
		contracts: make(map[string]*DuelContract),
		inviteNos: make(map[int64]struct{}),
	}
}

// Config returns the budgets the arbiter was built with.
func (a *DuelConsentArbiter) Config() DuelConfig {
	return a.cfg
}

// SetFrame moves the deterministic module clock to the given frame.
func (a *DuelConsentArbiter) SetFrame(frame int64) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.frame = frame
	return nil
}

// Invite opens one pending duel contract between two distinct players.
func (a *DuelConsentArbiter) Invite(inviteNo int64, challengerID, opponentID string) (DuelContract, error) {
	if inviteNo <= 0 {
		return DuelContract{}, ErrInvalidRequest
	}
	if strings.TrimSpace(challengerID) == "" || strings.TrimSpace(opponentID) == "" || challengerID == opponentID {
		return DuelContract{}, ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if _, used := a.inviteNos[inviteNo]; used {
		return DuelContract{}, ErrDuplicateInvite
	}

	pairPending := make([]*DuelContract, 0, 2)
	for _, id := range a.order {
		contract := a.contracts[id]
		if contract.State == DuelPending && samePair(contract, challengerID, opponentID) {
			pairPending = append(pairPending, contract)
		}
	}

	// A reciprocal invitation for the same pair is resolved by invite number
	// below; every other new contract must fit the per-player active quota.
	if len(pairPending) == 0 {
		limit := a.maxActivePerPlayer()
		if a.activeCount(challengerID) >= limit || a.activeCount(opponentID) >= limit {
			return DuelContract{}, ErrPlayerBusy
		}
	}

	a.seq++
	contract := &DuelContract{
		ContractID:   fmt.Sprintf("duel-%d", a.seq),
		InviteNo:     inviteNo,
		ChallengerID: challengerID,
		OpponentID:   opponentID,
		State:        DuelPending,
		CreatedFrame: a.frame,
	}
	a.inviteNos[inviteNo] = struct{}{}
	a.contracts[contract.ContractID] = contract
	a.order = append(a.order, contract.ContractID)

	if len(pairPending) > 0 {
		// Mutual invitations: the contract carrying the smallest invite
		// number is the one that stands; all competing pending contracts
		// for the same pair are auto-invalidated and release both slots.
		winner := contract
		for _, existing := range pairPending {
			if existing.InviteNo < winner.InviteNo {
				winner = existing
			}
		}
		competitors := append(make([]*DuelContract, 0, len(pairPending)+1), contract)
		competitors = append(competitors, pairPending...)
		for _, loser := range competitors {
			if loser == winner {
				continue
			}
			loser.State = DuelExpired
		}
	}

	return *contract, nil
}

// Confirm records one player confirmation for a pending contract. The second
// confirmation switches the contract into the countdown in the same critical
// section, so the two writes take effect atomically.
func (a *DuelConsentArbiter) Confirm(contractID, playerID string, requestNo int64) (DuelContract, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	contract, ok := a.contracts[contractID]
	if !ok {
		return DuelContract{}, ErrContractNotFound
	}
	if !isParticipant(contract, playerID) {
		return DuelContract{}, ErrNotParticipant
	}

	// Idempotent replay of this player's already recorded confirmation.
	if contract.ChallengerID == playerID && contract.ChallengerConfirmed &&
		contract.ChallengerRequestNo == requestNo {
		return *contract, nil
	}
	if contract.OpponentID == playerID && contract.OpponentConfirmed &&
		contract.OpponentRequestNo == requestNo {
		return *contract, nil
	}

	if contract.State != DuelPending {
		return DuelContract{}, ErrNotActive
	}

	// The invite window is measured from the creation frame; reaching the
	// deadline frame closes the window exactly like the countdown end frame.
	if a.frame >= contract.CreatedFrame+a.cfg.InviteWindowFrames {
		contract.State = DuelExpired
		return *contract, ErrInviteExpired
	}

	if contract.ChallengerID == playerID {
		if contract.ChallengerConfirmed {
			return *contract, ErrAlreadyConfirmed
		}
		contract.ChallengerConfirmed = true
		contract.ChallengerRequestNo = requestNo
	} else {
		if contract.OpponentConfirmed {
			return *contract, ErrAlreadyConfirmed
		}
		contract.OpponentConfirmed = true
		contract.OpponentRequestNo = requestNo
	}

	if contract.ChallengerConfirmed && contract.OpponentConfirmed {
		contract.State = DuelCountdown
		contract.ConfirmFrame = a.frame
		contract.StartFrame = a.frame
		contract.EndFrame = a.frame + a.cfg.CountdownFrames
	}

	return *contract, nil
}

// Cancel voids a pending or counting-down contract. A repeated cancel carrying
// the same request number is idempotent; a new request after voiding fails.
func (a *DuelConsentArbiter) Cancel(contractID, playerID string, requestNo int64) (DuelContract, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	contract, ok := a.contracts[contractID]
	if !ok {
		return DuelContract{}, ErrContractNotFound
	}
	if !isParticipant(contract, playerID) {
		return DuelContract{}, ErrNotParticipant
	}

	if contract.State == DuelCanceled {
		if contract.CancelRequestNo == requestNo {
			return *contract, nil
		}
		return DuelContract{}, ErrNotActive
	}

	if contract.State != DuelPending && contract.State != DuelCountdown {
		return DuelContract{}, ErrNotActive
	}

	// Cancel is accepted even on the final countdown frame. The countdown to
	// battle transition is owned exclusively by AdvanceTo and never runs
	// inside Cancel, so a cancellation can never be overtaken by the tick.
	contract.State = DuelCanceled
	contract.CancelRequestNo = requestNo
	return *contract, nil
}

// Disconnect marks one fighting player as offline and opens the grace window.
// Repeated calls keep the original grace deadline.
func (a *DuelConsentArbiter) Disconnect(contractID, playerID string) (DuelContract, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	contract, ok := a.contracts[contractID]
	if !ok {
		return DuelContract{}, ErrContractNotFound
	}
	if !isParticipant(contract, playerID) {
		return DuelContract{}, ErrNotParticipant
	}
	if contract.State != DuelFighting {
		return DuelContract{}, ErrNotFighting
	}

	if contract.DisconnectedPlayerID == "" {
		contract.DisconnectedPlayerID = playerID
		contract.GraceUntilFrame = a.frame + a.cfg.GraceFrames
	}
	return *contract, nil
}

// Reconnect clears the offline mark of the disconnected fighter.
func (a *DuelConsentArbiter) Reconnect(contractID, playerID string) (DuelContract, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	contract, ok := a.contracts[contractID]
	if !ok {
		return DuelContract{}, ErrContractNotFound
	}
	if !isParticipant(contract, playerID) {
		return DuelContract{}, ErrNotParticipant
	}
	if contract.State != DuelFighting {
		return DuelContract{}, ErrNotActive
	}

	if contract.DisconnectedPlayerID == playerID {
		contract.DisconnectedPlayerID = ""
		contract.GraceUntilFrame = 0
	}
	return *contract, nil
}

// AdvanceTo applies every transition due at the given frame. Frames only move
// forward; transitions are a pure function of the stored frames and state,
// applied in fixed creation order, so the same frame always yields the same
// migration result.
func (a *DuelConsentArbiter) AdvanceTo(frame int64) ([]DuelContract, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if frame < a.frame {
		return nil, ErrFrameBackwards
	}
	a.frame = frame

	transitioned := make([]DuelContract, 0)
	for _, id := range a.order {
		contract := a.contracts[id]
		if a.applyDueTransitions(contract, frame) {
			transitioned = append(transitioned, *contract)
		}
	}
	return transitioned, nil
}

// Settle closes a fighting contract and releases both player slots.
func (a *DuelConsentArbiter) Settle(contractID string) (DuelContract, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	contract, ok := a.contracts[contractID]
	if !ok {
		return DuelContract{}, ErrContractNotFound
	}
	if contract.State != DuelFighting {
		return DuelContract{}, ErrNotFighting
	}

	contract.State = DuelSettled
	contract.SettledFrame = a.frame
	return *contract, nil
}

// Contract returns one contract by identifier.
func (a *DuelConsentArbiter) Contract(contractID string) (DuelContract, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	contract, ok := a.contracts[contractID]
	if !ok {
		return DuelContract{}, false
	}
	return *contract, true
}

// ActiveFor returns the active contract of one player. With the default
// quota of one this is the unique contract occupying the player's slot.
func (a *DuelConsentArbiter) ActiveFor(playerID string) (DuelContract, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if strings.TrimSpace(playerID) == "" {
		return DuelContract{}, false
	}
	for _, id := range a.order {
		contract := a.contracts[id]
		if occupiesSlot(contract) && isParticipant(contract, playerID) {
			return *contract, true
		}
	}
	return DuelContract{}, false
}

// Stats reports contract counts by state.
func (a *DuelConsentArbiter) Stats() DuelStats {
	a.mu.Lock()
	defer a.mu.Unlock()

	var stats DuelStats
	for _, id := range a.order {
		contract := a.contracts[id]
		switch contract.State {
		case DuelPending:
			stats.Pending++
		case DuelCountdown:
			stats.Countdown++
		case DuelFighting:
			stats.Fighting++
			if contract.DisconnectedPlayerID != "" {
				stats.Disconnected++
			}
		case DuelSettled:
			stats.Settled++
		case DuelExpired:
			stats.Expired++
		case DuelCanceled:
			stats.Canceled++
		}
	}
	return stats
}

// Snapshot exports the clock, configuration, every contract, the used invite
// numbers and all per-player/cancel request numbers.
func (a *DuelConsentArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	inviteNos := make([]int64, 0, len(a.inviteNos))
	for inviteNo := range a.inviteNos {
		inviteNos = append(inviteNos, inviteNo)
	}
	sort.Slice(inviteNos, func(i, j int) bool { return inviteNos[i] < inviteNos[j] })

	contracts := make([]DuelContract, 0, len(a.order))
	for _, id := range a.order {
		contracts = append(contracts, *a.contracts[id])
	}

	payload := duelSnapshot{
		Magic:     duelSnapshotMagic,
		Version:   1,
		Frame:     a.frame,
		Seq:       a.seq,
		Config:    a.cfg,
		Order:     append([]string(nil), a.order...),
		Contracts: contracts,
		InviteNos: inviteNos,
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole arbiter state from a snapshot. The payload is
// fully decoded and validated before the live state is touched, so a bad
// snapshot leaves the arbiter unchanged. Deadline frames inside contracts are
// restored verbatim and never recomputed.
func (a *DuelConsentArbiter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var payload duelSnapshot
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Magic != duelSnapshotMagic || payload.Version != 1 {
		return ErrBadSnapshot
	}

	contracts := make(map[string]*DuelContract, len(payload.Contracts))
	order := make([]string, 0, len(payload.Contracts))
	for i := range payload.Contracts {
		contract := payload.Contracts[i]
		if contract.ContractID == "" {
			return ErrBadSnapshot
		}
		if _, exists := contracts[contract.ContractID]; exists {
			return ErrBadSnapshot
		}
		copyContract := contract
		contracts[contract.ContractID] = &copyContract
		order = append(order, contract.ContractID)
	}

	inviteNos := make(map[int64]struct{}, len(payload.InviteNos))
	for _, inviteNo := range payload.InviteNos {
		inviteNos[inviteNo] = struct{}{}
	}

	if len(payload.Order) == len(order) {
		seen := make(map[string]struct{}, len(payload.Order))
		consistent := true
		for _, id := range payload.Order {
			if _, exists := contracts[id]; !exists {
				consistent = false
				break
			}
			if _, dup := seen[id]; dup {
				consistent = false
				break
			}
			seen[id] = struct{}{}
		}
		if consistent {
			order = append([]string(nil), payload.Order...)
		}
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg = payload.Config
	a.frame = payload.Frame
	a.seq = payload.Seq
	a.contracts = contracts
	a.order = order
	a.inviteNos = inviteNos
	return nil
}

// applyDueTransitions advances one contract through all frame-determined
// migrations due at frame. It returns whether the contract changed state.
func (a *DuelConsentArbiter) applyDueTransitions(contract *DuelContract, frame int64) bool {
	changed := false
	for {
		switch contract.State {
		case DuelPending:
			if frame < contract.CreatedFrame+a.cfg.InviteWindowFrames {
				return changed
			}
			contract.State = DuelExpired
			changed = true
		case DuelCountdown:
			if frame < contract.EndFrame {
				return changed
			}
			contract.State = DuelFighting
			changed = true
		case DuelFighting:
			if contract.DisconnectedPlayerID == "" || frame < contract.GraceUntilFrame {
				return changed
			}
			contract.State = DuelCanceled
			changed = true
		default:
			return changed
		}
	}
}

func occupiesSlot(contract *DuelContract) bool {
	switch contract.State {
	case DuelPending, DuelCountdown, DuelFighting:
		return true
	default:
		return false
	}
}

func isParticipant(contract *DuelContract, playerID string) bool {
	return contract.ChallengerID == playerID || contract.OpponentID == playerID
}

func samePair(contract *DuelContract, challengerID, opponentID string) bool {
	return (contract.ChallengerID == challengerID && contract.OpponentID == opponentID) ||
		(contract.ChallengerID == opponentID && contract.OpponentID == challengerID)
}

func (a *DuelConsentArbiter) maxActivePerPlayer() int {
	if a.cfg.MaxActivePerPlayer > 0 {
		return a.cfg.MaxActivePerPlayer
	}
	return 1
}

func (a *DuelConsentArbiter) activeCount(playerID string) int {
	count := 0
	for _, id := range a.order {
		contract := a.contracts[id]
		if occupiesSlot(contract) && isParticipant(contract, playerID) {
			count++
		}
	}
	return count
}
