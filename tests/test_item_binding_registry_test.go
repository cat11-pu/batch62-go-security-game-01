package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch62-go-game-dev-11"
)

func newBindingRegistry(max int) *impl.ItemBindingRegistry {
	return impl.NewItemBindingRegistry(impl.BindingConfig{MaxItemsPerAccount: max})
}

func mustBindingPlayer(t *testing.T, r *impl.ItemBindingRegistry, playerID, accountID string) {
	t.Helper()
	if err := r.RegisterPlayer(playerID, accountID); err != nil {
		t.Fatalf("RegisterPlayer(%q, %q) failed: %v", playerID, accountID, err)
	}
}

func mustBindingItem(t *testing.T, r *impl.ItemBindingRegistry, itemID, holderID string) impl.ItemState {
	t.Helper()
	state, err := r.RegisterItem(itemID, holderID)
	if err != nil {
		t.Fatalf("RegisterItem(%q, %q) failed: %v", itemID, holderID, err)
	}
	return state
}

func mustBind(t *testing.T, r *impl.ItemBindingRegistry, itemID, eventID, trigger string) impl.ItemState {
	t.Helper()
	state, err := r.Bind(itemID, eventID, trigger)
	if err != nil {
		t.Fatalf("Bind(%q, %q, %q) failed: %v", itemID, eventID, trigger, err)
	}
	return state
}

func TestRegisterPlayerValidatesIdentity(t *testing.T) {
	r := newBindingRegistry(4)
	if err := r.RegisterPlayer("", "acct-1"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank player error = %v, want ErrInvalidRequest", err)
	}
	if err := r.RegisterPlayer("player-1", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank account error = %v, want ErrInvalidRequest", err)
	}
	mustBindingPlayer(t, r, "player-1", "acct-1")
	if err := r.RegisterPlayer("player-1", "acct-1"); err != nil {
		t.Fatalf("idempotent player registration failed: %v", err)
	}
	if err := r.RegisterPlayer("player-1", "acct-2"); !errors.Is(err, impl.ErrPlayerInAnotherAccount) {
		t.Fatalf("second account error = %v, want ErrPlayerInAnotherAccount", err)
	}
	if stats := r.Stats(); stats.Players != 1 {
		t.Fatalf("players = %d, want 1", stats.Players)
	}
}

func TestRegisterItemAllocatesInstancesAndRejectsDuplicate(t *testing.T) {
	r := newBindingRegistry(4)
	mustBindingPlayer(t, r, "player-1", "acct-1")
	first := mustBindingItem(t, r, "item-1", "player-1")
	second := mustBindingItem(t, r, "item-2", "player-1")
	if first.InstanceNo != 1 || second.InstanceNo != 2 {
		t.Fatalf("instance numbers = %d/%d, want 1/2", first.InstanceNo, second.InstanceNo)
	}
	if first.Phase != impl.PhaseUnbound || first.AccountID != "acct-1" || first.HolderID != "player-1" {
		t.Fatalf("first item = %+v, want unbound acct-1 held by player-1", first)
	}
	if _, err := r.RegisterItem("item-1", "player-1"); !errors.Is(err, impl.ErrItemExists) {
		t.Fatalf("duplicate item error = %v, want ErrItemExists", err)
	}
	if _, err := r.RegisterItem("item-3", "player-ghost"); !errors.Is(err, impl.ErrPlayerNotFound) {
		t.Fatalf("unknown holder error = %v, want ErrPlayerNotFound", err)
	}
	if _, err := r.RegisterItem(" ", "player-1"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank item error = %v, want ErrInvalidRequest", err)
	}
	if stats := r.Stats(); stats.ActiveItems != 2 || stats.BoundItems != 0 || stats.SharedItems != 0 {
		t.Fatalf("stats = %+v, want two active unbound items", stats)
	}
}

func TestItemBudgetCapsActiveItemsPerAccount(t *testing.T) {
	r := newBindingRegistry(2)
	mustBindingPlayer(t, r, "player-1", "acct-1")
	mustBindingItem(t, r, "item-1", "player-1")
	mustBindingItem(t, r, "item-2", "player-1")
	if _, err := r.RegisterItem("item-3", "player-1"); !errors.Is(err, impl.ErrItemBudget) {
		t.Fatalf("over-budget error = %v, want ErrItemBudget", err)
	}
	if _, ok := r.State("item-3"); ok {
		t.Fatal("budget rejection still registered the item")
	}
	if stats := r.Stats(); stats.ActiveItems != 2 {
		t.Fatalf("active items = %d, want 2", stats.ActiveItems)
	}
}

