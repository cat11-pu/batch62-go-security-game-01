package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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
	v.mu.Lock()
	defer v.mu.Unlock()

	if strings.TrimSpace(spec.ModuleID) == "" ||
		spec.MaxIntegrity <= 0 ||
		spec.DisableAt < 0 ||
		spec.DisableAt >= spec.MaxIntegrity ||
		spec.CrewSeat < -1 {
		return ErrInvalidModule
	}
	if _, exists := v.moduleIndex[spec.ModuleID]; exists {
		return ErrModuleExists
	}
	if v.cfg.MaxModules > 0 && len(v.modules) >= v.cfg.MaxModules {
		return ErrModuleBudget
	}
	record := &moduleRecord{
		Spec:       spec,
		Integrity:  spec.MaxIntegrity,
		Definition: len(v.modules),
	}
	v.modules = append(v.modules, record)
	v.moduleIndex[spec.ModuleID] = record
	return nil
}

// AddCrew registers one crew member in one seat.
func (v *VehicleModuleDamage) AddCrew(spec CrewSpec) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	if strings.TrimSpace(spec.CrewID) == "" || spec.Seat < 0 || spec.Health <= 0 {
		return ErrInvalidCrew
	}
	if _, exists := v.crewIndex[spec.CrewID]; exists {
		return ErrCrewExists
	}
	if _, occupied := v.seatCrew[spec.Seat]; occupied {
		return ErrSeatOccupied
	}
	if v.cfg.MaxCrew > 0 && len(v.crew) >= v.cfg.MaxCrew {
		return ErrCrewBudget
	}
	record := &crewRecord{Spec: spec, Health: spec.Health}
	v.crew = append(v.crew, record)
	v.crewIndex[spec.CrewID] = record
	v.seatCrew[spec.Seat] = record
	return nil
}

// ApplyHit settles one hit.
func (v *VehicleModuleDamage) ApplyHit(hit Hit, frame int64) (HitResult, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if err := validateHit(hit); err != nil {
		return HitResult{}, err
	}
	module, ok := v.moduleIndex[hit.ModuleID]
	if !ok {
		return HitResult{}, ErrModuleNotFound
	}
	v.advanceFrameLocked(frame)
	return v.settleHitLocked(hit, module), nil
}

// ApplyVolley settles a group of hits in module definition order.
func (v *VehicleModuleDamage) ApplyVolley(hits []Hit, frame int64) (VolleyResult, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	ordered := make([]Hit, len(hits))
	copy(ordered, hits)
	for _, hit := range ordered {
		if err := validateHit(hit); err != nil {
			return VolleyResult{}, err
		}
		if _, ok := v.moduleIndex[hit.ModuleID]; !ok {
			return VolleyResult{}, ErrModuleNotFound
		}
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		left := v.moduleIndex[ordered[i].ModuleID]
		right := v.moduleIndex[ordered[j].ModuleID]
		if left.Definition != right.Definition {
			return left.Definition < right.Definition
		}
		return ordered[i].HitID < ordered[j].HitID
	})

	v.advanceFrameLocked(frame)
	results := make([]HitResult, 0, len(ordered))
	for _, hit := range ordered {
		module := v.moduleIndex[hit.ModuleID]
		results = append(results, v.settleHitLocked(hit, module))
	}
	return VolleyResult{Results: results, Wrecked: v.wrecked}, nil
}

func validateHit(hit Hit) error {
	if strings.TrimSpace(hit.HitID) == "" {
		return ErrInvalidHit
	}
	if hit.Damage < 0 || hit.Penetration < 0 {
		return ErrInvalidHit
	}
	if hit.Damage == 0 && hit.Penetration == 0 {
		return ErrInvalidHit
	}
	return nil
}

// advanceFrameLocked keeps the global frame watermark monotonic.
func (v *VehicleModuleDamage) advanceFrameLocked(frame int64) {
	if frame > v.lastFrame {
		v.lastFrame = frame
	}
}

