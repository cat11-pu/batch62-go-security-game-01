package task

import (
	"errors"
	"testing"

	impl "gsb/batch62-go-game-dev-19"
)

func newVehicle(budget, maxRepairs int) *impl.VehicleModuleDamage {
	return impl.NewVehicleModuleDamage(impl.VehicleConfig{
		RepairBudgetPerFrame: budget,
		MaxRepairsPerFrame:   maxRepairs,
		MaxModules:           8,
		MaxCrew:              4,
	})
}

func mustModule(t *testing.T, v *impl.VehicleModuleDamage, spec impl.ModuleSpec) {
	t.Helper()
	if err := v.AddModule(spec); err != nil {
		t.Fatalf("AddModule(%q) failed: %v", spec.ModuleID, err)
	}
}

func mustCrew(t *testing.T, v *impl.VehicleModuleDamage, spec impl.CrewSpec) {
	t.Helper()
	if err := v.AddCrew(spec); err != nil {
		t.Fatalf("AddCrew(%q) failed: %v", spec.CrewID, err)
	}
}

func mustHit(t *testing.T, v *impl.VehicleModuleDamage, hit impl.Hit, frame int64) impl.HitResult {
	t.Helper()
	result, err := v.ApplyHit(hit, frame)
	if err != nil {
		t.Fatalf("ApplyHit(%q) failed: %v", hit.HitID, err)
	}
	return result
}

func TestAddModuleValidatesAndRejectsDuplicates(t *testing.T) {
	v := newVehicle(5, 5)
	if err := v.AddModule(impl.ModuleSpec{ModuleID: " ", MaxIntegrity: 10}); !errors.Is(err, impl.ErrInvalidModule) {
		t.Fatalf("blank module error = %v, want ErrInvalidModule", err)
	}
	if err := v.AddModule(impl.ModuleSpec{ModuleID: "module-a", MaxIntegrity: 0}); !errors.Is(err, impl.ErrInvalidModule) {
		t.Fatalf("zero integrity error = %v, want ErrInvalidModule", err)
	}
	if err := v.AddModule(impl.ModuleSpec{ModuleID: "module-a", MaxIntegrity: 10, DisableAt: 10}); !errors.Is(err, impl.ErrInvalidModule) {
		t.Fatalf("disable at max error = %v, want ErrInvalidModule", err)
	}
	mustModule(t, v, impl.ModuleSpec{ModuleID: "module-a", Kind: "weapon", MaxIntegrity: 10, DisableAt: 2})
	if err := v.AddModule(impl.ModuleSpec{ModuleID: "module-a", Kind: "weapon", MaxIntegrity: 10, DisableAt: 2}); !errors.Is(err, impl.ErrModuleExists) {
		t.Fatalf("duplicate module error = %v, want ErrModuleExists", err)
	}
	state, ok := v.ModuleState("module-a")
	if !ok || state.Integrity != 10 || state.State != "intact" || state.DefinitionIndex != 0 {
		t.Fatalf("module state = %+v/%v, want a fresh intact module", state, ok)
	}

	limited := impl.NewVehicleModuleDamage(impl.VehicleConfig{MaxModules: 1})
	mustModule(t, limited, impl.ModuleSpec{ModuleID: "module-a", MaxIntegrity: 10})
	if err := limited.AddModule(impl.ModuleSpec{ModuleID: "module-b", MaxIntegrity: 10}); !errors.Is(err, impl.ErrModuleBudget) {
		t.Fatalf("module budget error = %v, want ErrModuleBudget", err)
	}
}

