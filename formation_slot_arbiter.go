package task

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
	"sync"
)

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

const (
	formationModeFree   = "free"
	formationModeFormed = "formed"

	formationSnapshotMagic   = "gsb.formation-slot-arbiter"
	formationSnapshotVersion = 1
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

type formationTemplate struct {
	offsets []SlotOffset
	blocked []bool
}

type formationMember struct {
	id        string
	joinSeq   int
	slotIndex int
}

// FormationSlotArbiter owns formation templates, member join order and the
// slot mapping.
type FormationSlotArbiter struct {
	cfg FormationConfig
	mu  sync.Mutex

	templates       map[string]*formationTemplate
	members         map[string]*formationMember
	leaderID        string
	mode            string
	currentTemplate string
	anchorX         float64
	anchorY         float64
	nextJoinSeq     int
	changes         int
	rejected        int
}

// NewFormationSlotArbiter builds an empty arbiter with the given limits.
func NewFormationSlotArbiter(cfg FormationConfig) *FormationSlotArbiter {
	return &FormationSlotArbiter{
		cfg:         cfg,
		templates:   make(map[string]*formationTemplate),
		members:     make(map[string]*formationMember),
		mode:        formationModeFree,
		nextJoinSeq: 1,
	}
}

// Config returns the limits the arbiter was built with.
func (a *FormationSlotArbiter) Config() FormationConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// RegisterTemplate registers one ordered formation template.
func (a *FormationSlotArbiter) RegisterTemplate(name string, offsets []SlotOffset) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !validFormationConfig(a.cfg) {
		return a.rejectLocked(ErrInvalidConfig)
	}
	if name == "" {
		return a.rejectLocked(ErrInvalidTemplate)
	}
	if _, exists := a.templates[name]; exists {
		return a.rejectLocked(ErrTemplateExists)
	}
	if !validTemplateOffsets(offsets, a.cfg.MaxSlots) {
		return a.rejectLocked(ErrInvalidTemplate)
	}

	copied := make([]SlotOffset, len(offsets))
	copy(copied, offsets)
	a.templates[name] = &formationTemplate{
		offsets: copied,
		blocked: make([]bool, len(copied)),
	}
	return nil
}

// Template returns the offsets of one registered template.
func (a *FormationSlotArbiter) Template(name string) ([]SlotOffset, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	template, ok := a.templates[name]
	if !ok {
		return nil, false
	}
	offsets := make([]SlotOffset, len(template.offsets))
	copy(offsets, template.offsets)
	return offsets, true
}

// SetLeader marks one joined member as the formation leader.
func (a *FormationSlotArbiter) SetLeader(memberID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !validFormationConfig(a.cfg) {
		return a.rejectLocked(ErrInvalidConfig)
	}
	if _, ok := a.members[memberID]; !ok {
		return a.rejectLocked(ErrMemberUnknown)
	}
	a.leaderID = memberID
	return nil
}

// Join adds one member and seats it when the formation is formed.
func (a *FormationSlotArbiter) Join(memberID string) (MemberPlacement, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !validFormationConfig(a.cfg) {
		return MemberPlacement{}, a.rejectLocked(ErrInvalidConfig)
	}
	if memberID == "" {
		return MemberPlacement{}, a.rejectLocked(ErrInvalidRequest)
	}
	if existing, ok := a.members[memberID]; ok {
		return a.placementLocked(existing), nil
	}
	if len(a.members) >= a.cfg.MaxMembers {
		return MemberPlacement{}, a.rejectLocked(ErrMemberBudget)
	}

	member := &formationMember{
		id:        memberID,
		joinSeq:   a.nextJoinSeq,
		slotIndex: -1,
	}
	a.nextJoinSeq++
	if a.leaderID == "" {
		a.leaderID = memberID
	}

	if a.mode == formationModeFormed {
		if index, ok := a.firstFreeSlotLocked(); ok {
			member.slotIndex = index
		}
	}

	a.members[memberID] = member
	return a.placementLocked(member), nil
}

// Leave removes one member and promotes a standby member when possible.
func (a *FormationSlotArbiter) Leave(memberID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !validFormationConfig(a.cfg) {
		return a.rejectLocked(ErrInvalidConfig)
	}
	member, ok := a.members[memberID]
	if !ok {
		return a.rejectLocked(ErrMemberUnknown)
	}

	releasedSlot := member.slotIndex
	isLeader := a.leaderID == memberID
	delete(a.members, memberID)

	if isLeader {
		a.leaderID = ""
		a.returnToFreeLocked()
		return nil
	}

	if len(a.members) == 0 {
		a.leaderID = ""
		a.returnToFreeLocked()
		return nil
	}

	if a.mode == formationModeFormed && releasedSlot >= 0 {
		standby := a.orderedStandbyLocked()
		if len(standby) > 0 {
			standby[0].slotIndex = releasedSlot
		}
	}
	return nil
}

