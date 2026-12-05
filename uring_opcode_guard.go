package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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

const (
	snapshotMagic   = "gsb/batch62-go-safety-sys-12/uring-opcode-guard/snapshot"
	snapshotVersion = 1
)

// snapshotDocument is the self-describing, versioned on-disk representation of
// a guard. It is opaque to callers; only Snapshot and Restore touch it.
type snapshotDocument struct {
	Magic                  string             `json:"magic"`
	Version                int                `json:"version"`
	Config                 UringConfig        `json:"config"`
	RestrictionsRegistered bool               `json:"restrictions_registered"`
	Opcodes                []string           `json:"opcodes"`
	Flags                  []string           `json:"flags"`
	Identities             []snapshotIdentity `json:"identities"`
	FileSlots              []snapshotFileSlot `json:"file_slots"`
	Pending                []snapshotPending  `json:"pending"`
	NextSequence           uint64             `json:"next_sequence"`
	Accepted               uint64             `json:"accepted"`
	Rejected               uint64             `json:"rejected"`
	Completed              uint64             `json:"completed"`
	Sealed                 bool               `json:"sealed"`
}

type snapshotIdentity struct {
	CredentialID string `json:"credential_id"`
	Revoked      bool   `json:"revoked"`
}

type snapshotFileSlot struct {
	Slot         int    `json:"slot"`
	Label        string `json:"label"`
	CredentialID string `json:"credential_id"`
}

type snapshotPending struct {
	Sequence     uint64   `json:"sequence"`
	Opcode       string   `json:"opcode"`
	Flags        []string `json:"flags"`
	FileSlot     int      `json:"file_slot"`
	CredentialID string   `json:"credential_id"`
}

// UringOpcodeGuard owns the restriction set, registered files, identities and
// the pending submission sequence of one submission ring.
//
// Every public method serializes on mu so that adjudication, sequence
// assignment and queue advancement happen as one atomic critical section.
type UringOpcodeGuard struct {
	cfg UringConfig
	mu  sync.Mutex

	restrictionsRegistered bool
	opcodeAllow            map[string]struct{}
	flagAllow              map[string]struct{}

	// identities maps a credential ID to its revoked flag.
	identities map[string]bool
	fileSlots  map[int]FileSlot

	// pending is the acceptance-ordered sequence of accepted requests that
	// have not yet produced a completion event.
	pending []Submission

	nextSequence uint64
	accepted     uint64
	rejected     uint64
	completed    uint64
	sealed       bool
}

// NewUringOpcodeGuard builds an empty guard with the given bounds.
func NewUringOpcodeGuard(cfg UringConfig) *UringOpcodeGuard {
	return &UringOpcodeGuard{
		cfg:          cfg,
		opcodeAllow:  make(map[string]struct{}),
		flagAllow:    make(map[string]struct{}),
		identities:   make(map[string]bool),
		fileSlots:    make(map[int]FileSlot),
		pending:      make([]Submission, 0),
		nextSequence: 1,
	}
}

// Config returns the bounds the guard was built with. A restored guard adopts
// the bounds carried by its snapshot.
func (g *UringOpcodeGuard) Config() UringConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// dedupSorted deduplicates entries and returns them in lexicographic order.
func dedupSorted(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, item := range in {
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		out = append(out, item)
	}
	sort.Strings(out)
	return out
}

