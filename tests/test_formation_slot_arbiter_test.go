package task

import (
	"errors"
	"math"
	"reflect"
	"testing"

	impl "gsb/batch62-go-game-dev-04"
)

func newFormationArbiter(maxMembers, maxSlots int) *impl.FormationSlotArbiter {
	return impl.NewFormationSlotArbiter(impl.FormationConfig{
		MaxMembers: maxMembers,
		MaxSlots:   maxSlots,
	})
}

func mustTemplate(t *testing.T, a *impl.FormationSlotArbiter, name string, offsets []impl.SlotOffset) {
	t.Helper()
	if err := a.RegisterTemplate(name, offsets); err != nil {
		t.Fatalf("RegisterTemplate(%q) failed: %v", name, err)
	}
}

func mustChangeFormation(t *testing.T, a *impl.FormationSlotArbiter, name string, x, y float64) impl.FormationView {
	t.Helper()
	view, err := a.ChangeFormation(name, x, y)
	if err != nil {
		t.Fatalf("ChangeFormation(%q, %v, %v) failed: %v", name, x, y, err)
	}
	return view
}

func mustJoinMember(t *testing.T, a *impl.FormationSlotArbiter, memberID string) impl.MemberPlacement {
	t.Helper()
	placement, err := a.Join(memberID)
	if err != nil {
		t.Fatalf("Join(%q) failed: %v", memberID, err)
	}
	return placement
}

func TestRegisterTemplateValidates(t *testing.T) {
	a := newFormationArbiter(6, 3)
	if err := a.RegisterTemplate("", []impl.SlotOffset{{}}); !errors.Is(err, impl.ErrInvalidTemplate) {
		t.Fatalf("blank template error = %v, want ErrInvalidTemplate", err)
	}
	if err := a.RegisterTemplate("line", nil); !errors.Is(err, impl.ErrInvalidTemplate) {
		t.Fatalf("empty template error = %v, want ErrInvalidTemplate", err)
	}
	if err := a.RegisterTemplate("line", []impl.SlotOffset{{DX: math.NaN()}}); !errors.Is(err, impl.ErrInvalidTemplate) {
		t.Fatalf("NaN offset error = %v, want ErrInvalidTemplate", err)
	}
	if err := a.RegisterTemplate("wide", []impl.SlotOffset{{}, {}, {}, {}}); !errors.Is(err, impl.ErrInvalidTemplate) {
		t.Fatalf("over-slot template error = %v, want ErrInvalidTemplate", err)
	}
	mustTemplate(t, a, "line", []impl.SlotOffset{{}, {DX: 10}})
	if err := a.RegisterTemplate("line", []impl.SlotOffset{{}}); !errors.Is(err, impl.ErrTemplateExists) {
		t.Fatalf("duplicate template error = %v, want ErrTemplateExists", err)
	}
}

func TestTemplateOffsetsArePreserved(t *testing.T) {
	a := newFormationArbiter(6, 6)
	offsets := []impl.SlotOffset{{DX: 0, DY: 0}, {DX: 10, DY: 5}, {DX: 0, DY: 20}}
	mustTemplate(t, a, "line", offsets)
	got, ok := a.Template("line")
	if !ok || len(got) != 3 {
		t.Fatalf("Template = %+v/%v, want three offsets", got, ok)
	}
	if !reflect.DeepEqual(got, offsets) {
		t.Fatalf("Template offsets = %+v, want %+v", got, offsets)
	}
	if _, ok := a.Template("ghost"); ok {
		t.Fatal("unknown template was reported")
	}
}

func TestJoinAssignsSlotsInOrder(t *testing.T) {
	a := newFormationArbiter(6, 6)
	mustTemplate(t, a, "line", []impl.SlotOffset{{}, {DX: 10}, {DX: 20}})
	mustChangeFormation(t, a, "line", 0, 0)
	first := mustJoinMember(t, a, "a")
	second := mustJoinMember(t, a, "b")
	third := mustJoinMember(t, a, "c")
	if first.SlotIndex != 0 || second.SlotIndex != 1 || third.SlotIndex != 2 {
		t.Fatalf("slots = %d/%d/%d, want 0/1/2", first.SlotIndex, second.SlotIndex, third.SlotIndex)
	}
	if first.Standby || second.Standby || third.Standby {
		t.Fatal("seated member was reported as standby")
	}
	if !first.Leader || second.Leader || third.Leader {
		t.Fatal("leader should be only the first member")
	}
	view := a.Formation()
	if view.Mode != "formed" || view.Template != "line" || len(view.Slots) != 3 {
		t.Fatalf("formation = %+v, want a formed line", view)
	}
	if view.Slots[0].MemberID != "a" || view.Slots[1].MemberID != "b" || view.Slots[2].MemberID != "c" {
		t.Fatalf("slots = %+v, want a, b, c", view.Slots)
	}
}