func TestBindRecordsTriggerAndFrame(t *testing.T) {
	r := newBindingRegistry(4)
	mustBindingPlayer(t, r, "player-1", "acct-1")
	mustBindingItem(t, r, "item-1", "player-1")
	if err := r.SetFrame(3); err != nil {
		t.Fatalf("SetFrame failed: %v", err)
	}
	state := mustBind(t, r, "item-1", "ev-1", "equip")
	if state.Phase != impl.PhaseBound || state.Trigger != "equip" || state.BindFrame != 3 {
		t.Fatalf("bound state = %+v, want bound at frame 3 with trigger equip", state)
	}
	if state.InstanceNo != 1 || state.HolderID != "player-1" || state.AccountID != "acct-1" {
		t.Fatalf("bound identity = %+v, want instance 1 held by player-1", state)
	}
	if stats := r.Stats(); stats.BoundItems != 1 || stats.ActiveItems != 1 {
		t.Fatalf("stats = %+v, want one bound active item", stats)
	}
}

func TestBindIsIdempotentPerEvent(t *testing.T) {
	r := newBindingRegistry(4)
	mustBindingPlayer(t, r, "player-1", "acct-1")
	mustBindingPlayer(t, r, "player-2", "acct-1")
	mustBindingItem(t, r, "item-1", "player-1")
	mustBindingItem(t, r, "item-2", "player-1")
	if err := r.SetFrame(2); err != nil {
		t.Fatalf("SetFrame failed: %v", err)
	}
	first := mustBind(t, r, "item-1", "ev-1", "equip")
	if err := r.SetFrame(9); err != nil {
		t.Fatalf("SetFrame failed: %v", err)
	}
	repeated := mustBind(t, r, "item-1", "ev-1", "equip")
	if repeated.BindFrame != first.BindFrame || repeated.Trigger != first.Trigger {
		t.Fatalf("repeated binding = %+v, want first frame %d and trigger %q", repeated, first.BindFrame, first.Trigger)
	}
	if _, err := r.Bind("item-1", "ev-1", "use"); !errors.Is(err, impl.ErrEventConflict) {
		t.Fatalf("conflicting trigger error = %v, want ErrEventConflict", err)
	}
	if _, err := r.Bind("item-2", "ev-1", "equip"); !errors.Is(err, impl.ErrEventConflict) {
		t.Fatalf("reused event error = %v, want ErrEventConflict", err)
	}
	if _, err := r.Bind("item-1", "ev-2", "use"); !errors.Is(err, impl.ErrAlreadyBound) {
		t.Fatalf("second binding error = %v, want ErrAlreadyBound", err)
	}
	if stats := r.Stats(); stats.BoundItems != 1 {
		t.Fatalf("bound items = %d, want 1", stats.BoundItems)
	}
}

func TestBindRejectsUnknownAndDestroyedItems(t *testing.T) {
	r := newBindingRegistry(4)
	mustBindingPlayer(t, r, "player-1", "acct-1")
	if _, err := r.Bind("item-ghost", "ev-1", "equip"); !errors.Is(err, impl.ErrItemNotFound) {
		t.Fatalf("unknown item error = %v, want ErrItemNotFound", err)
	}
	if _, err := r.Bind("item-1", " ", "equip"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank event error = %v, want ErrInvalidRequest", err)
	}
	mustBindingItem(t, r, "item-1", "player-1")
	if _, err := r.Bind("item-1", "ev-1", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank trigger error = %v, want ErrInvalidRequest", err)
	}
	if err := r.DestroyItem("item-1"); err != nil {
		t.Fatalf("DestroyItem failed: %v", err)
	}
	if _, err := r.Bind("item-1", "ev-2", "equip"); !errors.Is(err, impl.ErrItemDestroyed) {
		t.Fatalf("destroyed item error = %v, want ErrItemDestroyed", err)
	}
}