// BlockSlot toggles the blocked flag of one template slot.
func (a *FormationSlotArbiter) BlockSlot(templateName string, index int, blocked bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !validFormationConfig(a.cfg) {
		return a.rejectLocked(ErrInvalidConfig)
	}
	template, ok := a.templates[templateName]
	if !ok {
		return a.rejectLocked(ErrTemplateUnknown)
	}
	if index < 0 || index >= len(template.offsets) {
		return a.rejectLocked(ErrSlotIndex)
	}
	if blocked && a.mode == formationModeFormed && a.currentTemplate == templateName {
		for _, member := range a.members {
			if member.slotIndex == index {
				return a.rejectLocked(ErrSlotOccupied)
			}
		}
	}
	template.blocked[index] = blocked
	return nil
}

// ChangeFormation atomically rearranges all members into another template.
func (a *FormationSlotArbiter) ChangeFormation(templateName string, anchorX, anchorY float64) (FormationView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !validFormationConfig(a.cfg) {
		return FormationView{}, a.rejectLocked(ErrInvalidConfig)
	}
	template, ok := a.templates[templateName]
	if !ok {
		return FormationView{}, a.rejectLocked(ErrTemplateUnknown)
	}
	if !finiteCoordinate(anchorX) || !finiteCoordinate(anchorY) {
		return FormationView{}, a.rejectLocked(ErrInvalidRequest)
	}

	members := a.orderedMembersLocked()
	available := freeSlotIndexes(template)
	if len(available) < len(members) {
		return FormationView{}, a.rejectLocked(ErrFormationFull)
	}

	// Nothing is committed until every member has a distinct, usable slot.
	for index, member := range members {
		member.slotIndex = available[index]
	}
	a.mode = formationModeFormed
	a.currentTemplate = templateName
	a.anchorX = anchorX
	a.anchorY = anchorY
	a.changes++
	return a.formationLocked(), nil
}

// Formation returns the current resolved formation.
func (a *FormationSlotArbiter) Formation() FormationView {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.formationLocked()
}

// Member returns the placement of one member.
func (a *FormationSlotArbiter) Member(memberID string) (MemberPlacement, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	member, ok := a.members[memberID]
	if !ok {
		return MemberPlacement{}, false
	}
	return a.placementLocked(member), true
}

// Stats reports the accumulated counters.
func (a *FormationSlotArbiter) Stats() FormationStats {
	a.mu.Lock()
	defer a.mu.Unlock()

	seated := 0
	if a.mode == formationModeFormed {
		for _, member := range a.members {
			if member.slotIndex >= 0 {
				seated++
			}
		}
	}
	return FormationStats{
		Members:   len(a.members),
		Seated:    seated,
		Standby:   len(a.members) - seated,
		Templates: len(a.templates),
		Changes:   a.changes,
		Rejected:  a.rejected,
	}
}

type formationSnapshot struct {
	Magic       string                      `json:"magic"`
	Version     int                         `json:"version"`
	Templates   []formationTemplateSnapshot `json:"templates"`
	Members     []formationMemberSnapshot   `json:"members"`
	Leader      string                      `json:"leader"`
	Mode        string                      `json:"mode"`
	Template    string                      `json:"template"`
	AnchorX     float64                     `json:"anchor_x"`
	AnchorY     float64                     `json:"anchor_y"`
	NextJoinSeq int                         `json:"next_join_seq"`
	Changes     int                         `json:"changes"`
	Rejected    int                         `json:"rejected"`
}

type formationTemplateSnapshot struct {
	Name    string       `json:"name"`
	Offsets []SlotOffset `json:"offsets"`
	Blocked []bool       `json:"blocked"`
}

type formationMemberSnapshot struct {
	ID        string `json:"id"`
	JoinSeq   int    `json:"join_seq"`
	SlotIndex int    `json:"slot_index"`
}

