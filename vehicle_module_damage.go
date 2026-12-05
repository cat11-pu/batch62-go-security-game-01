package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering modules and crew and while resolving
// damage and repair.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrInvalidModule  = errors.New("invalid module")
	ErrModuleExists   = errors.New("module already exists")
	ErrModuleBudget   = errors.New("module budget exhausted")
	ErrModuleNotFound = errors.New("module not found")
	ErrInvalidCrew    = errors.New("invalid crew member")
	ErrCrewExists     = errors.New("crew member already exists")
	ErrSeatOccupied   = errors.New("crew seat already occupied")
	ErrCrewBudget     = errors.New("crew budget exhausted")
	ErrInvalidHit     = errors.New("invalid hit")
	ErrInvalidRepair  = errors.New("invalid repair")
	ErrModuleIntact   = errors.New("module is already intact")
	ErrRepairBudget   = errors.New("repair budget exhausted")
	ErrWrecked        = errors.New("vehicle is wrecked")
	ErrFrameOrder     = errors.New("frame order violation")
	ErrBadSnapshot    = errors.New("malformed vehicle snapshot")
)

// VehicleConfig carries the bounds enforced by the damage model. A
// non-positive limit means that the corresponding bound is not enforced.
type VehicleConfig struct {
	RepairBudgetPerFrame int
	MaxRepairsPerFrame   int
	MaxModules           int
	MaxCrew              int
}

// ModuleSpec describes one independently damageable vehicle module.
type ModuleSpec struct {
	ModuleID     string
	Kind         string
	MaxIntegrity int
	DisableAt    int
	CrewSeat     int
}

// CrewSpec describes one crew member and the seat occupied.
type CrewSpec struct {
	CrewID string
	Seat   int
	Health int
}

// Hit is one incoming damage event.
type Hit struct {
	HitID       string
	ModuleID    string
	Damage      int
	Penetration int
}

// HitResult is the settlement of one hit.
type HitResult struct {
	HitID         string
	ModuleID      string
	Duplicate     bool
	Integrity     int
	Disabled      bool
	CrewDamage    int
	Incapacitated []string
	Wrecked       bool
}

// VolleyResult is the settlement of a group of hits.
type VolleyResult struct {
	Results []HitResult
	Wrecked bool
}

// RepairResult is the settlement of one repair action.
type RepairResult struct {
	ModuleID  string
	Restored  int
	Integrity int
	State     string
	Frame     int64
}

// ModuleState is the externally visible state of one module.
type ModuleState struct {
	ModuleID        string
	Kind            string
	Integrity       int
	State           string
	RepairProgress  int
	DefinitionIndex int
}

// CrewState is the externally visible state of one crew member.
type CrewState struct {
	CrewID        string
	Seat          int
	Health        int
	Incapacitated bool
}

// VehicleState is the whole vehicle snapshot exposed for inspection.
type VehicleState struct {
	Modules []ModuleState
	Crew    []CrewState
	Wrecked bool
}

// VehicleStats reports module, crew and settlement counters.
type VehicleStats struct {
	Modules       int
	Disabled      int
	Crew          int
	Incapacitated int
	Hits          int
	Repairs       int
	Wrecked       bool
}

type moduleRecord struct {
	Spec           ModuleSpec
	Integrity      int
	Disabled       bool
	Repairing      bool
	RepairProgress int
	Definition     int
}

type crewRecord struct {
	Spec          CrewSpec
	Health        int
	Incapacitated bool
}

type moduleSnapshot struct {
	Spec           ModuleSpec `json:"spec"`
	Integrity      int        `json:"integrity"`
	Disabled       bool       `json:"disabled"`
	Repairing      bool       `json:"repairing"`
	RepairProgress int        `json:"repair_progress"`
	Definition     int        `json:"definition"`
}

type crewSnapshot struct {
	Spec          CrewSpec `json:"spec"`
	Health        int      `json:"health"`
	Incapacitated bool     `json:"incapacitated"`
}