func TestAddCrewValidatesAndRejectsDuplicates(t *testing.T) {
	v := newVehicle(5, 5)
	if err := v.AddCrew(impl.CrewSpec{CrewID: " ", Seat: 0, Health: 10}); !errors.Is(err, impl.ErrInvalidCrew) {
		t.Fatalf("blank crew error = %v, want ErrInvalidCrew", err)
	}
	if err := v.AddCrew(impl.CrewSpec{CrewID: "crew-a", Seat: 0, Health: 0}); !errors.Is(err, impl.ErrInvalidCrew) {
		t.Fatalf("zero health error = %v, want ErrInvalidCrew", err)
	}
	if err := v.AddCrew(impl.CrewSpec{CrewID: "crew-a", Seat: -1, Health: 10}); !errors.Is(err, impl.ErrInvalidCrew) {
		t.Fatalf("negative seat error = %v, want ErrInvalidCrew", err)
	}
	mustCrew(t, v, impl.CrewSpec{CrewID: "crew-a", Seat: 0, Health: 10})
	if err := v.AddCrew(impl.CrewSpec{CrewID: "crew-a", Seat: 1, Health: 10}); !errors.Is(err, impl.ErrCrewExists) {
		t.Fatalf("duplicate crew error = %v, want ErrCrewExists", err)
	}
	if err := v.AddCrew(impl.CrewSpec{CrewID: "crew-b", Seat: 0, Health: 10}); !errors.Is(err, impl.ErrSeatOccupied) {
		t.Fatalf("duplicate seat error = %v, want ErrSeatOccupied", err)
	}

	limited := impl.NewVehicleModuleDamage(impl.VehicleConfig{MaxCrew: 1})
	mustCrew(t, limited, impl.CrewSpec{CrewID: "crew-a", Seat: 0, Health: 10})
	if err := limited.AddCrew(impl.CrewSpec{CrewID: "crew-b", Seat: 1, Health: 10}); !errors.Is(err, impl.ErrCrewBudget) {
		t.Fatalf("crew budget error = %v, want ErrCrewBudget", err)
	}
}

func TestApplyHitDamagesAndDisablesModule(t *testing.T) {
	v := newVehicle(5, 5)
	mustModule(t, v, impl.ModuleSpec{ModuleID: "module-gun", Kind: "weapon", MaxIntegrity: 10, DisableAt: 3})
	mustModule(t, v, impl.ModuleSpec{ModuleID: "module-frame", Kind: "armor", MaxIntegrity: 10, DisableAt: 1})
	result := mustHit(t, v, impl.Hit{HitID: "hit-1", ModuleID: "module-gun", Damage: 8}, 10)
	if result.Integrity != 2 || !result.Disabled || result.Wrecked {
		t.Fatalf("hit result = %+v, want a disabled gun and an intact vehicle", result)
	}
	state, _ := v.ModuleState("module-gun")
	if state.State != "disabled" || state.Integrity != 2 {
		t.Fatalf("gun state = %+v, want disabled at integrity 2", state)
	}
	if v.FunctionActive("fire") {
		t.Fatal("fire still reported active with a disabled weapon module")
	}
	if stats := v.Stats(); stats.Disabled != 1 || stats.Hits != 1 {
		t.Fatalf("stats = %+v, want one disabled module and one hit", stats)
	}
}

func TestApplyHitIsIdempotentByHitID(t *testing.T) {
	v := newVehicle(5, 5)
	mustModule(t, v, impl.ModuleSpec{ModuleID: "module-gun", Kind: "weapon", MaxIntegrity: 10, DisableAt: 1})
	mustHit(t, v, impl.Hit{HitID: "hit-1", ModuleID: "module-gun", Damage: 1}, 10)
	again := mustHit(t, v, impl.Hit{HitID: "hit-1", ModuleID: "module-gun", Damage: 1}, 11)
	if !again.Duplicate || again.Integrity != 9 {
		t.Fatalf("duplicate hit result = %+v, want duplicate at integrity 9", again)
	}
	if stats := v.Stats(); stats.Hits != 1 {
		t.Fatalf("hits = %d, want 1 after a duplicate", stats.Hits)
	}
	state, _ := v.ModuleState("module-gun")
	if state.Integrity != 9 {
		t.Fatalf("integrity = %d, want 9 after a duplicate", state.Integrity)
	}
}

func TestApplyVolleySettlesInDefinitionOrder(t *testing.T) {
	v := newVehicle(5, 5)
	mustModule(t, v, impl.ModuleSpec{ModuleID: "module-a", Kind: "weapon", MaxIntegrity: 10, DisableAt: 0})
	mustModule(t, v, impl.ModuleSpec{ModuleID: "module-b", Kind: "armor", MaxIntegrity: 10, DisableAt: 0})
	volley, err := v.ApplyVolley([]impl.Hit{
		{HitID: "hit-b", ModuleID: "module-b", Damage: 1},
		{HitID: "hit-a", ModuleID: "module-a", Damage: 1},
	}, 10)
	if err != nil {
		t.Fatalf("ApplyVolley failed: %v", err)
	}
	if len(volley.Results) != 2 {
		t.Fatalf("results = %d, want 2", len(volley.Results))
	}
	if volley.Results[0].ModuleID != "module-a" || volley.Results[1].ModuleID != "module-b" {
		t.Fatalf("result order = %q/%q, want module-a then module-b", volley.Results[0].ModuleID, volley.Results[1].ModuleID)
	}
	if stats := v.Stats(); stats.Hits != 2 {
		t.Fatalf("hits = %d, want 2", stats.Hits)
	}
}