// Export serialises templates, blocked slots, members, leader and anchor.
func (a *FormationSlotArbiter) Export() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !validFormationConfig(a.cfg) {
		return nil, a.rejectLocked(ErrInvalidConfig)
	}

	names := make([]string, 0, len(a.templates))
	for name := range a.templates {
		names = append(names, name)
	}
	sort.Strings(names)

	orderedMembers := a.orderedMembersLocked()
	snapshot := formationSnapshot{
		Magic:       formationSnapshotMagic,
		Version:     formationSnapshotVersion,
		Templates:   make([]formationTemplateSnapshot, 0, len(names)),
		Members:     make([]formationMemberSnapshot, 0, len(orderedMembers)),
		Leader:      a.leaderID,
		Mode:        a.mode,
		Template:    a.currentTemplate,
		AnchorX:     a.anchorX,
		AnchorY:     a.anchorY,
		NextJoinSeq: a.nextJoinSeq,
		Changes:     a.changes,
		Rejected:    a.rejected,
	}
	for _, name := range names {
		template := a.templates[name]
		snapshot.Templates = append(snapshot.Templates, formationTemplateSnapshot{
			Name:    name,
			Offsets: append([]SlotOffset(nil), template.offsets...),
			Blocked: append([]bool(nil), template.blocked...),
		})
	}
	for _, member := range orderedMembers {
		snapshot.Members = append(snapshot.Members, formationMemberSnapshot{
			ID:        member.id,
			JoinSeq:   member.joinSeq,
			SlotIndex: member.slotIndex,
		})
	}
	return json.Marshal(snapshot)
}

// Restore replaces the whole arbiter state from an exported snapshot.
func (a *FormationSlotArbiter) Restore(data []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if len(data) == 0 {
		return ErrBadSnapshot
	}
	if !validFormationConfig(a.cfg) {
		return ErrInvalidConfig
	}

	var snapshot formationSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Magic != formationSnapshotMagic || snapshot.Version != formationSnapshotVersion {
		return ErrBadSnapshot
	}

	templates := make(map[string]*formationTemplate, len(snapshot.Templates))
	for _, saved := range snapshot.Templates {
		if saved.Name == "" || !validTemplateOffsets(saved.Offsets, a.cfg.MaxSlots) {
			return ErrBadSnapshot
		}
		if _, exists := templates[saved.Name]; exists || len(saved.Blocked) != len(saved.Offsets) {
			return ErrBadSnapshot
		}
		templates[saved.Name] = &formationTemplate{
			offsets: append([]SlotOffset(nil), saved.Offsets...),
			blocked: append([]bool(nil), saved.Blocked...),
		}
	}

	if len(snapshot.Members) > a.cfg.MaxMembers || snapshot.NextJoinSeq < 1 || snapshot.Changes < 0 || snapshot.Rejected < 0 {
		return ErrBadSnapshot
	}

	members := make(map[string]*formationMember, len(snapshot.Members))
	joinSeqs := make(map[int]struct{}, len(snapshot.Members))
	maxJoinSeq := 0
	for _, saved := range snapshot.Members {
		if saved.ID == "" || saved.JoinSeq < 1 || saved.SlotIndex < -1 {
			return ErrBadSnapshot
		}
		if _, exists := members[saved.ID]; exists {
			return ErrBadSnapshot
		}
		if _, exists := joinSeqs[saved.JoinSeq]; exists {
			return ErrBadSnapshot
		}
		joinSeqs[saved.JoinSeq] = struct{}{}
		if saved.JoinSeq > maxJoinSeq {
			maxJoinSeq = saved.JoinSeq
		}
		members[saved.ID] = &formationMember{
			id:        saved.ID,
			joinSeq:   saved.JoinSeq,
			slotIndex: saved.SlotIndex,
		}
	}
	if snapshot.NextJoinSeq <= maxJoinSeq {
		return ErrBadSnapshot
	}
	if snapshot.Leader != "" {
		if _, ok := members[snapshot.Leader]; !ok {
			return ErrBadSnapshot
		}
	}

	switch snapshot.Mode {
	case formationModeFree:
		if snapshot.Template != "" || !finiteCoordinate(snapshot.AnchorX) || !finiteCoordinate(snapshot.AnchorY) {
			return ErrBadSnapshot
		}
		for _, member := range members {
			if member.slotIndex != -1 {
				return ErrBadSnapshot
			}
		}
	case formationModeFormed:
		template, ok := templates[snapshot.Template]
		if !ok || !finiteCoordinate(snapshot.AnchorX) || !finiteCoordinate(snapshot.AnchorY) {
			return ErrBadSnapshot
		}
		occupied := make(map[int]struct{}, len(members))
		for _, member := range members {
			if member.slotIndex == -1 {
				continue
			}
			if member.slotIndex >= len(template.offsets) || template.blocked[member.slotIndex] {
				return ErrBadSnapshot
			}
			if _, exists := occupied[member.slotIndex]; exists {
				return ErrBadSnapshot
			}
			occupied[member.slotIndex] = struct{}{}
		}
	default:
		return ErrBadSnapshot
	}

	a.templates = templates
	a.members = members
	a.leaderID = snapshot.Leader
	a.mode = snapshot.Mode
	a.currentTemplate = snapshot.Template
	a.anchorX = snapshot.AnchorX
	a.anchorY = snapshot.AnchorY
	a.nextJoinSeq = snapshot.NextJoinSeq
	a.changes = snapshot.Changes
	a.rejected = snapshot.Rejected
	return nil
}

