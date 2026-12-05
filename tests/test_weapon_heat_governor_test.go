package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch62-go-game-dev-13"
)

func newHeatGovernor() *impl.WeaponHeatGovernor {
	return impl.NewWeaponHeatGovernor(impl.HeatConfig{
		HeatLimit:        100,
		UnlockHeat:       20,
		HoldFrames:       5,
		CoolPerFrame:     5,
		MaxShotsPerFrame: 2,
		HeatPerShot:      map[string]int{"rifle": 30, "cannon": 60},
	})
}

func mustHeatFrame(t *testing.T, g *impl.WeaponHeatGovernor, frame int64) {
	t.Helper()
	if err := g.SetFrame(frame); err != nil {
		t.Fatalf("SetFrame(%d) failed: %v", frame, err)
	}
}

func mustRegisterWeapon(t *testing.T, g *impl.WeaponHeatGovernor, weaponID, model string) {
	t.Helper()
	if err := g.RegisterWeapon(weaponID, model); err != nil {
		t.Fatalf("RegisterWeapon(%q, %q) failed: %v", weaponID, model, err)
	}
}

func mustEquip(t *testing.T, g *impl.WeaponHeatGovernor, playerID, weaponID string) {
	t.Helper()
	if err := g.Equip(playerID, weaponID); err != nil {
		t.Fatalf("Equip(%q, %q) failed: %v", playerID, weaponID, err)
	}
}

func mustFire(t *testing.T, g *impl.WeaponHeatGovernor, playerID string, shotNo int64) impl.HeatState {
	t.Helper()
	state, err := g.Fire(playerID, shotNo)
	if err != nil {
		t.Fatalf("Fire(%q, %d) failed: %v", playerID, shotNo, err)
	}
	return state
}

func TestRegisterWeaponValidatesModel(t *testing.T) {
	g := newHeatGovernor()
	if err := g.RegisterWeapon(" ", "rifle"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank weapon error = %v, want ErrInvalidRequest", err)
	}
	if err := g.RegisterWeapon("weapon-1", "laser"); !errors.Is(err, impl.ErrUnknownModel) {
		t.Fatalf("unknown model error = %v, want ErrUnknownModel", err)
	}
	mustRegisterWeapon(t, g, "weapon-1", "rifle")
	if err := g.RegisterWeapon("weapon-1", "rifle"); !errors.Is(err, impl.ErrWeaponExists) {
		t.Fatalf("duplicate weapon error = %v, want ErrWeaponExists", err)
	}
	state, ok := g.Heat("weapon-1")
	if !ok || state.Model != "rifle" || state.Heat != 0 || state.Locked {
		t.Fatalf("registered weapon = %+v/%v, want a cool rifle", state, ok)
	}
}

func TestEquipRequiresRegisteredWeaponAndSingleHolder(t *testing.T) {
	g := newHeatGovernor()
	mustRegisterWeapon(t, g, "weapon-1", "rifle")
	mustRegisterWeapon(t, g, "weapon-2", "cannon")
	if err := g.Equip("player-1", "weapon-ghost"); !errors.Is(err, impl.ErrWeaponNotFound) {
		t.Fatalf("unknown weapon equip error = %v, want ErrWeaponNotFound", err)
	}
	if err := g.Equip(" ", "weapon-1"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank player error = %v, want ErrInvalidRequest", err)
	}
	mustEquip(t, g, "player-1", "weapon-1")
	if err := g.Equip("player-2", "weapon-1"); !errors.Is(err, impl.ErrWeaponInUse) {
		t.Fatalf("second holder error = %v, want ErrWeaponInUse", err)
	}
	if err := g.Equip("player-1", "weapon-1"); err != nil {
		t.Fatalf("idempotent equip failed: %v", err)
	}
	mustEquip(t, g, "player-1", "weapon-2")
	if stats := g.Stats(); stats.Weapons != 2 || stats.Equipped != 1 {
		t.Fatalf("stats = %+v, want two weapons and one equipped", stats)
	}
	if _, ok := g.PlayerHeat("player-1"); !ok {
		t.Fatal("player heat lookup missed the equipped weapon")
	}
}

