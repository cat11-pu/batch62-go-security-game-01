package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering restrictions, identities and file slots
// and while adjudicating submissions.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrRestrictionWiden  = errors.New("restriction set would widen")
	ErrOpcodeDenied      = errors.New("opcode not permitted")
	ErrFlagDenied        = errors.New("operation flag not permitted")
	ErrIdentityBudget    = errors.New("identity budget exhausted")
	ErrIdentityUnknown   = errors.New("identity unknown")
	ErrIdentityRevoked   = errors.New("identity revoked")
	ErrFileBudget        = errors.New("file slot budget exhausted")
	ErrSlotExists        = errors.New("file slot already registered")
	ErrFileOwnership     = errors.New("file slot belongs to another identity")
	ErrBadFileDescriptor = errors.New("file slot not registered")
	ErrPendingBudget     = errors.New("pending submission budget exhausted")
	ErrSealed            = errors.New("submission ring sealed")
	ErrAlreadySealed     = errors.New("submission ring already sealed")
	ErrBadSnapshot       = errors.New("malformed submission ring snapshot")
)

// UringConfig carries the bounds on registered slots, identities and pending
// submissions. Non-positive values mean no bound.
type UringConfig struct {
	MaxRegisteredFiles int
	MaxIdentities      int
	MaxPending         int
}

// RestrictionSet is the opcode and flag whitelist currently in force.
type RestrictionSet struct {
	Registered bool
	Opcodes    []string
	Flags      []string
}

// FileSlot is one registered file slot and the identity it belongs to.
type FileSlot struct {
	Slot         int
	Label        string
	CredentialID string
}

// OpRequest is one submission presented to the ring.
type OpRequest struct {
	Opcode       string
	Flags        []string
	FileSlot     int
	CredentialID string
}

// Submission is an accepted request with its assigned sequence number.
type Submission struct {
	Sequence     uint64
	Opcode       string
	Flags        []string
	FileSlot     int
	CredentialID string
}

// Completion is a completion event produced when a pending request is taken.
type Completion struct {
	Sequence uint64
	Opcode   string
	FileSlot int
}

// UringStats reports rings, slot, identity and submission counters.
type UringStats struct {
	RegisteredFiles   int
	Identities        int
	RevokedIdentities int
	Pending           int
	Accepted          uint64
	Rejected          uint64
	Completed         uint64
	Sealed            bool
}

// UringOpcodeGuard owns the restriction set, registered files, identities and
// the pending submission sequence of one submission ring.
type UringOpcodeGuard struct {
	cfg UringConfig
	mu  sync.Mutex
}

// NewUringOpcodeGuard builds an empty guard with the given bounds.
func NewUringOpcodeGuard(cfg UringConfig) *UringOpcodeGuard {
	return &UringOpcodeGuard{cfg: cfg}
}

// Config returns the bounds the guard was built with.
func (g *UringOpcodeGuard) Config() UringConfig {
	return g.cfg
}

// RegisterRestrictions installs or narrows the allowed opcode and flag sets.
func (g *UringOpcodeGuard) RegisterRestrictions(opcodes, flags []string) (RestrictionSet, error) {
	return RestrictionSet{}, errNotImplemented
}

// Restrictions returns the restriction set currently in force.
func (g *UringOpcodeGuard) Restrictions() RestrictionSet {
	return RestrictionSet{}
}

// RegisterIdentity registers one caller credential.
func (g *UringOpcodeGuard) RegisterIdentity(credentialID string) error {
	return errNotImplemented
}

// RevokeIdentity revokes one caller credential and re-adjudicates its pending
// submissions.
func (g *UringOpcodeGuard) RevokeIdentity(credentialID string) error {
	return errNotImplemented
}

// RegisterFile binds one file slot to one registered identity.
func (g *UringOpcodeGuard) RegisterFile(slot int, label, credentialID string) error {
	return errNotImplemented
}

// LookupFile returns one registered file slot.
func (g *UringOpcodeGuard) LookupFile(slot int) (FileSlot, bool) {
	return FileSlot{}, false
}

// Submit adjudicates one operation submission.
func (g *UringOpcodeGuard) Submit(req OpRequest) (Submission, error) {
	return Submission{}, errNotImplemented
}

// CompleteNext takes the oldest pending submission and reports its completion.
func (g *UringOpcodeGuard) CompleteNext() (Completion, bool) {
	return Completion{}, false
}

// Seal puts the ring into its terminal state.
func (g *UringOpcodeGuard) Seal() error {
	return errNotImplemented
}

// Sealed reports whether the ring is sealed.
func (g *UringOpcodeGuard) Sealed() bool {
	return false
}

// Stats reports slot, identity, submission and completion counters.
func (g *UringOpcodeGuard) Stats() UringStats {
	return UringStats{}
}

// Snapshot exports restrictions, identities, file slots, pending submissions
// and counters.
func (g *UringOpcodeGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot.
func (g *UringOpcodeGuard) Restore(data []byte) error {
	return errNotImplemented
}
