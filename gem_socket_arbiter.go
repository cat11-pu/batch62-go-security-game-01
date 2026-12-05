package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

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

const (
	snapshotFormatName = "gsb/batch62-go-game-dev-10/gem-socket-arbiter"
	snapshotVersion    = 1
)

type snapshotSocket struct {
	Index int    `json:"index"`
	Kind  string `json:"kind"`
	GemID string `json:"gem_id,omitempty"`
}

type snapshotEquipment struct {
	ID          string           `json:"id"`
	Bound       bool             `json:"bound"`
	Extractions int              `json:"extractions"`
	Sockets     []snapshotSocket `json:"sockets"`
}

type snapshotGem struct {
	GemID   string `json:"gem_id"`
	Kind    string `json:"kind"`
	BoundTo string `json:"bound_to,omitempty"`
	Damaged bool   `json:"damaged"`
}

type snapshotData struct {
	Format     string                       `json:"format"`
	Version    int                          `json:"version"`
	Config     GemConfig                    `json:"config"`
	Equipments map[string]snapshotEquipment `json:"equipments"`
	Gems       map[string]snapshotGem       `json:"gems"`
	Operations map[string]OpResult          `json:"operations"`
}

// GemSocketArbiter owns equipment sockets, gems and the operation ledger.
type GemSocketArbiter struct {
	cfg        GemConfig
	mu         sync.Mutex
	equipments map[string]*Equipment
	gems       map[string]*Gem
	operations map[string]OpResult
}

// NewGemSocketArbiter builds an empty arbiter with the given limits.
func NewGemSocketArbiter(cfg GemConfig) *GemSocketArbiter {
	return &GemSocketArbiter{
		cfg:        cfg,
		equipments: make(map[string]*Equipment),
		gems:       make(map[string]*Gem),
		operations: make(map[string]OpResult),
	}
}