func TestTransferUnboundItemMovesHolder(t *testing.T) {
	r := newBindingRegistry(4)
	mustBindingPlayer(t, r, "player-1", "acct-1")
	mustBindingPlayer(t, r, "player-2", "acct-2")
	mustBindingItem(t, r, "item-1", "player-1")
	state, err := r.Transfer("item-1", "player-2")
	if err != nil {
		t.Fatalf("Transfer failed: %v", err)
	}
	if state.HolderID != "player-2" || state.AccountID != "acct-2" || state.Phase != impl.PhaseUnbound {
		t.Fatalf("transferred item = %+v, want unbound item held by player-2 in acct-2", state)
	}
	if _, err := r.Transfer("item-1", "player-2"); err != nil {
		t.Fatalf("idempotent transfer failed: %v", err)
	}
	if _, err := r.Transfer("item-1", "player-ghost"); !errors.Is(err, impl.ErrPlayerNotFound) {
		t.Fatalf("unknown target error = %v, want ErrPlayerNotFound", err)
	}
	if _, err := r.Transfer(" ", "player-1"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank item error = %v, want ErrInvalidRequest", err)
	}
}

func TestTransferBoundItemRequiresSharedClaim(t *testing.T) {
	r := newBindingRegistry(4)
	mustBindingPlayer(t, r, "player-1", "acct-1")
	mustBindingPlayer(t, r, "player-2", "acct-1")
	mustBindingItem(t, r, "item-1", "player-1")
	mustBind(t, r, "item-1", "ev-1", "equip")
	if _, err := r.Transfer("item-1", "player-2"); !errors.Is(err, impl.ErrBoundTransfer) {
		t.Fatalf("bound transfer error = %v, want ErrBoundTransfer", err)
	}
	state, ok := r.State("item-1")
	if !ok || state.HolderID != "player-1" || state.Phase != impl.PhaseBound {
		t.Fatalf("item after rejected transfer = %+v/%v, want still bound to player-1", state, ok)
	}
}

func TestClaimSharedMovesHolderWithinAccount(t *testing.T) {
	r := newBindingRegistry(4)
	mustBindingPlayer(t, r, "player-1", "acct-1")
	mustBindingPlayer(t, r, "player-2", "acct-1")
	mustBindingItem(t, r, "item-1", "player-1")
	mustBind(t, r, "item-1", "ev-1", "equip")
	state, err := r.ClaimShared("item-1", "player-2")
	if err != nil {
		t.Fatalf("ClaimShared failed: %v", err)
	}
	if state.HolderID != "player-2" || state.Phase != impl.PhaseShared || state.AccountID != "acct-1" {
		t.Fatalf("shared state = %+v, want shared item held by player-2", state)
	}
	if stats := r.Stats(); stats.SharedItems != 1 || stats.BoundItems != 0 {
		t.Fatalf("stats = %+v, want one shared item and no plain bound item", stats)
	}
	if _, err := r.ClaimShared("item-1", "player-2"); err != nil {
		t.Fatalf("idempotent shared claim failed: %v", err)
	}
	back, err := r.ClaimShared("item-1", "player-1")
	if err != nil || back.HolderID != "player-1" {
		t.Fatalf("claim back = %+v/%v, want holder player-1", back, err)
	}
}

func TestClaimSharedRejectsCrossAccountAndUnbound(t *testing.T) {
	r := newBindingRegistry(4)
	mustBindingPlayer(t, r, "player-1", "acct-1")
	mustBindingPlayer(t, r, "player-2", "acct-2")
	mustBindingItem(t, r, "item-1", "player-1")
	mustBindingItem(t, r, "item-2", "player-1")
	if _, err := r.ClaimShared("item-2", "player-1"); !errors.Is(err, impl.ErrNotBound) {
		t.Fatalf("unbound claim error = %v, want ErrNotBound", err)
	}
	mustBind(t, r, "item-1", "ev-1", "equip")
	if _, err := r.ClaimShared("item-1", "player-2"); !errors.Is(err, impl.ErrCrossAccount) {
		t.Fatalf("cross account claim error = %v, want ErrCrossAccount", err)
	}
	if _, err := r.ClaimShared("item-1", "player-ghost"); !errors.Is(err, impl.ErrPlayerNotFound) {
		t.Fatalf("unknown player claim error = %v, want ErrPlayerNotFound", err)
	}
	if _, err := r.ClaimShared("item-ghost", "player-1"); !errors.Is(err, impl.ErrItemNotFound) {
		t.Fatalf("unknown item claim error = %v, want ErrItemNotFound", err)
	}
}