// sortedKeys returns the keys of a set in lexicographic order as a non-nil
// slice.
func sortedKeys(set map[string]struct{}) []string {
	out := make([]string, 0, len(set))
	for key := range set {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

func stringSet(items []string) map[string]struct{} {
	set := make(map[string]struct{}, len(items))
	for _, item := range items {
		set[item] = struct{}{}
	}
	return set
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func isSortedUnique(values []string) bool {
	for i := 1; i < len(values); i++ {
		if values[i-1] >= values[i] {
			return false
		}
	}
	return true
}

// RegisterRestrictions installs the initial whitelist or narrows the one in
// force. The first registration requires a non-empty opcode list; later
// registrations may only remove entries. A widening attempt is rejected in
// full and leaves the effective set unchanged.
func (g *UringOpcodeGuard) RegisterRestrictions(opcodes, flags []string) (RestrictionSet, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.sealed {
		return RestrictionSet{}, ErrSealed
	}

	nextOpcodes := dedupSorted(opcodes)
	nextFlags := dedupSorted(flags)
	if len(nextOpcodes) == 0 {
		return RestrictionSet{}, ErrInvalidRequest
	}

	if g.restrictionsRegistered {
		for _, opcode := range nextOpcodes {
			if _, allowed := g.opcodeAllow[opcode]; !allowed {
				return RestrictionSet{}, ErrRestrictionWiden
			}
		}
		for _, flag := range nextFlags {
			if _, allowed := g.flagAllow[flag]; !allowed {
				return RestrictionSet{}, ErrRestrictionWiden
			}
		}
	}

	g.restrictionsRegistered = true
	g.opcodeAllow = stringSet(nextOpcodes)
	g.flagAllow = stringSet(nextFlags)

	return RestrictionSet{
		Registered: true,
		Opcodes:    sortedKeys(g.opcodeAllow),
		Flags:      sortedKeys(g.flagAllow),
	}, nil
}

// Restrictions returns the restriction set currently in force.
func (g *UringOpcodeGuard) Restrictions() RestrictionSet {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.restrictionsRegistered {
		return RestrictionSet{}
	}
	return RestrictionSet{
		Registered: true,
		Opcodes:    sortedKeys(g.opcodeAllow),
		Flags:      sortedKeys(g.flagAllow),
	}
}

// RegisterIdentity registers one caller credential. Registering an existing
// credential is idempotent and never clears its revocation marker.
func (g *UringOpcodeGuard) RegisterIdentity(credentialID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.sealed {
		return ErrSealed
	}
	if isBlank(credentialID) {
		return ErrInvalidRequest
	}
	if _, exists := g.identities[credentialID]; exists {
		return nil
	}
	if g.cfg.MaxIdentities > 0 && len(g.identities) >= g.cfg.MaxIdentities {
		return ErrIdentityBudget
	}
	g.identities[credentialID] = false
	return nil
}

// RevokeIdentity marks one credential revoked and re-adjudicates its pending
// submissions: requests still waiting for that credential are dropped from
// the executable sequence and never produce completion events.
func (g *UringOpcodeGuard) RevokeIdentity(credentialID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.sealed {
		return ErrSealed
	}
	revoked, known := g.identities[credentialID]
	if !known {
		return ErrIdentityUnknown
	}
	if revoked {
		return ErrIdentityRevoked
	}

	g.identities[credentialID] = true

	kept := make([]Submission, 0, len(g.pending))
	for _, pending := range g.pending {
		if pending.CredentialID != credentialID {
			kept = append(kept, pending)
		}
	}
	g.pending = kept
	return nil
}

// RegisterFile binds one file slot to one registered identity.
func (g *UringOpcodeGuard) RegisterFile(slot int, label, credentialID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.sealed {
		return ErrSealed
	}
	if slot < 0 || isBlank(label) || isBlank(credentialID) {
		return ErrInvalidRequest
	}
	if _, known := g.identities[credentialID]; !known {
		return ErrIdentityUnknown
	}
	if _, exists := g.fileSlots[slot]; exists {
		return ErrSlotExists
	}
	if g.cfg.MaxRegisteredFiles > 0 && len(g.fileSlots) >= g.cfg.MaxRegisteredFiles {
		return ErrFileBudget
	}

	g.fileSlots[slot] = FileSlot{
		Slot:         slot,
		Label:        label,
		CredentialID: credentialID,
	}
	return nil
}

// LookupFile returns one registered file slot.
func (g *UringOpcodeGuard) LookupFile(slot int) (FileSlot, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	record, ok := g.fileSlots[slot]
	return record, ok
}

// Submit adjudicates one operation submission. A rejected submission consumes
// no sequence number, enters no pending sequence and produces no completion;
// every failed attempt increments the rejection counter.
func (g *UringOpcodeGuard) Submit(req OpRequest) (Submission, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.sealed {
		g.rejected++
		return Submission{}, ErrSealed
	}
	if isBlank(req.Opcode) {
		g.rejected++
		return Submission{}, ErrInvalidRequest
	}

	revoked, known := g.identities[req.CredentialID]
	if !known {
		g.rejected++
		return Submission{}, ErrIdentityUnknown
	}
	if revoked {
		g.rejected++
		return Submission{}, ErrIdentityRevoked
	}

	slotRecord, registered := g.fileSlots[req.FileSlot]
	if req.FileSlot < 0 || !registered {
		g.rejected++
		return Submission{}, ErrBadFileDescriptor
	}
	if slotRecord.CredentialID != req.CredentialID {
		g.rejected++
		return Submission{}, ErrFileOwnership
	}

	if g.restrictionsRegistered {
		if _, allowed := g.opcodeAllow[req.Opcode]; !allowed {
			g.rejected++
			return Submission{}, ErrOpcodeDenied
		}
		for _, flag := range req.Flags {
			if _, allowed := g.flagAllow[flag]; !allowed {
				g.rejected++
				return Submission{}, ErrFlagDenied
			}
		}
	}

	if g.cfg.MaxPending > 0 && len(g.pending) >= g.cfg.MaxPending {
		g.rejected++
		return Submission{}, ErrPendingBudget
	}

	// Acceptance, sequence assignment and queue append are one atomic
	// critical section, so concurrent submitters never reuse a sequence.
	sequence := g.nextSequence
	g.nextSequence++
	g.accepted++

	submission := Submission{
		Sequence:     sequence,
		Opcode:       req.Opcode,
		Flags:        append([]string(nil), req.Flags...),
		FileSlot:     req.FileSlot,
		CredentialID: req.CredentialID,
	}
	g.pending = append(g.pending, submission)
	return submission, nil
}

// CompleteNext takes the oldest pending submission in acceptance order and
// reports its completion event. An empty sequence yields the zero completion
// and false. Completion counting advances only when an event is taken.
func (g *UringOpcodeGuard) CompleteNext() (Completion, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if len(g.pending) == 0 {
		return Completion{}, false
	}

	head := g.pending[0]
	g.pending[0] = Submission{}
	g.pending = g.pending[1:]
	g.completed++

	return Completion{
		Sequence: head.Sequence,
		Opcode:   head.Opcode,
		FileSlot: head.FileSlot,
	}, true
}

// Seal puts the ring into its irreversible terminal state.
func (g *UringOpcodeGuard) Seal() error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.sealed {
		return ErrAlreadySealed
	}
	g.sealed = true
	return nil
}

// Sealed reports whether the ring is sealed.
func (g *UringOpcodeGuard) Sealed() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.sealed
}

// Stats reports slot, identity, submission and completion counters.
func (g *UringOpcodeGuard) Stats() UringStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	revokedIdentities := 0
	for _, revoked := range g.identities {
		if revoked {
			revokedIdentities++
		}
	}

	return UringStats{
		RegisteredFiles:   len(g.fileSlots),
		Identities:        len(g.identities),
		RevokedIdentities: revokedIdentities,
		Pending:           len(g.pending),
		Accepted:          g.accepted,
		Rejected:          g.rejected,
		Completed:         g.completed,
		Sealed:            g.sealed,
	}
}