func TestVehicleWrecksOnlyWhenAllModulesDisabled(t *testing.T) {
	v := newVehicle(5, 5)
	mustModule(t, v, impl.ModuleSpec{ModuleID: "module-engine", Kind: "mobility", MaxIntegrity: 10, DisableAt: 0})
	mustModule(t, v, impl.ModuleSpec{ModuleID: "module-gun", Kind: "weapon", MaxIntegrity: 10, DisableAt: 0})
	if result := mustHit(t, v, impl.Hit{HitID: "hit-engine", ModuleID: "module-engine", Damage: 10}, 10); result.Wrecked {
		t.Fatal("vehicle wrecked with one module still intact")
	}
	if v.FunctionActive("accelerate") {
		t.Fatal("acceleration still reported active with a disabled mobility module")
	}
	if !v.FunctionActive("fire") {
		t.Fatal("fire reported inactive with an intact weapon module")
	}
	result := mustHit(t, v, impl.Hit{HitID: "hit-gun", ModuleID: "module-gun", Damage: 10}, 11)
	if !result.Wrecked {
		t.Fatalf("final hit = %+v, want the vehicle wrecked", result)
	}
	if _, err := v.Repair("module-gun", 1, 12); !errors.Is(err, impl.ErrWrecked) {
		t.Fatalf("repair on wreck error = %v, want ErrWrecked", err)
	}
	if !v.Vehicle().Wrecked {
		t.Fatal("vehicle state does not report the wreck")
	}
}

func TestPenetrationDamagesCrewAtModuleSeat(t *testing.T) {
	v := newVehicle(5, 5)
	mustModule(t, v, impl.ModuleSpec{ModuleID: "module-body", Kind: "armor", MaxIntegrity: 10, DisableAt: 0, CrewSeat: 1})
	mustCrew(t, v, impl.CrewSpec{CrewID: "crew-driver", Seat: 1, Health: 10})
	result := mustHit(t, v, impl.Hit{HitID: "hit-1", ModuleID: "module-body", Damage: 1, Penetration: 4}, 10)
	if result.Integrity != 9 || result.CrewDamage != 4 || len(result.Incapacitated) != 0 {
		t.Fatalf("hit result = %+v, want one module damage and four crew damage", result)
	}
	crew, ok := v.CrewState("crew-driver")
	if !ok || crew.Health != 6 || crew.Incapacitated {
		t.Fatalf("crew state = %+v/%v, want health 6 and active", crew, ok)
	}
}

func TestRepairRestoresWithinBudget(t *testing.T) {
	v := newVehicle(5, 5)
	mustModule(t, v, impl.ModuleSpec{ModuleID: "module-a", Kind: "weapon", MaxIntegrity: 10, DisableAt: 3})
	mustHit(t, v, impl.Hit{HitID: "hit-1", ModuleID: "module-a", Damage: 5}, 10)
	first, err := v.Repair("module-a", 3, 10)
	if err != nil {
		t.Fatalf("first repair failed: %v", err)
	}
	if first.Restored != 3 || first.Integrity != 8 || first.State != "damaged" {
		t.Fatalf("first repair = %+v, want three points restored to integrity 8", first)
	}
	second, err := v.Repair("module-a", 3, 10)
	if err != nil {
		t.Fatalf("second repair failed: %v", err)
	}
	if second.Restored != 2 || second.Integrity != 10 || second.State != "intact" {
		t.Fatalf("second repair = %+v, want two points capped by the budget", second)
	}
	if _, err := v.Repair("module-a", 1, 10); !errors.Is(err, impl.ErrModuleIntact) {
		t.Fatalf("repair of intact module error = %v, want ErrModuleIntact", err)
	}
	if stats := v.Stats(); stats.Repairs != 2 {
		t.Fatalf("repairs = %d, want 2", stats.Repairs)
	}
}