func TestFireRequiresEquippedWeapon(t *testing.T) {
	g := newHeatGovernor()
	mustRegisterWeapon(t, g, "weapon-1", "rifle")
	if _, err := g.Fire("player-1", 1); !errors.Is(err, impl.ErrNotEquipped) {
		t.Fatalf("unequipped fire error = %v, want ErrNotEquipped", err)
	}
	mustEquip(t, g, "player-1", "weapon-1")
	if _, err := g.Fire("player-1", 1); err != nil {
		t.Fatalf("equipped fire failed: %v", err)
	}
}

func TestFireAccumulatesModelHeat(t *testing.T) {
	g := newHeatGovernor()
	mustRegisterWeapon(t, g, "weapon-1", "rifle")
	mustRegisterWeapon(t, g, "weapon-2", "cannon")
	mustEquip(t, g, "player-1", "weapon-1")
	mustEquip(t, g, "player-2", "weapon-2")
	first := mustFire(t, g, "player-1", 1)
	if first.Heat != 30 || first.Shots != 1 {
		t.Fatalf("rifle first shot = %+v, want heat 30 and one shot", first)
	}
	second := mustFire(t, g, "player-1", 2)
	if second.Heat != 60 || second.Shots != 2 {
		t.Fatalf("rifle second shot = %+v, want heat 60 and two shots", second)
	}
	heavy := mustFire(t, g, "player-2", 1)
	if heavy.Heat != 60 || heavy.Shots != 1 {
		t.Fatalf("cannon shot = %+v, want heat 60 and one shot", heavy)
	}
	if stats := g.Stats(); stats.Shots != 3 || stats.Weapons != 2 || stats.Equipped != 2 {
		t.Fatalf("stats = %+v, want three shots on two equipped weapons", stats)
	}
}

func TestFireRejectsInvalidShotNumbers(t *testing.T) {
	g := newHeatGovernor()
	mustRegisterWeapon(t, g, "weapon-1", "rifle")
	mustEquip(t, g, "player-1", "weapon-1")
	if _, err := g.Fire("player-1", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero shot error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Fire("player-1", -3); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative shot error = %v, want ErrInvalidRequest", err)
	}
	mustFire(t, g, "player-1", 5)
	if _, err := g.Fire("player-1", 4); !errors.Is(err, impl.ErrOutOfOrder) {
		t.Fatalf("backwards shot error = %v, want ErrOutOfOrder", err)
	}
	state, _ := g.Heat("weapon-1")
	if state.Heat != 30 || state.Shots != 1 {
		t.Fatalf("state after rejected shots = %+v, want one shot at heat 30", state)
	}
}

func TestFireIsIdempotentPerShotNumber(t *testing.T) {
	g := newHeatGovernor()
	mustRegisterWeapon(t, g, "weapon-1", "rifle")
	mustEquip(t, g, "player-1", "weapon-1")
	mustFire(t, g, "player-1", 7)
	repeated := mustFire(t, g, "player-1", 7)
	if repeated.Heat != 30 || repeated.Shots != 1 {
		t.Fatalf("repeated shot = %+v, want heat 30 and one shot", repeated)
	}
	next := mustFire(t, g, "player-1", 8)
	if next.Heat != 60 || next.Shots != 2 {
		t.Fatalf("next shot = %+v, want heat 60 and two shots", next)
	}
}

