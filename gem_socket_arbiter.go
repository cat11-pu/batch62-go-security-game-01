package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while building equipment, socketing gems and extracting
// them again.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrEquipmentExists    = errors.New("equipment already exists")
	ErrEquipmentNotFound  = errors.New("equipment not found")
	ErrEquipmentBound     = errors.New("equipment bound")
	ErrSocketNotFound     = errors.New("socket not found")
	ErrSocketOccupied     = errors.New("socket occupied")
	ErrSocketEmpty        = errors.New("socket empty")
	ErrGemExists          = errors.New("gem already exists")
	ErrGemNotFound        = errors.New("gem not found")
	ErrGemBound           = errors.New("gem bound to another equipment")
	ErrGemDamaged         = errors.New("gem damaged")
	ErrKindMismatch       = errors.New("gem kind does not match socket")
	ErrGemAlreadySocketed = errors.New("gem kind already socketed")
	ErrBadSnapshot        = errors.New("malformed gem snapshot")
)

// GemConfig carries the socket limit and the extraction damage cadence. A
// non-positive limit or cadence means no bound.
type GemConfig struct {
	MaxSocketsPerEquipment int
	ExtractDamageEvery     int
}

// Gem is one gem held outside or inside a socket.
type Gem struct {
	GemID   string
	Kind    string
	BoundTo string
	Damaged bool
}

// Socket is one equipment socket. Indices are zero-based.
type Socket struct {
	Index int
	Kind  string
	GemID string
}

// Equipment is one piece of equipment with its sockets.
type Equipment struct {
	ID          string
	Bound       bool
	Sockets     []Socket
	Extractions int
}

// EquipmentInfo reports the aggregate state of one equipment.
type EquipmentInfo struct {
	ID          string
	Bound       bool
	SocketCount int
	Occupied    int
	Extractions int
}

// SocketView reports one socket and the gem inside it.
type SocketView struct {
	Index   int
	Kind    string
	GemID   string
	GemKind string
	Bound   bool
}

// GemView reports one gem.
type GemView struct {
	GemID    string
	Kind     string
	BoundTo  string
	Damaged  bool
	Socketed bool
}

// OpResult reports one socket or extraction operation.
type OpResult struct {
	OpNo        string
	EquipmentID string
	SocketIndex int
	GemID       string
	GemKind     string
	Inserted    bool
	Extracted   bool
	Broken      bool
	Returned    bool
	Bound       bool
}

// GemStats reports equipment, socket and operation counters.
type GemStats struct {
	Equipment  int
	Sockets    int
	Occupied   int
	Gems       int
	Socketed   int
	Extracted  int
	Broken     int
	Operations int
}

// GemSocketArbiter owns equipment sockets, gems and the operation ledger.
type GemSocketArbiter struct {
	cfg GemConfig
	mu  sync.Mutex
}

// NewGemSocketArbiter builds an empty arbiter with the given limits.
func NewGemSocketArbiter(cfg GemConfig) *GemSocketArbiter {
	return &GemSocketArbiter{cfg: cfg}
}

// Config returns the limits the arbiter was built with.
func (a *GemSocketArbiter) Config() GemConfig {
	return a.cfg
}

// AddEquipment registers one equipment with its socket kinds.
func (a *GemSocketArbiter) AddEquipment(id string, socketKinds []string) error {
	return errNotImplemented
}

// BindEquipment binds one equipment. Bound equipment rejects new sockets but
// still allows extraction.
func (a *GemSocketArbiter) BindEquipment(id string) error {
	return errNotImplemented
}

// AddGem registers one gem in the unbound state.
func (a *GemSocketArbiter) AddGem(gem Gem) error {
	return errNotImplemented
}

// SocketGem inserts one gem into a matching socket.
func (a *GemSocketArbiter) SocketGem(opNo, equipmentID string, socketIndex int, gemID string) (OpResult, error) {
	return OpResult{}, errNotImplemented
}

// ExtractGem removes the gem of one socket and advances the damage counter.
func (a *GemSocketArbiter) ExtractGem(opNo, equipmentID string, socketIndex int) (OpResult, error) {
	return OpResult{}, errNotImplemented
}

// Sockets lists the sockets of one equipment in index order.
func (a *GemSocketArbiter) Sockets(equipmentID string) ([]SocketView, bool) {
	return nil, false
}

// Gem returns one gem view.
func (a *GemSocketArbiter) Gem(gemID string) (GemView, bool) {
	return GemView{}, false
}

// Equipment returns the aggregate state of one equipment.
func (a *GemSocketArbiter) Equipment(equipmentID string) (EquipmentInfo, bool) {
	return EquipmentInfo{}, false
}

// Stats reports equipment, socket and operation counters.
func (a *GemSocketArbiter) Stats() GemStats {
	return GemStats{}
}

// Snapshot exports equipment, sockets, gems and the operation ledger.
func (a *GemSocketArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *GemSocketArbiter) Restore(data []byte) error {
	return errNotImplemented
}