// Snapshot exports the full guard state, including the bounds configuration,
// restrictions, identity revocation markers, file slots, the pending
// sequence, sequence/counter values and the seal flag.
func (g *UringOpcodeGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	doc := snapshotDocument{
		Magic:                  snapshotMagic,
		Version:                snapshotVersion,
		Config:                 g.cfg,
		RestrictionsRegistered: g.restrictionsRegistered,
		Opcodes:                sortedKeys(g.opcodeAllow),
		Flags:                  sortedKeys(g.flagAllow),
		Identities:             make([]snapshotIdentity, 0, len(g.identities)),
		FileSlots:              make([]snapshotFileSlot, 0, len(g.fileSlots)),
		Pending:                make([]snapshotPending, 0, len(g.pending)),
		NextSequence:           g.nextSequence,
		Accepted:               g.accepted,
		Rejected:               g.rejected,
		Completed:              g.completed,
		Sealed:                 g.sealed,
	}

	credentialIDs := make([]string, 0, len(g.identities))
	for credentialID := range g.identities {
		credentialIDs = append(credentialIDs, credentialID)
	}
	sort.Strings(credentialIDs)
	for _, credentialID := range credentialIDs {
		doc.Identities = append(doc.Identities, snapshotIdentity{
			CredentialID: credentialID,
			Revoked:      g.identities[credentialID],
		})
	}

	slots := make([]int, 0, len(g.fileSlots))
	for slot := range g.fileSlots {
		slots = append(slots, slot)
	}
	sort.Ints(slots)
	for _, slot := range slots {
		record := g.fileSlots[slot]
		doc.FileSlots = append(doc.FileSlots, snapshotFileSlot{
			Slot:         record.Slot,
			Label:        record.Label,
			CredentialID: record.CredentialID,
		})
	}

	for _, item := range g.pending {
		flags := append([]string(nil), item.Flags...)
		if flags == nil {
			flags = []string{}
		}
		doc.Pending = append(doc.Pending, snapshotPending{
			Sequence:     item.Sequence,
			Opcode:       item.Opcode,
			Flags:        flags,
			FileSlot:     item.FileSlot,
			CredentialID: item.CredentialID,
		})
	}

	data, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole guard state from a snapshot. The payload is fully
// decoded and cross-checked before the guard is touched, so any malformed or
// self-contradictory payload leaves the existing state unchanged.
func (g *UringOpcodeGuard) Restore(data []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if len(strings.TrimSpace(string(data))) == 0 {
		return ErrBadSnapshot
	}

	var doc snapshotDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		return ErrBadSnapshot
	}
	if doc.Magic != snapshotMagic || doc.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if err := validateSnapshotDocument(&doc); err != nil {
		return ErrBadSnapshot
	}

	identities := make(map[string]bool, len(doc.Identities))
	for _, identity := range doc.Identities {
		identities[identity.CredentialID] = identity.Revoked
	}

	fileSlots := make(map[int]FileSlot, len(doc.FileSlots))
	for _, slot := range doc.FileSlots {
		fileSlots[slot.Slot] = FileSlot{
			Slot:         slot.Slot,
			Label:        slot.Label,
			CredentialID: slot.CredentialID,
		}
	}

	pending := make([]Submission, 0, len(doc.Pending))
	for _, item := range doc.Pending {
		pending = append(pending, Submission{
			Sequence:     item.Sequence,
			Opcode:       item.Opcode,
			Flags:        append([]string(nil), item.Flags...),
			FileSlot:     item.FileSlot,
			CredentialID: item.CredentialID,
		})
	}

	g.cfg = doc.Config
	g.restrictionsRegistered = doc.RestrictionsRegistered
	g.opcodeAllow = stringSet(doc.Opcodes)
	g.flagAllow = stringSet(doc.Flags)
	g.identities = identities
	g.fileSlots = fileSlots
	g.pending = pending
	g.nextSequence = doc.NextSequence
	g.accepted = doc.Accepted
	g.rejected = doc.Rejected
	g.completed = doc.Completed
	g.sealed = doc.Sealed
	return nil
}