func TestOverheatLocksAtLimit(t *testing.T) {
	g := newHeatGovernor()
	mustRegisterWeapon(t, g, "weapon-1", "cannon")
	mustEquip(t, g, "player-1", "weapon-1")
	mustFire(t, g, "player-1", 1)
	locked := mustFire(t, g, "player-1", 2)
	if !locked.Locked || locked.Heat != 100 {
		t.Fatalf("second shot = %+v, want locked at heat 100", locked)
	}
	mustHeatFrame(t, g, 1)
	if _, err := g.Fire("player-1", 3); !errors.Is(err, impl.ErrOverheated) {
		t.Fatalf("overheated fire error = %v, want ErrOverheated", err)
	}
	state, _ := g.Heat("weapon-1")
	if !state.Locked || state.Shots != 2 {
		t.Fatalf("state while overheated = %+v, want still locked after two shots", state)
	}
}

func TestCoolingReleasesOverheat(t *testing.T) {
	g := newHeatGovernor()
	mustRegisterWeapon(t, g, "weapon-1", "cannon")
	mustEquip(t, g, "player-1", "weapon-1")
	mustFire(t, g, "player-1", 1)
	mustFire(t, g, "player-1", 2)
	if err := g.AdvanceTo(40); err != nil {
		t.Fatalf("AdvanceTo failed: %v", err)
	}
	state, _ := g.Heat("weapon-1")
	if state.Locked || state.Heat != 0 {
		t.Fatalf("cooled state = %+v, want unlocked at zero heat", state)
	}
	fired := mustFire(t, g, "player-1", 3)
	if fired.Locked || fired.Heat != 60 || fired.Shots != 3 {
		t.Fatalf("shot after cooling = %+v, want an unlocked third shot at heat 60", fired)
	}
}

func TestSameFrameShotsAndFrameBudget(t *testing.T) {
	g := newHeatGovernor()
	mustRegisterWeapon(t, g, "weapon-1", "rifle")
	mustEquip(t, g, "player-1", "weapon-1")
	mustFire(t, g, "player-1", 1)
	mustFire(t, g, "player-1", 2)
	if _, err := g.Fire("player-1", 3); !errors.Is(err, impl.ErrFrameBudget) {
		t.Fatalf("third same-frame shot error = %v, want ErrFrameBudget", err)
	}
	state, _ := g.Heat("weapon-1")
	if state.Shots != 2 || state.Heat != 60 {
		t.Fatalf("state at frame budget = %+v, want two shots at heat 60", state)
	}
	mustHeatFrame(t, g, 1)
	third := mustFire(t, g, "player-1", 3)
	if third.Shots != 3 {
		t.Fatalf("shot in next frame = %+v, want three settled shots", third)
	}
}

func TestAdvanceToRejectsBackwards(t *testing.T) {
	g := newHeatGovernor()
	mustRegisterWeapon(t, g, "weapon-1", "rifle")
	mustEquip(t, g, "player-1", "weapon-1")
	mustHeatFrame(t, g, 5)
	before := mustFire(t, g, "player-1", 1)
	if err := g.AdvanceTo(4); !errors.Is(err, impl.ErrFrameBackwards) {
		t.Fatalf("backwards advance error = %v, want ErrFrameBackwards", err)
	}
	after, _ := g.Heat("weapon-1")
	if after.Heat != before.Heat || after.Shots != before.Shots {
		t.Fatalf("state after rejected advance = %+v, want %+v", after, before)
	}
}

func TestHeatFloorsAtZero(t *testing.T) {
	g := newHeatGovernor()
	mustRegisterWeapon(t, g, "weapon-1", "rifle")
	mustEquip(t, g, "player-1", "weapon-1")
	mustFire(t, g, "player-1", 1)
	if err := g.AdvanceTo(100); err != nil {
		t.Fatalf("AdvanceTo failed: %v", err)
	}
	state, _ := g.Heat("weapon-1")
	if state.Heat != 0 {
		t.Fatalf("heat after long cooling = %d, want 0", state.Heat)
	}
	if stats := g.Stats(); stats.Shots != 1 || stats.Locked != 0 {
		t.Fatalf("stats = %+v, want one shot and no locked weapon", stats)
	}
}