func (a *GemSocketArbiter) ensureLocked() {
	if a.equipments == nil {
		a.equipments = make(map[string]*Equipment)
	}
	if a.gems == nil {
		a.gems = make(map[string]*Gem)
	}
	if a.operations == nil {
		a.operations = make(map[string]OpResult)
	}
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

// Config returns the limits the arbiter was built with.
func (a *GemSocketArbiter) Config() GemConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// AddEquipment registers one equipment with its socket kinds.
func (a *GemSocketArbiter) AddEquipment(id string, socketKinds []string) error {
	if isBlank(id) || len(socketKinds) == 0 {
		return ErrInvalidRequest
	}

	kinds := make([]string, len(socketKinds))
	for index, kind := range socketKinds {
		if isBlank(kind) {
			return ErrInvalidRequest
		}
		kinds[index] = kind
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.ensureLocked()

	if a.cfg.MaxSocketsPerEquipment > 0 && len(kinds) > a.cfg.MaxSocketsPerEquipment {
		return ErrInvalidRequest
	}
	if _, exists := a.equipments[id]; exists {
		return ErrEquipmentExists
	}

	sockets := make([]Socket, len(kinds))
	for index, kind := range kinds {
		sockets[index] = Socket{Index: index, Kind: kind}
	}
	a.equipments[id] = &Equipment{ID: id, Sockets: sockets}
	return nil
}

// BindEquipment binds one equipment. Bound equipment rejects new sockets but
// still allows extraction.
func (a *GemSocketArbiter) BindEquipment(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.ensureLocked()

	equipment, ok := a.equipments[id]
	if !ok {
		return ErrEquipmentNotFound
	}
	equipment.Bound = true
	return nil
}

// AddGem registers one gem in the unbound and undamaged state.
func (a *GemSocketArbiter) AddGem(gem Gem) error {
	if isBlank(gem.GemID) || isBlank(gem.Kind) {
		return ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.ensureLocked()

	if _, exists := a.gems[gem.GemID]; exists {
		return ErrGemExists
	}
	a.gems[gem.GemID] = &Gem{GemID: gem.GemID, Kind: gem.Kind}
	return nil
}

// SocketGem inserts one gem into a matching socket.
func (a *GemSocketArbiter) SocketGem(opNo, equipmentID string, socketIndex int, gemID string) (OpResult, error) {
	if isBlank(opNo) {
		return OpResult{}, ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.ensureLocked()

	if cached, ok := a.operations[opNo]; ok {
		return cached, nil
	}

	equipment, ok := a.equipments[equipmentID]
	if !ok {
		return OpResult{}, ErrEquipmentNotFound
	}
	if socketIndex < 0 || socketIndex >= len(equipment.Sockets) {
		return OpResult{}, ErrSocketNotFound
	}
	socket := &equipment.Sockets[socketIndex]
	if socket.GemID != "" {
		return OpResult{}, ErrSocketOccupied
	}
	if equipment.Bound {
		return OpResult{}, ErrEquipmentBound
	}

	gem, ok := a.gems[gemID]
	if !ok {
		return OpResult{}, ErrGemNotFound
	}
	if gem.BoundTo != "" {
		return OpResult{}, ErrGemBound
	}
	if gem.Damaged {
		return OpResult{}, ErrGemDamaged
	}
	if gem.Kind != socket.Kind {
		return OpResult{}, ErrKindMismatch
	}

	for _, occupiedSocket := range equipment.Sockets {
		if occupiedSocket.GemID == "" {
			continue
		}
		occupiedGem, exists := a.gems[occupiedSocket.GemID]
		if exists && occupiedGem.Kind == gem.Kind {
			return OpResult{}, ErrGemAlreadySocketed
		}
	}

	result := OpResult{
		OpNo:        opNo,
		EquipmentID: equipment.ID,
		SocketIndex: socket.Index,
		GemID:       gem.GemID,
		GemKind:     gem.Kind,
		Inserted:    true,
		Bound:       true,
	}

	socket.GemID = gem.GemID
	gem.BoundTo = equipment.ID
	a.operations[opNo] = result
	return result, nil
}

// ExtractGem removes the gem of one socket and advances the damage counter.
func (a *GemSocketArbiter) ExtractGem(opNo, equipmentID string, socketIndex int) (OpResult, error) {
	if isBlank(opNo) {
		return OpResult{}, ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.ensureLocked()

	if cached, ok := a.operations[opNo]; ok {
		return cached, nil
	}

	equipment, ok := a.equipments[equipmentID]
	if !ok {
		return OpResult{}, ErrEquipmentNotFound
	}
	if socketIndex < 0 || socketIndex >= len(equipment.Sockets) {
		return OpResult{}, ErrSocketNotFound
	}
	socket := &equipment.Sockets[socketIndex]
	if socket.GemID == "" {
		return OpResult{}, ErrSocketEmpty
	}

	gem, ok := a.gems[socket.GemID]
	if !ok {
		return OpResult{}, ErrGemNotFound
	}

	equipment.Extractions++
	broken := a.cfg.ExtractDamageEvery > 0 &&
		equipment.Extractions%a.cfg.ExtractDamageEvery == 0

	socket.GemID = ""
	result := OpResult{
		OpNo:        opNo,
		EquipmentID: equipment.ID,
		SocketIndex: socket.Index,
		GemID:       gem.GemID,
		GemKind:     gem.Kind,
		Extracted:   true,
	}

	if broken {
		gem.Damaged = true
		gem.BoundTo = equipment.ID
		result.Broken = true
		result.Bound = true
	} else {
		result.Returned = true
		if equipment.Bound {
			gem.BoundTo = equipment.ID
			result.Bound = true
		} else {
			gem.BoundTo = ""
			result.Bound = false
		}
	}

	a.operations[opNo] = result
	return result, nil
}

// Sockets lists the sockets of one equipment in index order.
func (a *GemSocketArbiter) Sockets(equipmentID string) ([]SocketView, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.ensureLocked()

	equipment, ok := a.equipments[equipmentID]
	if !ok {
		return nil, false
	}

	views := make([]SocketView, len(equipment.Sockets))
	for index, socket := range equipment.Sockets {
		view := SocketView{
			Index: socket.Index,
			Kind:  socket.Kind,
			GemID: socket.GemID,
		}
		if socket.GemID != "" {
			if gem, exists := a.gems[socket.GemID]; exists {
				view.GemKind = gem.Kind
				view.Bound = gem.BoundTo != ""
			}
		}
		views[index] = view
	}
	return views, true
}

// Gem returns one gem view.
func (a *GemSocketArbiter) Gem(gemID string) (GemView, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.ensureLocked()

	gem, ok := a.gems[gemID]
	if !ok {
		return GemView{}, false
	}

	socketed := false
	for _, equipment := range a.equipments {
		for _, socket := range equipment.Sockets {
			if socket.GemID == gemID {
				socketed = true
				break
			}
		}
		if socketed {
			break
		}
	}

	return GemView{
		GemID:    gem.GemID,
		Kind:     gem.Kind,
		BoundTo:  gem.BoundTo,
		Damaged:  gem.Damaged,
		Socketed: socketed,
	}, true
}

// Equipment returns the aggregate state of one equipment.
func (a *GemSocketArbiter) Equipment(equipmentID string) (EquipmentInfo, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.ensureLocked()

	equipment, ok := a.equipments[equipmentID]
	if !ok {
		return EquipmentInfo{}, false
	}

	occupied := 0
	for _, socket := range equipment.Sockets {
		if socket.GemID != "" {
			occupied++
		}
	}
	return EquipmentInfo{
		ID:          equipment.ID,
		Bound:       equipment.Bound,
		SocketCount: len(equipment.Sockets),
		Occupied:    occupied,
		Extractions: equipment.Extractions,
	}, true
}

// Stats reports equipment, socket and operation counters.
func (a *GemSocketArbiter) Stats() GemStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.ensureLocked()

	stats := GemStats{
		Equipment:  len(a.equipments),
		Gems:       len(a.gems),
		Operations: len(a.operations),
	}
	for _, equipment := range a.equipments {
		stats.Sockets += len(equipment.Sockets)
		stats.Extracted += equipment.Extractions
		for _, socket := range equipment.Sockets {
			if socket.GemID != "" {
				stats.Occupied++
				stats.Socketed++
			}
		}
	}
	for _, gem := range a.gems {
		if gem.Damaged {
			stats.Broken++
		}
	}
	return stats
}

func validSnapshot(snapshot *snapshotData) bool {
	if snapshot == nil || snapshot.Format != snapshotFormatName || snapshot.Version != snapshotVersion {
		return false
	}

	for equipmentID, equipment := range snapshot.Equipments {
		if equipmentID == "" || equipment.ID != equipmentID || isBlank(equipment.ID) ||
			equipment.Extractions < 0 || len(equipment.Sockets) == 0 {
			return false
		}

		kindsByGem := make(map[string]string)
		for index, socket := range equipment.Sockets {
			if socket.Index != index || isBlank(socket.Kind) {
				return false
			}
			if socket.GemID == "" {
				continue
			}

			gem, ok := snapshot.Gems[socket.GemID]
			if !ok || gem.GemID != socket.GemID || gem.Kind != socket.Kind ||
				gem.BoundTo != equipmentID || gem.Damaged {
				return false
			}
			if existingGemID, exists := kindsByGem[gem.Kind]; exists && existingGemID != socket.GemID {
				return false
			}
			kindsByGem[gem.Kind] = socket.GemID
		}
	}

	for gemID, gem := range snapshot.Gems {
		if gemID == "" || gem.GemID != gemID || isBlank(gem.Kind) {
			return false
		}
		if gem.BoundTo != "" {
			if _, ok := snapshot.Equipments[gem.BoundTo]; !ok {
				return false
			}
		}
	}

	socketOccurrences := make(map[string]int)
	for _, equipment := range snapshot.Equipments {
		for _, socket := range equipment.Sockets {
			if socket.GemID != "" {
				socketOccurrences[socket.GemID]++
			}
		}
	}
	for gemID, occurrences := range socketOccurrences {
		if occurrences != 1 {
			return false
		}
		if _, ok := snapshot.Gems[gemID]; !ok {
			return false
		}
	}

	for opNo, result := range snapshot.Operations {
		if opNo == "" || result.OpNo != opNo || (!result.Inserted && !result.Extracted) {
			return false
		}
	}
	return true
}

// Snapshot exports equipment, sockets, gems and the operation ledger.
func (a *GemSocketArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.ensureLocked()

	snapshot := snapshotData{
		Format:     snapshotFormatName,
		Version:    snapshotVersion,
		Config:     a.cfg,
		Equipments: make(map[string]snapshotEquipment, len(a.equipments)),
		Gems:       make(map[string]snapshotGem, len(a.gems)),
		Operations: make(map[string]OpResult, len(a.operations)),
	}

	for equipmentID, equipment := range a.equipments {
		sockets := make([]snapshotSocket, len(equipment.Sockets))
		for index, socket := range equipment.Sockets {
			sockets[index] = snapshotSocket{
				Index: socket.Index,
				Kind:  socket.Kind,
				GemID: socket.GemID,
			}
		}
		snapshot.Equipments[equipmentID] = snapshotEquipment{
			ID:          equipment.ID,
			Bound:       equipment.Bound,
			Extractions: equipment.Extractions,
			Sockets:     sockets,
		}
	}

	for gemID, gem := range a.gems {
		snapshot.Gems[gemID] = snapshotGem{
			GemID:   gem.GemID,
			Kind:    gem.Kind,
			BoundTo: gem.BoundTo,
			Damaged: gem.Damaged,
		}
	}

	for opNo, result := range a.operations {
		snapshot.Operations[opNo] = result
	}

	return json.Marshal(snapshot)
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *GemSocketArbiter) Restore(data []byte) error {
	var snapshot snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if !validSnapshot(&snapshot) {
		return ErrBadSnapshot
	}

	equipments := make(map[string]*Equipment, len(snapshot.Equipments))
	for equipmentID, savedEquipment := range snapshot.Equipments {
		sockets := make([]Socket, len(savedEquipment.Sockets))
		for index, savedSocket := range savedEquipment.Sockets {
			sockets[index] = Socket{
				Index: savedSocket.Index,
				Kind:  savedSocket.Kind,
				GemID: savedSocket.GemID,
			}
		}
		equipments[equipmentID] = &Equipment{
			ID:          savedEquipment.ID,
			Bound:       savedEquipment.Bound,
			Sockets:     sockets,
			Extractions: savedEquipment.Extractions,
		}
	}

	gems := make(map[string]*Gem, len(snapshot.Gems))
	for gemID, savedGem := range snapshot.Gems {
		gems[gemID] = &Gem{
			GemID:   savedGem.GemID,
			Kind:    savedGem.Kind,
			BoundTo: savedGem.BoundTo,
			Damaged: savedGem.Damaged,
		}
	}

	operations := make(map[string]OpResult, len(snapshot.Operations))
	for opNo, result := range snapshot.Operations {
		operations[opNo] = result
	}

	a.mu.Lock()
	a.cfg = snapshot.Config
	a.equipments = equipments
	a.gems = gems
	a.operations = operations
	a.mu.Unlock()
	return nil
}