func TestRepairRejectsBadInput(t *testing.T) {
	v := newVehicle(5, 5)
	mustModule(t, v, impl.ModuleSpec{ModuleID: "module-a", Kind: "weapon", MaxIntegrity: 10, DisableAt: 0})
	mustModule(t, v, impl.ModuleSpec{ModuleID: "module-b", Kind: "armor", MaxIntegrity: 10, DisableAt: 0})
	mustHit(t, v, impl.Hit{HitID: "hit-1", ModuleID: "module-a", Damage: 2}, 10)
	if _, err := v.Repair("module-ghost", 1, 10); !errors.Is(err, impl.ErrModuleNotFound) {
		t.Fatalf("unknown module repair error = %v, want ErrModuleNotFound", err)
	}
	if _, err := v.Repair("module-a", 0, 10); !errors.Is(err, impl.ErrInvalidRepair) {
		t.Fatalf("zero repair error = %v, want ErrInvalidRepair", err)
	}
	if _, err := v.Repair("module-b", 1, 10); !errors.Is(err, impl.ErrModuleIntact) {
		t.Fatalf("intact repair error = %v, want ErrModuleIntact", err)
	}
	if _, err := v.Repair("module-a", 1, 9); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("stale repair error = %v, want ErrFrameOrder", err)
	}
}

func TestRepairBudgetResetsEachFrame(t *testing.T) {
	v := newVehicle(1, 2)
	mustModule(t, v, impl.ModuleSpec{ModuleID: "module-a", Kind: "weapon", MaxIntegrity: 10, DisableAt: 0})
	mustHit(t, v, impl.Hit{HitID: "hit-1", ModuleID: "module-a", Damage: 2}, 10)
	if _, err := v.Repair("module-a", 1, 11); err != nil {
		t.Fatalf("first repair failed: %v", err)
	}
	if _, err := v.Repair("module-a", 1, 11); !errors.Is(err, impl.ErrRepairBudget) {
		t.Fatalf("budget exhaustion error = %v, want ErrRepairBudget", err)
	}
	result, err := v.Repair("module-a", 1, 12)
	if err != nil {
		t.Fatalf("repair on next frame failed: %v", err)
	}
	if result.Integrity != 10 || result.State != "intact" {
		t.Fatalf("repair on next frame = %+v, want intact at 10", result)
	}
}

func TestRepairCycleFollowsDefinitionOrder(t *testing.T) {
	v := newVehicle(1, 1)
	mustModule(t, v, impl.ModuleSpec{ModuleID: "module-first", Kind: "weapon", MaxIntegrity: 10, DisableAt: 0})
	mustModule(t, v, impl.ModuleSpec{ModuleID: "module-second", Kind: "armor", MaxIntegrity: 10, DisableAt: 0})
	mustHit(t, v, impl.Hit{HitID: "hit-1", ModuleID: "module-first", Damage: 2}, 10)
	mustHit(t, v, impl.Hit{HitID: "hit-2", ModuleID: "module-second", Damage: 2}, 11)
	results, err := v.RepairCycle(12)
	if err != nil {
		t.Fatalf("RepairCycle failed: %v", err)
	}
	if len(results) != 1 || results[0].ModuleID != "module-first" || results[0].Restored != 1 {
		t.Fatalf("repair results = %+v, want one point to module-first", results)
	}
	first, _ := v.ModuleState("module-first")
	second, _ := v.ModuleState("module-second")
	if first.Integrity != 9 || second.Integrity != 8 {
		t.Fatalf("integrity = %d/%d, want 9/8 with module-first repaired", first.Integrity, second.Integrity)
	}
}

func TestModuleAndCrewViews(t *testing.T) {
	v := newVehicle(5, 5)
	mustModule(t, v, impl.ModuleSpec{ModuleID: "module-a", Kind: "weapon", MaxIntegrity: 10, DisableAt: 2})
	mustCrew(t, v, impl.CrewSpec{CrewID: "crew-a", Seat: 2, Health: 10})
	module, ok := v.ModuleState("module-a")
	if !ok || module.Kind != "weapon" || module.Integrity != 10 || module.State != "intact" || module.DefinitionIndex != 0 {
		t.Fatalf("module state = %+v/%v, want a fresh weapon module", module, ok)
	}
	crew, ok := v.CrewState("crew-a")
	if !ok || crew.Seat != 2 || crew.Health != 10 || crew.Incapacitated {
		t.Fatalf("crew state = %+v/%v, want a fresh crew member", crew, ok)
	}
	vehicle := v.Vehicle()
	if len(vehicle.Modules) != 1 || len(vehicle.Crew) != 1 || vehicle.Wrecked {
		t.Fatalf("vehicle = %+v, want one module, one crew and no wreck", vehicle)
	}
	if _, ok := v.ModuleState("module-ghost"); ok {
		t.Fatal("unknown module reported as present")
	}
	if _, ok := v.CrewState("crew-ghost"); ok {
		t.Fatal("unknown crew reported as present")
	}
}