func TestEquipSwitchKeepsWeaponHeat(t *testing.T) {
	g := newHeatGovernor()
	mustRegisterWeapon(t, g, "weapon-1", "rifle")
	mustRegisterWeapon(t, g, "weapon-2", "cannon")
	mustEquip(t, g, "player-1", "weapon-1")
	mustFire(t, g, "player-1", 1)
	mustFire(t, g, "player-1", 2)
	mustEquip(t, g, "player-1", "weapon-2")
	current, ok := g.PlayerHeat("player-1")
	if !ok || current.WeaponID != "weapon-2" || current.Heat != 0 {
		t.Fatalf("switched weapon = %+v/%v, want a cool weapon-2", current, ok)
	}
	mustEquip(t, g, "player-1", "weapon-1")
	back, ok := g.PlayerHeat("player-1")
	if !ok || back.WeaponID != "weapon-1" || back.Heat != 60 || back.Shots != 2 {
		t.Fatalf("weapon after switching back = %+v/%v, want heat 60 and two shots", back, ok)
	}
}

func TestSnapshotRestorePreservesHeatState(t *testing.T) {
	g := newHeatGovernor()
	mustRegisterWeapon(t, g, "weapon-1", "rifle")
	mustEquip(t, g, "player-1", "weapon-1")
	mustFire(t, g, "player-1", 1)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newHeatGovernor()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !reflect.DeepEqual(restored.Config(), g.Config()) {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), g.Config())
	}
	state, ok := restored.Heat("weapon-1")
	if !ok || state.Heat != 30 || state.Shots != 1 || state.HolderID != "player-1" || state.LastShotFrame != 0 {
		t.Fatalf("restored state = %+v/%v, want one rifle shot at frame 0", state, ok)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	after, _ := restored.Heat("weapon-1")
	if after.Heat != 30 || after.Shots != 1 {
		t.Fatalf("state after bad restore = %+v, want previous state intact", after)
	}
}

func TestConcurrentSameShotSettlesOnce(t *testing.T) {
	g := newHeatGovernor()
	mustRegisterWeapon(t, g, "weapon-1", "rifle")
	mustEquip(t, g, "player-1", "weapon-1")
	const workers = 32
	var wg sync.WaitGroup
	states := make(chan impl.HeatState, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			state, err := g.Fire("player-1", 1)
			states <- state
			errs <- err
		}()
	}
	wg.Wait()
	close(states)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent fire error = %v, want nil", err)
		}
	}
	for state := range states {
		if state.Heat != 30 || state.Shots != 1 {
			t.Fatalf("concurrent state = %+v, want one shot at heat 30", state)
		}
	}
	if stats := g.Stats(); stats.Shots != 1 || stats.Locked != 0 {
		t.Fatalf("stats after concurrent fire = %+v, want one shot", stats)
	}
}

func TestHeatAndPlayerLookups(t *testing.T) {
	g := newHeatGovernor()
	mustRegisterWeapon(t, g, "weapon-1", "rifle")
	mustRegisterWeapon(t, g, "weapon-2", "cannon")
	mustEquip(t, g, "player-1", "weapon-1")
	if _, ok := g.Heat("weapon-ghost"); ok {
		t.Fatal("lookup returned an unregistered weapon")
	}
	if _, ok := g.PlayerHeat("player-ghost"); ok {
		t.Fatal("lookup returned heat for a player without a weapon")
	}
	if stats := g.Stats(); stats.Weapons != 2 || stats.Equipped != 1 || stats.Shots != 0 || stats.Locked != 0 {
		t.Fatalf("initial stats = %+v, want two weapons and one equipped", stats)
	}
	fired := mustFire(t, g, "player-1", 1)
	if fired.WeaponID != "weapon-1" || fired.Model != "rifle" || fired.HolderID != "player-1" {
		t.Fatalf("fired state = %+v, want the equipped rifle of player-1", fired)
	}
	if stats := g.Stats(); stats.Shots != 1 || stats.Weapons != 2 || stats.Equipped != 1 {
		t.Fatalf("stats after fire = %+v, want one shot", stats)
	}
}