type vehicleSnapshot struct {
	Modules          []moduleSnapshot `json:"modules"`
	Crew             []crewSnapshot   `json:"crew"`
	Processed        []string         `json:"processed"`
	Wrecked          bool             `json:"wrecked"`
	LastFrame        int64            `json:"last_frame"`
	RepairFrame      int64            `json:"repair_frame"`
	RepairBudgetUsed int              `json:"repair_budget_used"`
	RepairsThisFrame int              `json:"repairs_this_frame"`
	Stats            VehicleStats     `json:"stats"`
}

// VehicleModuleDamage owns the module graph, crew seats and the per-frame
// damage and repair state of one vehicle.
type VehicleModuleDamage struct {
	cfg              VehicleConfig
	mu               sync.Mutex
	modules          []*moduleRecord
	moduleIndex      map[string]*moduleRecord
	crew             []*crewRecord
	crewIndex        map[string]*crewRecord
	seatCrew         map[int]*crewRecord
	processed        map[string]bool
	wrecked          bool
	lastFrame        int64
	repairFrame      int64
	repairBudgetUsed int
	repairsThisFrame int
	stats            VehicleStats
}

// NewVehicleModuleDamage builds an empty vehicle with the given bounds.
func NewVehicleModuleDamage(cfg VehicleConfig) *VehicleModuleDamage {
	return &VehicleModuleDamage{
		cfg:         cfg,
		moduleIndex: make(map[string]*moduleRecord),
		crewIndex:   make(map[string]*crewRecord),
		seatCrew:    make(map[int]*crewRecord),
		processed:   make(map[string]bool),
	}
}

// Config returns the bounds the model was built with.
func (v *VehicleModuleDamage) Config() VehicleConfig {
	return v.cfg
}

// AddModule registers one independently damageable module.
func (v *VehicleModuleDamage) AddModule(spec ModuleSpec) error {
	return errNotImplemented
}

// AddCrew registers one crew member in one seat.
func (v *VehicleModuleDamage) AddCrew(spec CrewSpec) error {
	return errNotImplemented
}

// ApplyHit settles one hit.
func (v *VehicleModuleDamage) ApplyHit(hit Hit, frame int64) (HitResult, error) {
	return HitResult{}, errNotImplemented
}

// ApplyVolley settles a group of hits in module definition order.
func (v *VehicleModuleDamage) ApplyVolley(hits []Hit, frame int64) (VolleyResult, error) {
	return VolleyResult{}, errNotImplemented
}

// Repair restores part of one module within the current frame budget.
func (v *VehicleModuleDamage) Repair(moduleID string, amount int, frame int64) (RepairResult, error) {
	return RepairResult{}, errNotImplemented
}

// RepairCycle repairs damaged modules in definition order until the frame
// budget is used up.
func (v *VehicleModuleDamage) RepairCycle(frame int64) ([]RepairResult, error) {
	return nil, errNotImplemented
}

// ModuleState returns one module state.
func (v *VehicleModuleDamage) ModuleState(moduleID string) (ModuleState, bool) {
	return ModuleState{}, false
}

// CrewState returns one crew member state.
func (v *VehicleModuleDamage) CrewState(crewID string) (CrewState, bool) {
	return CrewState{}, false
}

// Vehicle returns modules, crew and the wreck flag.
func (v *VehicleModuleDamage) Vehicle() VehicleState {
	return VehicleState{}
}

// FunctionActive reports whether one vehicle function is still available.
func (v *VehicleModuleDamage) FunctionActive(function string) bool {
	return false
}

// Stats reports module, crew and settlement counters.
func (v *VehicleModuleDamage) Stats() VehicleStats {
	return VehicleStats{}
}

// Snapshot exports modules, crew, processed hits and frame counters.
func (v *VehicleModuleDamage) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole vehicle state from a snapshot.
func (v *VehicleModuleDamage) Restore(data []byte) error {
	return errNotImplemented
}