func TestJoinIsIdempotent(t *testing.T) {
	a := newFormationArbiter(6, 6)
	mustTemplate(t, a, "line", []impl.SlotOffset{{}, {DX: 10}})
	mustChangeFormation(t, a, "line", 0, 0)
	first := mustJoinMember(t, a, "a")
	again := mustJoinMember(t, a, "a")
	if again != first {
		t.Fatalf("second join = %+v, want %+v", again, first)
	}
	if stats := a.Stats(); stats.Members != 1 || stats.Seated != 1 {
		t.Fatalf("stats = %+v, want one member and one seat", stats)
	}
}

func TestJoinEnforcesMemberBudget(t *testing.T) {
	a := newFormationArbiter(2, 4)
	mustTemplate(t, a, "line", []impl.SlotOffset{{}, {DX: 10}, {DX: 20}})
	mustChangeFormation(t, a, "line", 0, 0)
	mustJoinMember(t, a, "a")
	mustJoinMember(t, a, "b")
	if _, err := a.Join("c"); !errors.Is(err, impl.ErrMemberBudget) {
		t.Fatalf("over-budget join error = %v, want ErrMemberBudget", err)
	}
	if _, ok := a.Member("c"); ok {
		t.Fatal("over-budget member was stored")
	}
}

func TestJoinSkipsBlockedSlot(t *testing.T) {
	a := newFormationArbiter(6, 6)
	mustTemplate(t, a, "line", []impl.SlotOffset{{}, {DX: 10}, {DX: 20}})
	if err := a.BlockSlot("line", 1, true); err != nil {
		t.Fatalf("BlockSlot failed: %v", err)
	}
	mustChangeFormation(t, a, "line", 0, 0)
	first := mustJoinMember(t, a, "a")
	second := mustJoinMember(t, a, "b")
	third := mustJoinMember(t, a, "c")
	if first.SlotIndex != 0 || second.SlotIndex != 2 {
		t.Fatalf("slots = %d/%d, want 0/2 after skipping the blocked slot", first.SlotIndex, second.SlotIndex)
	}
	if !third.Standby || third.SlotIndex != -1 {
		t.Fatalf("third placement = %+v, want standby", third)
	}
	view := a.Formation()
	if !view.Slots[1].Blocked || view.Slots[1].MemberID != "" {
		t.Fatalf("blocked slot = %+v, want blocked and empty", view.Slots[1])
	}
	if len(view.Standby) != 1 || view.Standby[0] != "c" {
		t.Fatalf("standby = %+v, want c", view.Standby)
	}
}

func TestLeaveFreesSlotForLaterJoin(t *testing.T) {
	a := newFormationArbiter(6, 6)
	mustTemplate(t, a, "line", []impl.SlotOffset{{}, {DX: 10}, {DX: 20}})
	mustChangeFormation(t, a, "line", 0, 0)
	mustJoinMember(t, a, "a")
	mustJoinMember(t, a, "b")
	if err := a.Leave("b"); err != nil {
		t.Fatalf("Leave failed: %v", err)
	}
	if err := a.Leave("b"); !errors.Is(err, impl.ErrMemberUnknown) {
		t.Fatalf("second leave error = %v, want ErrMemberUnknown", err)
	}
	late := mustJoinMember(t, a, "c")
	if late.SlotIndex != 1 || late.Standby {
		t.Fatalf("late join = %+v, want the freed slot 1", late)
	}
	first, _ := a.Member("a")
	if first.SlotIndex != 0 {
		t.Fatalf("survivor slot = %d, want 0", first.SlotIndex)
	}
}