// settleHitLocked applies one validated hit. The caller holds the mutex and
// has already resolved the target module.
func (v *VehicleModuleDamage) settleHitLocked(hit Hit, module *moduleRecord) HitResult {
	if v.processed[hit.HitID] {
		return HitResult{
			HitID:     hit.HitID,
			ModuleID:  hit.ModuleID,
			Duplicate: true,
			Integrity: module.Integrity,
			Disabled:  module.Disabled,
			Wrecked:   v.wrecked,
		}
	}

	v.processed[hit.HitID] = true
	v.stats.Hits++

	// A fresh hit voids accumulated repair progress on this module, while the
	// integrity already restored by earlier repairs is never rolled back.
	module.RepairProgress = 0
	module.Repairing = false

	module.Integrity -= hit.Damage
	if module.Integrity < 0 {
		module.Integrity = 0
	}
	module.Disabled = module.Integrity <= module.Spec.DisableAt

	crewDamage := 0
	var incapacitated []string
	if hit.Penetration > 0 && module.Spec.CrewSeat >= 0 {
		if crew := v.seatCrew[module.Spec.CrewSeat]; crew != nil && !crew.Incapacitated {
			crew.Health -= hit.Penetration
			if crew.Health < 0 {
				crew.Health = 0
			}
			crewDamage = hit.Penetration
			if crew.Health == 0 {
				crew.Incapacitated = true
				delete(v.seatCrew, module.Spec.CrewSeat)
				incapacitated = []string{crew.Spec.CrewID}
			}
		}
	}

	if !v.wrecked && v.allModulesDisabledLocked() {
		v.wrecked = true
	}

	return HitResult{
		HitID:         hit.HitID,
		ModuleID:      hit.ModuleID,
		Duplicate:     false,
		Integrity:     module.Integrity,
		Disabled:      module.Disabled,
		CrewDamage:    crewDamage,
		Incapacitated: incapacitated,
		Wrecked:       v.wrecked,
	}
}

func (v *VehicleModuleDamage) allModulesDisabledLocked() bool {
	if len(v.modules) == 0 {
		return false
	}
	for _, module := range v.modules {
		if !module.Disabled {
			return false
		}
	}
	return true
}

func moduleStateName(module *moduleRecord) string {
	if module.Integrity >= module.Spec.MaxIntegrity {
		return "intact"
	}
	if module.Disabled {
		return "disabled"
	}
	return "damaged"
}

func (v *VehicleModuleDamage) beginRepairFrameLocked(frame int64) {
	if frame != v.repairFrame {
		v.repairFrame = frame
		v.repairBudgetUsed = 0
		v.repairsThisFrame = 0
	}
}

// applyRepairLocked commits an already bounded restoration and updates all
// repair counters and module state.
func (v *VehicleModuleDamage) applyRepairLocked(module *moduleRecord, restored int, frame int64) RepairResult {
	module.Integrity += restored
	if module.Integrity > module.Spec.MaxIntegrity {
		module.Integrity = module.Spec.MaxIntegrity
	}
	module.RepairProgress += restored
	if module.Integrity >= module.Spec.MaxIntegrity {
		module.Integrity = module.Spec.MaxIntegrity
		module.Repairing = false
		module.RepairProgress = 0
	} else {
		module.Repairing = true
	}
	module.Disabled = module.Integrity <= module.Spec.DisableAt

	v.repairBudgetUsed += restored
	v.repairsThisFrame++
	v.stats.Repairs++

	return RepairResult{
		ModuleID:  module.Spec.ModuleID,
		Restored:  restored,
		Integrity: module.Integrity,
		State:     moduleStateName(module),
		Frame:     frame,
	}
}