func TestClaimAllOrdersByBindFrameAndInstance(t *testing.T) {
	r := newBindingRegistry(8)
	mustBindingPlayer(t, r, "player-1", "acct-1")
	mustBindingPlayer(t, r, "player-2", "acct-1")
	mustBindingPlayer(t, r, "player-3", "acct-2")
	mustBindingItem(t, r, "item-1", "player-1")
	mustBindingItem(t, r, "item-2", "player-1")
	mustBindingItem(t, r, "item-3", "player-1")
	if err := r.SetFrame(5); err != nil {
		t.Fatalf("SetFrame failed: %v", err)
	}
	mustBind(t, r, "item-1", "ev-1", "equip")
	if err := r.SetFrame(3); err != nil {
		t.Fatalf("SetFrame failed: %v", err)
	}
	mustBind(t, r, "item-2", "ev-2", "use")
	if err := r.SetFrame(5); err != nil {
		t.Fatalf("SetFrame failed: %v", err)
	}
	mustBind(t, r, "item-3", "ev-3", "equip")
	states, err := r.ClaimAll("acct-1", "player-2")
	if err != nil {
		t.Fatalf("ClaimAll failed: %v", err)
	}
	if len(states) != 3 {
		t.Fatalf("claimed items = %d, want 3", len(states))
	}
	want := []string{"item-2", "item-1", "item-3"}
	for i, itemID := range want {
		if states[i].ItemID != itemID {
			t.Fatalf("claim order[%d] = %q, want %q (order %v)", i, states[i].ItemID, itemID, states)
		}
		if states[i].HolderID != "player-2" || states[i].Phase != impl.PhaseShared {
			t.Fatalf("claimed item %q = %+v, want shared holder player-2", states[i].ItemID, states[i])
		}
	}
	if _, err := r.ClaimAll("acct-1", "player-3"); !errors.Is(err, impl.ErrCrossAccount) {
		t.Fatalf("wrong account claim error = %v, want ErrCrossAccount", err)
	}
	empty, err := r.ClaimAll("acct-1", "player-2")
	if err != nil || len(empty) != 0 {
		t.Fatalf("second ClaimAll = %v/%v, want no newly claimable items", empty, err)
	}
}

func TestActivityLockBlocksTransfers(t *testing.T) {
	r := newBindingRegistry(4)
	mustBindingPlayer(t, r, "player-1", "acct-1")
	mustBindingPlayer(t, r, "player-2", "acct-1")
	mustBindingItem(t, r, "item-1", "player-1")
	locked, err := r.LockForActivity("item-1", "raid-1")
	if err != nil {
		t.Fatalf("LockForActivity failed: %v", err)
	}
	if !locked.Locked || locked.ActivityID != "raid-1" {
		t.Fatalf("locked state = %+v, want activity raid-1", locked)
	}
	if _, err := r.LockForActivity("item-1", "raid-1"); err != nil {
		t.Fatalf("idempotent lock failed: %v", err)
	}
	if _, err := r.LockForActivity("item-1", "raid-2"); !errors.Is(err, impl.ErrActivityMismatch) {
		t.Fatalf("second activity error = %v, want ErrActivityMismatch", err)
	}
	if _, err := r.Transfer("item-1", "player-2"); !errors.Is(err, impl.ErrItemLocked) {
		t.Fatalf("locked transfer error = %v, want ErrItemLocked", err)
	}
	if _, err := r.ClaimShared("item-1", "player-2"); !errors.Is(err, impl.ErrItemLocked) {
		t.Fatalf("locked claim error = %v, want ErrItemLocked", err)
	}
	if _, err := r.ReleaseActivity("item-1", "raid-2"); !errors.Is(err, impl.ErrActivityMismatch) {
		t.Fatalf("release mismatch error = %v, want ErrActivityMismatch", err)
	}
	released, err := r.ReleaseActivity("item-1", "raid-1")
	if err != nil || released.Locked {
		t.Fatalf("release = %+v/%v, want unlocked item", released, err)
	}
	if _, err := r.ReleaseActivity("item-1", "raid-1"); !errors.Is(err, impl.ErrItemNotLocked) {
		t.Fatalf("second release error = %v, want ErrItemNotLocked", err)
	}
	if _, err := r.Transfer("item-1", "player-2"); err != nil {
		t.Fatalf("transfer after release failed: %v", err)
	}
}