func TestBlockOccupiedSlotRejected(t *testing.T) {
	a := newFormationArbiter(6, 6)
	mustTemplate(t, a, "line", []impl.SlotOffset{{}, {DX: 10}})
	mustChangeFormation(t, a, "line", 0, 0)
	mustJoinMember(t, a, "a")
	if err := a.BlockSlot("line", 0, true); !errors.Is(err, impl.ErrSlotOccupied) {
		t.Fatalf("occupied block error = %v, want ErrSlotOccupied", err)
	}
	if err := a.BlockSlot("line", 5, true); !errors.Is(err, impl.ErrSlotIndex) {
		t.Fatalf("bad index error = %v, want ErrSlotIndex", err)
	}
	if err := a.BlockSlot("ghost", 0, true); !errors.Is(err, impl.ErrTemplateUnknown) {
		t.Fatalf("unknown template error = %v, want ErrTemplateUnknown", err)
	}
	placement, _ := a.Member("a")
	if placement.SlotIndex != 0 {
		t.Fatalf("member slot = %d, want 0", placement.SlotIndex)
	}
}

func TestBlockEmptySlotKeepsPlacements(t *testing.T) {
	a := newFormationArbiter(6, 6)
	mustTemplate(t, a, "line", []impl.SlotOffset{{}, {DX: 10}})
	mustChangeFormation(t, a, "line", 0, 0)
	mustJoinMember(t, a, "a")
	if err := a.BlockSlot("line", 1, true); err != nil {
		t.Fatalf("BlockSlot failed: %v", err)
	}
	placement, _ := a.Member("a")
	if placement.SlotIndex != 0 {
		t.Fatalf("member slot = %d, want 0", placement.SlotIndex)
	}
	view := a.Formation()
	if !view.Slots[1].Blocked {
		t.Fatal("second slot is not blocked")
	}
	if err := a.BlockSlot("line", 1, false); err != nil {
		t.Fatalf("unblock failed: %v", err)
	}
	view = a.Formation()
	if view.Slots[1].Blocked {
		t.Fatal("second slot is still blocked")
	}
}

func TestSetLeaderMarksMember(t *testing.T) {
	a := newFormationArbiter(6, 6)
	mustTemplate(t, a, "line", []impl.SlotOffset{{}, {DX: 10}})
	mustChangeFormation(t, a, "line", 0, 0)
	mustJoinMember(t, a, "a")
	mustJoinMember(t, a, "b")
	if err := a.SetLeader("b"); err != nil {
		t.Fatalf("SetLeader failed: %v", err)
	}
	first, _ := a.Member("a")
	second, _ := a.Member("b")
	if first.Leader || !second.Leader {
		t.Fatalf("leaders = %v/%v, want only b", first.Leader, second.Leader)
	}
	if err := a.SetLeader("ghost"); !errors.Is(err, impl.ErrMemberUnknown) {
		t.Fatalf("unknown leader error = %v, want ErrMemberUnknown", err)
	}
}

func TestChangeFormationRearrangesWithAnchor(t *testing.T) {
	a := newFormationArbiter(6, 6)
	mustTemplate(t, a, "line", []impl.SlotOffset{{}, {DX: 10}})
	mustTemplate(t, a, "wedge", []impl.SlotOffset{{}, {DX: 10}, {DX: 20}})
	mustChangeFormation(t, a, "line", 0, 0)
	mustJoinMember(t, a, "a")
	mustJoinMember(t, a, "b")
	view, err := a.ChangeFormation("wedge", 100, 200)
	if err != nil {
		t.Fatalf("ChangeFormation failed: %v", err)
	}
	if view.Template != "wedge" || view.AnchorX != 100 || view.AnchorY != 200 {
		t.Fatalf("view = %+v, want wedge at (100,200)", view)
	}
	if len(view.Slots) != 3 || view.Slots[0].MemberID != "a" || view.Slots[1].MemberID != "b" {
		t.Fatalf("slots = %+v, want a and b in the first two slots", view.Slots)
	}
	if view.Slots[0].X != 100 || view.Slots[0].Y != 200 || view.Slots[1].X != 110 {
		t.Fatalf("absolute slots = %+v, want anchor-based coordinates", view.Slots)
	}
	if stats := a.Stats(); stats.Changes != 2 {
		t.Fatalf("changes = %d, want 2", stats.Changes)
	}
}