// Repair restores part of one module within the current frame budget.
func (v *VehicleModuleDamage) Repair(moduleID string, amount int, frame int64) (RepairResult, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if frame < v.lastFrame {
		return RepairResult{}, ErrFrameOrder
	}
	v.advanceFrameLocked(frame)

	module, ok := v.moduleIndex[moduleID]
	if !ok {
		return RepairResult{}, ErrModuleNotFound
	}
	if v.wrecked {
		return RepairResult{}, ErrWrecked
	}
	if amount <= 0 {
		return RepairResult{}, ErrInvalidRepair
	}
	gap := module.Spec.MaxIntegrity - module.Integrity
	if gap <= 0 {
		return RepairResult{}, ErrModuleIntact
	}

	v.beginRepairFrameLocked(frame)
	if v.cfg.MaxRepairsPerFrame > 0 && v.repairsThisFrame >= v.cfg.MaxRepairsPerFrame {
		return RepairResult{}, ErrRepairBudget
	}
	restored := amount
	if restored > gap {
		restored = gap
	}
	if v.cfg.RepairBudgetPerFrame > 0 && v.repairBudgetUsed+restored > v.cfg.RepairBudgetPerFrame {
		return RepairResult{}, ErrRepairBudget
	}

	return v.applyRepairLocked(module, restored, frame), nil
}

// RepairCycle repairs damaged modules in definition order until the frame
// budget is used up.
func (v *VehicleModuleDamage) RepairCycle(frame int64) ([]RepairResult, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if frame < v.lastFrame {
		return nil, ErrFrameOrder
	}
	v.advanceFrameLocked(frame)

	if v.wrecked {
		return nil, ErrWrecked
	}

	v.beginRepairFrameLocked(frame)
	results := make([]RepairResult, 0)
	for _, module := range v.modules {
		if v.cfg.MaxRepairsPerFrame > 0 && v.repairsThisFrame >= v.cfg.MaxRepairsPerFrame {
			break
		}
		gap := module.Spec.MaxIntegrity - module.Integrity
		if gap <= 0 {
			continue
		}
		if v.cfg.RepairBudgetPerFrame > 0 && v.repairBudgetUsed >= v.cfg.RepairBudgetPerFrame {
			break
		}
		restored := gap
		if v.cfg.RepairBudgetPerFrame > 0 {
			remaining := v.cfg.RepairBudgetPerFrame - v.repairBudgetUsed
			if restored > remaining {
				restored = remaining
			}
		}
		if restored <= 0 {
			break
		}
		results = append(results, v.applyRepairLocked(module, restored, frame))
	}
	return results, nil
}

// ModuleState returns one module state.
func (v *VehicleModuleDamage) ModuleState(moduleID string) (ModuleState, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	module, ok := v.moduleIndex[moduleID]
	if !ok {
		return ModuleState{}, false
	}
	return ModuleState{
		ModuleID:        module.Spec.ModuleID,
		Kind:            module.Spec.Kind,
		Integrity:       module.Integrity,
		State:           moduleStateName(module),
		RepairProgress:  module.RepairProgress,
		DefinitionIndex: module.Definition,
	}, true
}

// CrewState returns one crew member state.
func (v *VehicleModuleDamage) CrewState(crewID string) (CrewState, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	crew, ok := v.crewIndex[crewID]
	if !ok {
		return CrewState{}, false
	}
	return CrewState{
		CrewID:        crew.Spec.CrewID,
		Seat:          crew.Spec.Seat,
		Health:        crew.Health,
		Incapacitated: crew.Incapacitated,
	}, true
}

// Vehicle returns modules, crew and the wreck flag.
func (v *VehicleModuleDamage) Vehicle() VehicleState {
	v.mu.Lock()
	defer v.mu.Unlock()
	state := VehicleState{
		Modules: make([]ModuleState, 0, len(v.modules)),
		Crew:    make([]CrewState, 0, len(v.crew)),
		Wrecked: v.wrecked,
	}
	for _, module := range v.modules {
		state.Modules = append(state.Modules, ModuleState{
			ModuleID:        module.Spec.ModuleID,
			Kind:            module.Spec.Kind,
			Integrity:       module.Integrity,
			State:           moduleStateName(module),
			RepairProgress:  module.RepairProgress,
			DefinitionIndex: module.Definition,
		})
	}
	for _, crew := range v.crew {
		state.Crew = append(state.Crew, CrewState{
			CrewID:        crew.Spec.CrewID,
			Seat:          crew.Spec.Seat,
			Health:        crew.Health,
			Incapacitated: crew.Incapacitated,
		})
	}
	return state
}