func validFormationConfig(cfg FormationConfig) bool {
	return cfg.MaxMembers > 0 && cfg.MaxSlots > 0
}

func validTemplateOffsets(offsets []SlotOffset, maxSlots int) bool {
	if len(offsets) == 0 || len(offsets) > maxSlots {
		return false
	}
	for _, offset := range offsets {
		if !finiteCoordinate(offset.DX) || !finiteCoordinate(offset.DY) {
			return false
		}
	}
	return true
}

func finiteCoordinate(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

func (a *FormationSlotArbiter) rejectLocked(err error) error {
	a.rejected++
	return err
}

func (a *FormationSlotArbiter) placementLocked(member *formationMember) MemberPlacement {
	return MemberPlacement{
		ID:        member.id,
		JoinSeq:   member.joinSeq,
		SlotIndex: member.slotIndex,
		Standby:   member.slotIndex < 0,
		Leader:    a.leaderID == member.id,
	}
}

func (a *FormationSlotArbiter) orderedMembersLocked() []*formationMember {
	members := make([]*formationMember, 0, len(a.members))
	for _, member := range a.members {
		members = append(members, member)
	}
	sort.Slice(members, func(i, j int) bool {
		if members[i].joinSeq != members[j].joinSeq {
			return members[i].joinSeq < members[j].joinSeq
		}
		return members[i].id < members[j].id
	})
	return members
}

func (a *FormationSlotArbiter) orderedStandbyLocked() []*formationMember {
	standby := make([]*formationMember, 0, len(a.members))
	for _, member := range a.orderedMembersLocked() {
		if member.slotIndex < 0 {
			standby = append(standby, member)
		}
	}
	return standby
}

func (a *FormationSlotArbiter) firstFreeSlotLocked() (int, bool) {
	template, ok := a.templates[a.currentTemplate]
	if !ok {
		return -1, false
	}
	occupied := make(map[int]struct{}, len(a.members))
	for _, member := range a.members {
		if member.slotIndex >= 0 {
			occupied[member.slotIndex] = struct{}{}
		}
	}
	for index, blocked := range template.blocked {
		if blocked {
			continue
		}
		if _, used := occupied[index]; used {
			continue
		}
		return index, true
	}
	return -1, false
}

func freeSlotIndexes(template *formationTemplate) []int {
	indexes := make([]int, 0, len(template.offsets))
	for index, blocked := range template.blocked {
		if !blocked {
			indexes = append(indexes, index)
		}
	}
	return indexes
}

func (a *FormationSlotArbiter) returnToFreeLocked() {
	a.mode = formationModeFree
	a.currentTemplate = ""
	a.anchorX = 0
	a.anchorY = 0
	for _, member := range a.members {
		member.slotIndex = -1
	}
}

func (a *FormationSlotArbiter) formationLocked() FormationView {
	var standby []string
	if a.mode == formationModeFormed {
		for _, member := range a.orderedMembersLocked() {
			if member.slotIndex < 0 {
				standby = append(standby, member.id)
			}
		}
	} else {
		for _, member := range a.orderedMembersLocked() {
			standby = append(standby, member.id)
		}
	}

	view := FormationView{
		Mode:    a.mode,
		Standby: standby,
	}
	if a.mode != formationModeFormed {
		view.Mode = formationModeFree
		view.Template = ""
		view.Slots = nil
		return view
	}

	template, ok := a.templates[a.currentTemplate]
	if !ok {
		view.Mode = formationModeFree
		view.Template = ""
		view.Slots = nil
		return view
	}

	view.Template = a.currentTemplate
	view.AnchorX = a.anchorX
	view.AnchorY = a.anchorY
	view.Slots = make([]FormationSlot, len(template.offsets))
	occupied := make(map[int]string, len(a.members))
	for _, member := range a.members {
		if member.slotIndex >= 0 {
			occupied[member.slotIndex] = member.id
		}
	}
	for index, offset := range template.offsets {
		view.Slots[index] = FormationSlot{
			Index:    index,
			MemberID: occupied[index],
			DX:       offset.DX,
			DY:       offset.DY,
			X:        a.anchorX + offset.DX,
			Y:        a.anchorY + offset.DY,
			Blocked:  template.blocked[index],
		}
	}
	return view
}