func TestChangeFormationRollsBackOnShortage(t *testing.T) {
	a := newFormationArbiter(6, 6)
	mustTemplate(t, a, "line", []impl.SlotOffset{{}, {DX: 10}, {DX: 20}})
	mustTemplate(t, a, "pair", []impl.SlotOffset{{}, {DX: 10}})
	mustChangeFormation(t, a, "line", 5, 6)
	mustJoinMember(t, a, "a")
	mustJoinMember(t, a, "b")
	mustJoinMember(t, a, "c")
	before := a.Formation()
	if _, err := a.ChangeFormation("pair", 9, 9); !errors.Is(err, impl.ErrFormationFull) {
		t.Fatalf("shortage error = %v, want ErrFormationFull", err)
	}
	after := a.Formation()
	if !reflect.DeepEqual(after, before) {
		t.Fatalf("formation after failed change = %+v, want %+v", after, before)
	}
	first, _ := a.Member("a")
	second, _ := a.Member("b")
	third, _ := a.Member("c")
	if first.SlotIndex != 0 || second.SlotIndex != 1 || third.SlotIndex != 2 {
		t.Fatalf("slots after rollback = %d/%d/%d, want 0/1/2", first.SlotIndex, second.SlotIndex, third.SlotIndex)
	}
	if _, err := a.ChangeFormation("ghost", 0, 0); !errors.Is(err, impl.ErrTemplateUnknown) {
		t.Fatalf("unknown template error = %v, want ErrTemplateUnknown", err)
	}
}

func TestStatsCountsMembersAndRejections(t *testing.T) {
	a := newFormationArbiter(6, 6)
	mustTemplate(t, a, "line", []impl.SlotOffset{{}, {DX: 10}})
	mustChangeFormation(t, a, "line", 0, 0)
	mustJoinMember(t, a, "a")
	mustJoinMember(t, a, "b")
	if err := a.RegisterTemplate("line", []impl.SlotOffset{{}}); !errors.Is(err, impl.ErrTemplateExists) {
		t.Fatalf("duplicate template error = %v, want ErrTemplateExists", err)
	}
	stats := a.Stats()
	if stats.Members != 2 || stats.Seated != 2 || stats.Standby != 0 || stats.Templates != 1 || stats.Changes != 1 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want two members, one template, one change and one rejection", stats)
	}
}

func TestExportRestoreRoundTripsFormation(t *testing.T) {
	a := newFormationArbiter(6, 6)
	mustTemplate(t, a, "line", []impl.SlotOffset{{}, {DX: 10}, {DX: 20}})
	mustChangeFormation(t, a, "line", 50, 60)
	mustJoinMember(t, a, "a")
	mustJoinMember(t, a, "b")
	if err := a.BlockSlot("line", 2, true); err != nil {
		t.Fatalf("BlockSlot failed: %v", err)
	}
	if err := a.SetLeader("b"); err != nil {
		t.Fatalf("SetLeader failed: %v", err)
	}
	data, err := a.Export()
	if err != nil {
		t.Fatalf("Export failed: %v", err)
	}
	restored := newFormationArbiter(6, 6)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !reflect.DeepEqual(restored.Formation(), a.Formation()) {
		t.Fatalf("restored formation = %+v, want %+v", restored.Formation(), a.Formation())
	}
	first, _ := a.Member("a")
	copiedFirst, ok := restored.Member("a")
	if !ok || copiedFirst != first {
		t.Fatalf("restored member = %+v/%v, want %+v", copiedFirst, ok, first)
	}
	second, _ := a.Member("b")
	copiedSecond, ok := restored.Member("b")
	if !ok || !copiedSecond.Leader || copiedSecond != second {
		t.Fatalf("restored leader = %+v/%v, want %+v", copiedSecond, ok, second)
	}
	if restored.Stats() != a.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), a.Stats())
	}
}

func TestRestoreRejectsMalformedDataAndKeepsState(t *testing.T) {
	a := newFormationArbiter(6, 6)
	mustTemplate(t, a, "line", []impl.SlotOffset{{}, {DX: 10}})
	mustChangeFormation(t, a, "line", 1, 2)
	mustJoinMember(t, a, "a")
	if err := a.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	placement, ok := a.Member("a")
	if !ok || placement.SlotIndex != 0 {
		t.Fatalf("member after failed restore = %+v/%v, want slot 0", placement, ok)
	}
	if view := a.Formation(); view.Mode != "formed" || view.Template != "line" {
		t.Fatalf("formation after failed restore = %+v", view)
	}
}