// functionKinds maps vehicle function names to the module kinds that back
// them. A disabled module only removes the functions it backs; an unrelated
// function such as steering stays available after a mobility module fails.
var functionKinds = map[string][]string{
	"fire":       {"weapon", "gun", "cannon"},
	"shoot":      {"weapon", "gun", "cannon"},
	"attack":     {"weapon"},
	"accelerate": {"mobility", "engine", "drive"},
	"accel":      {"mobility", "engine"},
	"drive":      {"mobility", "engine"},
	"move":       {"mobility", "engine"},
	"steer":      {"steering", "steer", "wheel", "controls"},
	"steering":   {"steering", "steer", "wheel", "controls"},
}

// steeringKinds are the module kinds that can explicitly back steering. When
// no such module is registered, steering is treated as a baseline capability
// that a failed mobility module cannot remove.
var steeringKinds = map[string]bool{
	"steering": true,
	"steer":    true,
	"wheel":    true,
	"controls": true,
}

// FunctionActive reports whether one vehicle function is still available.
func (v *VehicleModuleDamage) FunctionActive(function string) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.wrecked {
		return false
	}

	kinds, known := functionKinds[function]
	if !known {
		kinds = []string{function}
	}

	hasBackingModule := false
	for _, kind := range kinds {
		for _, module := range v.modules {
			if module.Spec.Kind != kind {
				continue
			}
			hasBackingModule = true
			if !module.Disabled {
				return true
			}
		}
	}

	if (function == "steer" || function == "steering") && !hasBackingModule {
		return true
	}
	return false
}

// Stats reports module, crew and settlement counters.
func (v *VehicleModuleDamage) Stats() VehicleStats {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.currentStatsLocked()
}

func (v *VehicleModuleDamage) currentStatsLocked() VehicleStats {
	disabled := 0
	for _, module := range v.modules {
		if module.Disabled {
			disabled++
		}
	}
	incapacitated := 0
	for _, crew := range v.crew {
		if crew.Incapacitated {
			incapacitated++
		}
	}
	return VehicleStats{
		Modules:       len(v.modules),
		Disabled:      disabled,
		Crew:          len(v.crew),
		Incapacitated: incapacitated,
		Hits:          v.stats.Hits,
		Repairs:       v.stats.Repairs,
		Wrecked:       v.wrecked,
	}
}

// Snapshot exports modules, crew, processed hits and frame counters.
func (v *VehicleModuleDamage) Snapshot() ([]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	snapshot := vehicleSnapshot{
		Modules:          make([]moduleSnapshot, 0, len(v.modules)),
		Crew:             make([]crewSnapshot, 0, len(v.crew)),
		Processed:        make([]string, 0, len(v.processed)),
		Wrecked:          v.wrecked,
		LastFrame:        v.lastFrame,
		RepairFrame:      v.repairFrame,
		RepairBudgetUsed: v.repairBudgetUsed,
		RepairsThisFrame: v.repairsThisFrame,
		Stats:            v.currentStatsLocked(),
	}
	for _, module := range v.modules {
		snapshot.Modules = append(snapshot.Modules, moduleSnapshot{
			Spec:           module.Spec,
			Integrity:      module.Integrity,
			Disabled:       module.Disabled,
			Repairing:      module.Repairing,
			RepairProgress: module.RepairProgress,
			Definition:     module.Definition,
		})
	}
	for _, crew := range v.crew {
		snapshot.Crew = append(snapshot.Crew, crewSnapshot{
			Spec:          crew.Spec,
			Health:        crew.Health,
			Incapacitated: crew.Incapacitated,
		})
	}
	for hitID := range v.processed {
		snapshot.Processed = append(snapshot.Processed, hitID)
	}
	sort.Strings(snapshot.Processed)

	return json.Marshal(snapshot)
}