// validateSnapshotDocument checks the invariants that every snapshot produced
// by this guard must satisfy. It returns an error for unrecognizable or
// self-contradictory payloads.
func validateSnapshotDocument(doc *snapshotDocument) error {
	if doc.RestrictionsRegistered {
		if len(doc.Opcodes) == 0 {
			return errors.New("registered restrictions without opcodes")
		}
		if !isSortedUnique(doc.Opcodes) || !isSortedUnique(doc.Flags) {
			return errors.New("restriction lists are not sorted and deduplicated")
		}
		for _, opcode := range doc.Opcodes {
			if isBlank(opcode) {
				return errors.New("empty opcode in restriction set")
			}
		}
	} else if len(doc.Opcodes) != 0 || len(doc.Flags) != 0 {
		return errors.New("restriction entries without a registered set")
	}

	if doc.NextSequence != doc.Accepted+1 {
		return errors.New("next sequence contradicts accepted count")
	}
	if doc.Completed > doc.Accepted {
		return errors.New("completed count exceeds accepted count")
	}
	if doc.Accepted < doc.Completed+uint64(len(doc.Pending)) {
		return errors.New("pending sequence exceeds uncompleted accepted requests")
	}

	identityRevoked := make(map[string]bool, len(doc.Identities))
	for _, identity := range doc.Identities {
		if identity.CredentialID == "" {
			return errors.New("identity without credential id")
		}
		if _, duplicated := identityRevoked[identity.CredentialID]; duplicated {
			return errors.New("duplicate identity in snapshot")
		}
		identityRevoked[identity.CredentialID] = identity.Revoked
	}

	seenSlots := make(map[int]struct{}, len(doc.FileSlots))
	for _, slot := range doc.FileSlots {
		if slot.Slot < 0 || isBlank(slot.Label) || isBlank(slot.CredentialID) {
			return errors.New("invalid file slot record")
		}
		if _, duplicated := seenSlots[slot.Slot]; duplicated {
			return errors.New("duplicate file slot in snapshot")
		}
		seenSlots[slot.Slot] = struct{}{}
		if _, known := identityRevoked[slot.CredentialID]; !known {
			return errors.New("file slot bound to unknown identity")
		}
	}

	seenSequences := make(map[uint64]struct{}, len(doc.Pending))
	var previousSequence uint64
	for index, item := range doc.Pending {
		if item.Sequence == 0 || item.Sequence > doc.Accepted {
			return errors.New("pending sequence outside assigned range")
		}
		if index > 0 && item.Sequence <= previousSequence {
			return errors.New("pending sequence is not strictly increasing")
		}
		if _, duplicated := seenSequences[item.Sequence]; duplicated {
			return errors.New("duplicate pending sequence in snapshot")
		}
		seenSequences[item.Sequence] = struct{}{}
		previousSequence = item.Sequence

		if isBlank(item.Opcode) || item.FileSlot < 0 {
			return errors.New("invalid pending submission")
		}
		revoked, known := identityRevoked[item.CredentialID]
		if !known {
			return errors.New("pending submission from unknown identity")
		}
		if revoked {
			return errors.New("pending submission from revoked identity")
		}
		if _, registered := seenSlots[item.FileSlot]; !registered {
			return errors.New("pending submission on unregistered slot")
		}
	}

	return nil
}
