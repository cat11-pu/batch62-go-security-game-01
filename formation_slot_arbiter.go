package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering templates, joining members and changing
// formations.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrInvalidConfig   = errors.New("invalid formation config")
	ErrInvalidTemplate = errors.New("invalid formation template")
	ErrTemplateExists  = errors.New("formation template already exists")
	ErrTemplateUnknown = errors.New("formation template unknown")
	ErrMemberBudget    = errors.New("member budget exhausted")
	ErrMemberUnknown   = errors.New("member unknown")
	ErrSlotIndex       = errors.New("slot index out of range")
	ErrSlotOccupied    = errors.New("slot already occupied")
	ErrFormationFull   = errors.New("formation slots insufficient")
	ErrBadSnapshot     = errors.New("malformed formation snapshot")
)

// FormationConfig carries the member and slot bounds.
type FormationConfig struct {
	MaxMembers int
	MaxSlots   int
}

// SlotOffset is one relative slot position in a formation template.
type SlotOffset struct {
	DX float64
	DY float64
}

// FormationSlot is one resolved slot of the current formation.
type FormationSlot struct {
	Index    int
	MemberID string
	DX       float64
	DY       float64
	X        float64
	Y        float64
	Blocked  bool
}

// MemberPlacement is the current placement of one member.
type MemberPlacement struct {
	ID        string
	JoinSeq   int
	SlotIndex int
	Standby   bool
	Leader    bool
}

// FormationView is the resolved formation with anchor and standby members.
type FormationView struct {
	Template string
	Mode     string
	AnchorX  float64
	AnchorY  float64
	Slots    []FormationSlot
	Standby  []string
}

// FormationStats reports member, template and change counters.
type FormationStats struct {
	Members   int
	Seated    int
	Standby   int
	Templates int
	Changes   int
	Rejected  int
}

// FormationSlotArbiter owns formation templates, member join order and the
// slot mapping.
type FormationSlotArbiter struct {
	cfg FormationConfig
	mu  sync.Mutex
}

// NewFormationSlotArbiter builds an empty arbiter with the given limits.
func NewFormationSlotArbiter(cfg FormationConfig) *FormationSlotArbiter {
	return &FormationSlotArbiter{cfg: cfg}
}

// Config returns the limits the arbiter was built with.
func (a *FormationSlotArbiter) Config() FormationConfig {
	return a.cfg
}

// RegisterTemplate registers one ordered formation template.
func (a *FormationSlotArbiter) RegisterTemplate(name string, offsets []SlotOffset) error {
	return errNotImplemented
}

// Template returns the offsets of one registered template.
func (a *FormationSlotArbiter) Template(name string) ([]SlotOffset, bool) {
	return nil, false
}

// SetLeader marks one joined member as the formation leader.
func (a *FormationSlotArbiter) SetLeader(memberID string) error {
	return errNotImplemented
}

// Join adds one member and seats it when the formation is formed.
func (a *FormationSlotArbiter) Join(memberID string) (MemberPlacement, error) {
	return MemberPlacement{}, errNotImplemented
}

// Leave removes one member and promotes a standby member when possible.
func (a *FormationSlotArbiter) Leave(memberID string) error {
	return errNotImplemented
}

// BlockSlot toggles the blocked flag of one template slot.
func (a *FormationSlotArbiter) BlockSlot(templateName string, index int, blocked bool) error {
	return errNotImplemented
}

// ChangeFormation atomically rearranges all members into another template.
func (a *FormationSlotArbiter) ChangeFormation(templateName string, anchorX, anchorY float64) (FormationView, error) {
	return FormationView{}, errNotImplemented
}

// Formation returns the current resolved formation.
func (a *FormationSlotArbiter) Formation() FormationView {
	return FormationView{}
}

// Member returns the placement of one member.
func (a *FormationSlotArbiter) Member(memberID string) (MemberPlacement, bool) {
	return MemberPlacement{}, false
}

// Stats reports the accumulated counters.
func (a *FormationSlotArbiter) Stats() FormationStats {
	return FormationStats{}
}

// Export serialises templates, blocked slots, members, leader and anchor.
func (a *FormationSlotArbiter) Export() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from an exported snapshot.
func (a *FormationSlotArbiter) Restore(data []byte) error {
	return errNotImplemented
}