func TestStatsCounters(t *testing.T) {
	v := newVehicle(5, 5)
	mustModule(t, v, impl.ModuleSpec{ModuleID: "module-gun", Kind: "weapon", MaxIntegrity: 10, DisableAt: 2})
	mustModule(t, v, impl.ModuleSpec{ModuleID: "module-body", Kind: "armor", MaxIntegrity: 10, DisableAt: 0, CrewSeat: 1})
	mustCrew(t, v, impl.CrewSpec{CrewID: "crew-a", Seat: 1, Health: 5})
	mustHit(t, v, impl.Hit{HitID: "hit-gun", ModuleID: "module-gun", Damage: 8}, 10)
	result := mustHit(t, v, impl.Hit{HitID: "hit-body", ModuleID: "module-body", Damage: 1, Penetration: 5}, 11)
	if len(result.Incapacitated) != 1 {
		t.Fatalf("incapacitated = %v, want the seated crew member", result.Incapacitated)
	}
	if _, err := v.Repair("module-gun", 1, 12); err != nil {
		t.Fatalf("Repair failed: %v", err)
	}
	stats := v.Stats()
	if stats.Modules != 2 || stats.Disabled != 0 || stats.Crew != 1 || stats.Incapacitated != 1 || stats.Hits != 2 || stats.Repairs != 1 {
		t.Fatalf("stats = %+v, want 2 modules, 0 disabled, 1 crew, 1 incapacitated, 2 hits, 1 repair", stats)
	}
	if !v.FunctionActive("fire") {
		t.Fatal("fire still reported inactive after the weapon module was repaired")
	}
}

func TestSnapshotRestorePreservesDamage(t *testing.T) {
	v := newVehicle(5, 5)
	mustModule(t, v, impl.ModuleSpec{ModuleID: "module-body", Kind: "armor", MaxIntegrity: 10, DisableAt: 2, CrewSeat: 1})
	mustCrew(t, v, impl.CrewSpec{CrewID: "crew-a", Seat: 1, Health: 10})
	mustHit(t, v, impl.Hit{HitID: "hit-1", ModuleID: "module-body", Damage: 6, Penetration: 2}, 10)
	if _, err := v.Repair("module-body", 2, 11); err != nil {
		t.Fatalf("Repair failed: %v", err)
	}
	data, err := v.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newVehicle(5, 5)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	module, ok := restored.ModuleState("module-body")
	if !ok || module.Integrity != 6 || module.RepairProgress != 2 {
		t.Fatalf("restored module = %+v/%v, want integrity 6 with progress 2", module, ok)
	}
	crew, ok := restored.CrewState("crew-a")
	if !ok || crew.Health != 8 {
		t.Fatalf("restored crew = %+v/%v, want health 8", crew, ok)
	}
	again := mustHit(t, restored, impl.Hit{HitID: "hit-1", ModuleID: "module-body", Damage: 6}, 12)
	if !again.Duplicate {
		t.Fatalf("duplicate after restore = %+v, want the original hit recognized", again)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	v := newVehicle(5, 5)
	mustModule(t, v, impl.ModuleSpec{ModuleID: "module-a", Kind: "weapon", MaxIntegrity: 10, DisableAt: 0})
	mustHit(t, v, impl.Hit{HitID: "hit-1", ModuleID: "module-a", Damage: 1}, 10)
	if err := v.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := v.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	module, ok := v.ModuleState("module-a")
	if !ok || module.Integrity != 9 {
		t.Fatalf("module after bad restore = %+v/%v, want integrity 9", module, ok)
	}
	again := mustHit(t, v, impl.Hit{HitID: "hit-1", ModuleID: "module-a", Damage: 1}, 11)
	if !again.Duplicate {
		t.Fatalf("duplicate after bad restore = %+v, want the original hit recognized", again)
	}
}