// Restore replaces the whole vehicle state from a snapshot.
func (v *VehicleModuleDamage) Restore(data []byte) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snapshot vehicleSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if err := validateVehicleSnapshot(&snapshot); err != nil {
		return ErrBadSnapshot
	}

	// Build the replacement state entirely before touching the live fields so
	// a malformed payload leaves the current vehicle unchanged.
	modules := make([]*moduleRecord, 0, len(snapshot.Modules))
	moduleIndex := make(map[string]*moduleRecord, len(snapshot.Modules))
	for _, stored := range snapshot.Modules {
		record := &moduleRecord{
			Spec:           stored.Spec,
			Integrity:      stored.Integrity,
			Disabled:       stored.Integrity <= stored.Spec.DisableAt,
			Repairing:      stored.Repairing,
			RepairProgress: stored.RepairProgress,
			Definition:     stored.Definition,
		}
		if record.Disabled != stored.Disabled {
			record.Disabled = stored.Disabled
		}
		modules = append(modules, record)
		moduleIndex[record.Spec.ModuleID] = record
	}

	crew := make([]*crewRecord, 0, len(snapshot.Crew))
	crewIndex := make(map[string]*crewRecord, len(snapshot.Crew))
	seatCrew := make(map[int]*crewRecord, len(snapshot.Crew))
	for _, stored := range snapshot.Crew {
		record := &crewRecord{
			Spec:          stored.Spec,
			Health:        stored.Health,
			Incapacitated: stored.Incapacitated || stored.Health <= 0,
		}
		if record.Health <= 0 {
			record.Health = 0
			record.Incapacitated = true
		}
		crew = append(crew, record)
		crewIndex[record.Spec.CrewID] = record
		if !record.Incapacitated {
			seatCrew[record.Spec.Seat] = record
		}
	}

	processed := make(map[string]bool, len(snapshot.Processed))
	for _, hitID := range snapshot.Processed {
		if hitID != "" {
			processed[hitID] = true
		}
	}

	v.modules = modules
	v.moduleIndex = moduleIndex
	v.crew = crew
	v.crewIndex = crewIndex
	v.seatCrew = seatCrew
	v.processed = processed
	v.wrecked = snapshot.Wrecked
	v.lastFrame = snapshot.LastFrame
	v.repairFrame = snapshot.RepairFrame
	v.repairBudgetUsed = snapshot.RepairBudgetUsed
	v.repairsThisFrame = snapshot.RepairsThisFrame
	v.stats = VehicleStats{Hits: snapshot.Stats.Hits, Repairs: snapshot.Stats.Repairs}
	return nil
}

func validateVehicleSnapshot(snapshot *vehicleSnapshot) error {
	moduleIDs := make(map[string]bool, len(snapshot.Modules))
	for _, stored := range snapshot.Modules {
		if strings.TrimSpace(stored.Spec.ModuleID) == "" || moduleIDs[stored.Spec.ModuleID] {
			return ErrBadSnapshot
		}
		moduleIDs[stored.Spec.ModuleID] = true
		if stored.Spec.MaxIntegrity <= 0 ||
			stored.Spec.DisableAt < 0 ||
			stored.Spec.DisableAt >= stored.Spec.MaxIntegrity ||
			stored.Spec.CrewSeat < -1 {
			return ErrBadSnapshot
		}
		if stored.Integrity < 0 || stored.Integrity > stored.Spec.MaxIntegrity ||
			stored.RepairProgress < 0 || stored.RepairProgress > stored.Spec.MaxIntegrity ||
			stored.Definition < 0 {
			return ErrBadSnapshot
		}
	}
	crewIDs := make(map[string]bool, len(snapshot.Crew))
	for _, stored := range snapshot.Crew {
		if strings.TrimSpace(stored.Spec.CrewID) == "" || crewIDs[stored.Spec.CrewID] {
			return ErrBadSnapshot
		}
		crewIDs[stored.Spec.CrewID] = true
		if stored.Spec.Seat < 0 || stored.Spec.Health <= 0 {
			return ErrBadSnapshot
		}
		if stored.Health < 0 || stored.Health > stored.Spec.Health {
			return ErrBadSnapshot
		}
	}
	return nil
}