func TestDestroyKeepsCountsAndRejectsReuse(t *testing.T) {
	r := newBindingRegistry(4)
	mustBindingPlayer(t, r, "player-1", "acct-1")
	mustBindingItem(t, r, "item-1", "player-1")
	if err := r.DestroyItem("item-1"); err != nil {
		t.Fatalf("DestroyItem failed: %v", err)
	}
	state, ok := r.State("item-1")
	if !ok || !state.Destroyed {
		t.Fatalf("destroyed state = %+v/%v, want a retained destroyed record", state, ok)
	}
	if err := r.DestroyItem("item-1"); !errors.Is(err, impl.ErrItemDestroyed) {
		t.Fatalf("second destroy error = %v, want ErrItemDestroyed", err)
	}
	if _, err := r.Transfer("item-1", "player-1"); !errors.Is(err, impl.ErrItemDestroyed) {
		t.Fatalf("destroyed transfer error = %v, want ErrItemDestroyed", err)
	}
	if _, err := r.LockForActivity("item-1", "raid-1"); !errors.Is(err, impl.ErrItemDestroyed) {
		t.Fatalf("destroyed lock error = %v, want ErrItemDestroyed", err)
	}
	stats := r.Stats()
	if stats.ActiveItems != 0 || stats.DestroyedItems != 1 {
		t.Fatalf("stats = %+v, want no active items and one destroyed", stats)
	}
	mustBindingItem(t, r, "item-2", "player-1")
	if _, err := r.LockForActivity("item-2", "raid-1"); err != nil {
		t.Fatalf("lock new item failed: %v", err)
	}
	if err := r.DestroyItem("item-2"); !errors.Is(err, impl.ErrItemLocked) {
		t.Fatalf("destroy locked item error = %v, want ErrItemLocked", err)
	}
}

func TestSnapshotRestorePreservesBindingState(t *testing.T) {
	r := newBindingRegistry(4)
	mustBindingPlayer(t, r, "player-1", "acct-1")
	mustBindingPlayer(t, r, "player-2", "acct-1")
	mustBindingItem(t, r, "item-1", "player-1")
	mustBindingItem(t, r, "item-2", "player-1")
	if err := r.SetFrame(6); err != nil {
		t.Fatalf("SetFrame failed: %v", err)
	}
	mustBind(t, r, "item-1", "ev-1", "equip")
	if _, err := r.ClaimShared("item-1", "player-2"); err != nil {
		t.Fatalf("ClaimShared failed: %v", err)
	}
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newBindingRegistry(4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != r.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), r.Config())
	}
	state, ok := restored.State("item-1")
	if !ok || state.Trigger != "equip" || state.BindFrame != 6 || state.HolderID != "player-2" || state.Phase != impl.PhaseShared {
		t.Fatalf("restored item = %+v/%v, want shared item bound at frame 6 by equip", state, ok)
	}
	if err := restored.SetFrame(9); err != nil {
		t.Fatalf("SetFrame after restore failed: %v", err)
	}
	third, err := restored.RegisterItem("item-3", "player-1")
	if err != nil {
		t.Fatalf("register after restore failed: %v", err)
	}
	if third.InstanceNo != 3 {
		t.Fatalf("instance after restore = %d, want 3", third.InstanceNo)
	}
	mustBind(t, restored, "item-3", "ev-3", "use")
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	again, ok := restored.State("item-1")
	if !ok || again.HolderID != "player-2" {
		t.Fatalf("state after bad restore = %+v/%v, want previous state intact", again, ok)
	}
}

func TestConcurrentBindSettlesOneBinding(t *testing.T) {
	r := newBindingRegistry(4)
	mustBindingPlayer(t, r, "player-1", "acct-1")
	mustBindingItem(t, r, "item-1", "player-1")
	if err := r.SetFrame(4); err != nil {
		t.Fatalf("SetFrame failed: %v", err)
	}
	const workers = 32
	var wg sync.WaitGroup
	states := make(chan impl.ItemState, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			state, err := r.Bind("item-1", "ev-1", "equip")
			states <- state
			errs <- err
		}()
	}
	wg.Wait()
	close(states)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent bind error = %v, want nil", err)
		}
	}
	for state := range states {
		if state.Trigger != "equip" || state.BindFrame != 4 || state.Phase != impl.PhaseBound {
			t.Fatalf("concurrent state = %+v, want a single bound state at frame 4", state)
		}
	}
	if stats := r.Stats(); stats.BoundItems != 1 || stats.ActiveItems != 1 {
		t.Fatalf("stats after concurrent bind = %+v, want one bound item", stats)
	}
}
