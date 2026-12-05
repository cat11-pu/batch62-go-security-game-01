package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch62-go-game-render-03"
)

func newPlanner(budget int) *impl.MsaaResolvePlanner {
	return impl.NewMsaaResolvePlanner(impl.PlannerConfig{ResolveBudget: budget})
}

func mustAttachment(t *testing.T, p *impl.MsaaResolvePlanner, id string, samples, target int) {
	t.Helper()
	if err := p.RegisterAttachment(id, samples, target); err != nil {
		t.Fatalf("RegisterAttachment(%q) failed: %v", id, err)
	}
}

func mustFrame(t *testing.T, p *impl.MsaaResolvePlanner, frame int) {
	t.Helper()
	if err := p.BeginFrame(frame); err != nil {
		t.Fatalf("BeginFrame(%d) failed: %v", frame, err)
	}
}

func mustChannel(t *testing.T, p *impl.MsaaResolvePlanner, channel string) {
	t.Helper()
	if err := p.BeginChannel(channel); err != nil {
		t.Fatalf("BeginChannel(%q) failed: %v", channel, err)
	}
}

func mustWrite(t *testing.T, p *impl.MsaaResolvePlanner, channel, attachment string) {
	t.Helper()
	if err := p.Write(channel, attachment); err != nil {
		t.Fatalf("Write(%q, %q) failed: %v", channel, attachment, err)
	}
}

func mustEndChannel(t *testing.T, p *impl.MsaaResolvePlanner, channel string) {
	t.Helper()
	if err := p.EndChannel(channel); err != nil {
		t.Fatalf("EndChannel(%q) failed: %v", channel, err)
	}
}

func mustEndFrame(t *testing.T, p *impl.MsaaResolvePlanner) impl.ResolvePlan {
	t.Helper()
	plan, err := p.EndFrame()
	if err != nil {
		t.Fatalf("EndFrame failed: %v", err)
	}
	return plan
}

func TestConfigAndEmptyPlan(t *testing.T) {
	p := newPlanner(2)
	if got := p.Config(); got.ResolveBudget != 2 {
		t.Fatalf("Config = %+v, want budget two", got)
	}
	if got := p.Plan(); got.Frame != 0 || len(got.Items) != 0 || len(got.Unresolved) != 0 {
		t.Fatalf("initial Plan = %+v, want empty", got)
	}
	if got := p.Stats(); got != (impl.PlannerStats{}) {
		t.Fatalf("initial Stats = %+v, want zero", got)
	}
	if _, err := p.EndFrame(); !errors.Is(err, impl.ErrFrameIdle) {
		t.Fatalf("EndFrame without frame error = %v, want ErrFrameIdle", err)
	}
}

func TestRegisterAttachmentValidation(t *testing.T) {
	p := newPlanner(2)
	if err := p.RegisterAttachment(" ", 4, 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank attachment error = %v, want ErrInvalidRequest", err)
	}
	if err := p.RegisterAttachment("color", 0, 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero samples error = %v, want ErrInvalidRequest", err)
	}
	if err := p.RegisterAttachment("color", 4, -1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative target samples error = %v, want ErrInvalidRequest", err)
	}
	mustAttachment(t, p, "color", 4, 1)
	if err := p.RegisterAttachment("color", 8, 1); !errors.Is(err, impl.ErrAttachmentExists) {
		t.Fatalf("duplicate attachment error = %v, want ErrAttachmentExists", err)
	}
	if got := p.Stats().Attachments; got != 1 {
		t.Fatalf("attachment count = %d, want 1", got)
	}
}

func TestRegisterAttachmentBlockedDuringFrame(t *testing.T) {
	p := newPlanner(2)
	mustFrame(t, p, 1)
	if err := p.RegisterAttachment("color", 4, 1); !errors.Is(err, impl.ErrFrameActive) {
		t.Fatalf("register during frame error = %v, want ErrFrameActive", err)
	}
	plan := mustEndFrame(t, p)
	if plan.Frame != 1 || len(plan.Items) != 0 {
		t.Fatalf("plan = %+v, want an empty frame 1 plan", plan)
	}
	mustAttachment(t, p, "color", 4, 1)
}

func TestBeginFrameFrameOrder(t *testing.T) {
	p := newPlanner(2)
	mustFrame(t, p, 1)
	mustEndFrame(t, p)
	if err := p.BeginFrame(1); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("repeated frame error = %v, want ErrFrameOrder", err)
	}
	if err := p.BeginFrame(0); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("regressed frame error = %v, want ErrFrameOrder", err)
	}
	mustFrame(t, p, 2)
	if err := p.BeginFrame(3); !errors.Is(err, impl.ErrFrameActive) {
		t.Fatalf("nested frame error = %v, want ErrFrameActive", err)
	}
	mustEndFrame(t, p)
	mustFrame(t, p, 3)
	mustEndFrame(t, p)
}

func TestChannelLifecycleErrors(t *testing.T) {
	p := newPlanner(2)
	mustAttachment(t, p, "color", 4, 1)
	mustFrame(t, p, 1)
	if err := p.BeginChannel(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank channel error = %v, want ErrInvalidRequest", err)
	}
	mustChannel(t, p, "c1")
	if err := p.BeginChannel("c1"); !errors.Is(err, impl.ErrChannelExists) {
		t.Fatalf("duplicate channel error = %v, want ErrChannelExists", err)
	}
	mustChannel(t, p, "c2")
	if err := p.EndChannel("c3"); !errors.Is(err, impl.ErrChannelNotFound) {
		t.Fatalf("unknown channel end error = %v, want ErrChannelNotFound", err)
	}
	if err := p.Write("c3", "color"); !errors.Is(err, impl.ErrChannelNotFound) {
		t.Fatalf("write to unknown channel error = %v, want ErrChannelNotFound", err)
	}
	if err := p.Write("c1", "missing"); !errors.Is(err, impl.ErrAttachmentNotFound) {
		t.Fatalf("write to unknown attachment error = %v, want ErrAttachmentNotFound", err)
	}
	mustWrite(t, p, "c1", "color")
	mustEndChannel(t, p, "c1")
	if err := p.EndChannel("c1"); !errors.Is(err, impl.ErrChannelNotFound) {
		t.Fatalf("second channel end error = %v, want ErrChannelNotFound", err)
	}
	mustEndChannel(t, p, "c2")
	mustEndFrame(t, p)
}

func TestSingleChannelResolvesWrittenAttachment(t *testing.T) {
	p := newPlanner(4)
	mustAttachment(t, p, "color", 4, 1)
	mustFrame(t, p, 1)
	mustChannel(t, p, "c1")
	mustWrite(t, p, "c1", "color")
	mustWrite(t, p, "c1", "color")
	mustEndChannel(t, p, "c1")
	plan := mustEndFrame(t, p)
	want := impl.ResolvePlan{
		Frame: 1,
		Items: []impl.ResolveItem{{Frame: 1, Channel: "c1", Attachment: "color"}},
	}
	if !reflect.DeepEqual(plan, want) {
		t.Fatalf("plan = %+v, want %+v", plan, want)
	}
	if got := p.Stats(); got.Resolved != 1 {
		t.Fatalf("resolved count = %d, want 1", got)
	}
}

func TestUnwrittenAttachmentIsNotResolved(t *testing.T) {
	p := newPlanner(4)
	mustAttachment(t, p, "color", 4, 1)
	mustAttachment(t, p, "depth", 4, 1)
	mustFrame(t, p, 1)
	mustChannel(t, p, "c1")
	mustWrite(t, p, "c1", "depth")
	mustEndChannel(t, p, "c1")
	plan := mustEndFrame(t, p)
	if len(plan.Items) != 1 || plan.Items[0].Attachment != "depth" {
		t.Fatalf("plan items = %+v, want only depth", plan.Items)
	}
}

func TestSamplesBelowTargetSkipsResolve(t *testing.T) {
	p := newPlanner(4)
	mustAttachment(t, p, "color", 2, 4)
	mustFrame(t, p, 1)
	mustChannel(t, p, "c1")
	mustWrite(t, p, "c1", "color")
	mustEndChannel(t, p, "c1")
	plan := mustEndFrame(t, p)
	if len(plan.Items) != 0 || len(plan.Unresolved) != 0 {
		t.Fatalf("plan = %+v, want no resolve items", plan)
	}
}

func TestOrderFollowsChannelEndThenAttachmentOrder(t *testing.T) {
	p := newPlanner(8)
	mustAttachment(t, p, "a", 4, 1)
	mustAttachment(t, p, "b", 4, 1)
	mustAttachment(t, p, "c", 4, 1)
	mustFrame(t, p, 1)
	mustChannel(t, p, "c1")
	mustWrite(t, p, "c1", "b")
	mustWrite(t, p, "c1", "a")
	mustChannel(t, p, "c2")
	mustWrite(t, p, "c2", "c")
	mustEndChannel(t, p, "c1")
	mustEndChannel(t, p, "c2")
	plan := mustEndFrame(t, p)
	want := []impl.ResolveItem{
		{Frame: 1, Channel: "c1", Attachment: "a"},
		{Frame: 1, Channel: "c1", Attachment: "b"},
		{Frame: 1, Channel: "c2", Attachment: "c"},
	}
	if !reflect.DeepEqual(plan.Items, want) {
		t.Fatalf("resolve items = %+v, want %+v", plan.Items, want)
	}
}

func TestBudgetMarksExcessUnresolved(t *testing.T) {
	p := newPlanner(2)
	mustAttachment(t, p, "a", 4, 1)
	mustAttachment(t, p, "b", 4, 1)
	mustAttachment(t, p, "c", 4, 1)
	mustAttachment(t, p, "d", 4, 1)
	mustFrame(t, p, 1)
	mustChannel(t, p, "c1")
	for _, id := range []string{"a", "b", "c", "d"} {
		mustWrite(t, p, "c1", id)
	}
	mustEndChannel(t, p, "c1")
	plan := mustEndFrame(t, p)
	if len(plan.Items) != 2 || plan.Items[0].Attachment != "a" || plan.Items[1].Attachment != "b" {
		t.Fatalf("resolved items = %+v, want a and b", plan.Items)
	}
	if !reflect.DeepEqual(plan.Unresolved, []string{"c", "d"}) {
		t.Fatalf("unresolved = %v, want [c d]", plan.Unresolved)
	}
	if got := p.Stats(); got.Resolved != 2 || got.Unresolved != 2 {
		t.Fatalf("stats = %+v, want two resolved and two unresolved", got)
	}
}

func TestEndFrameCommitsAtomically(t *testing.T) {
	p := newPlanner(4)
	mustAttachment(t, p, "color", 4, 1)
	mustFrame(t, p, 1)
	mustChannel(t, p, "c1")
	mustWrite(t, p, "c1", "color")
	mustEndChannel(t, p, "c1")
	first := mustEndFrame(t, p)
	if len(first.Items) != 1 {
		t.Fatalf("first plan = %+v, want one item", first)
	}
	mustFrame(t, p, 2)
	mustChannel(t, p, "c2")
	mustWrite(t, p, "c2", "color")
	if _, err := p.EndFrame(); !errors.Is(err, impl.ErrChannelOpen) {
		t.Fatalf("EndFrame with open channel error = %v, want ErrChannelOpen", err)
	}
	if got := p.Plan(); !reflect.DeepEqual(got, first) {
		t.Fatalf("plan after rejected commit = %+v, want %+v", got, first)
	}
	mustEndChannel(t, p, "c2")
	second := mustEndFrame(t, p)
	if second.Frame != 2 || len(second.Items) != 1 || second.Items[0].Channel != "c2" {
		t.Fatalf("second plan = %+v, want one item from c2", second)
	}
}

func TestFrameWithoutWritesIsEmpty(t *testing.T) {
	p := newPlanner(4)
	mustAttachment(t, p, "color", 4, 1)
	mustFrame(t, p, 1)
	mustChannel(t, p, "c1")
	mustWrite(t, p, "c1", "color")
	mustEndChannel(t, p, "c1")
	if plan := mustEndFrame(t, p); len(plan.Items) != 1 {
		t.Fatalf("first plan = %+v, want one item", plan)
	}
	mustFrame(t, p, 2)
	plan := mustEndFrame(t, p)
	if plan.Frame != 2 || len(plan.Items) != 0 || len(plan.Unresolved) != 0 {
		t.Fatalf("second plan = %+v, want an empty frame 2 plan", plan)
	}
}

func TestSetBudgetValidation(t *testing.T) {
	p := newPlanner(2)
	if err := p.SetBudget(-1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative budget error = %v, want ErrInvalidRequest", err)
	}
	if err := p.SetBudget(3); err != nil {
		t.Fatalf("SetBudget failed: %v", err)
	}
	if got := p.Config().ResolveBudget; got != 3 {
		t.Fatalf("budget = %d, want 3", got)
	}
	mustFrame(t, p, 1)
	if err := p.SetBudget(1); !errors.Is(err, impl.ErrFrameActive) {
		t.Fatalf("budget change during frame error = %v, want ErrFrameActive", err)
	}
	mustEndFrame(t, p)
}

func TestSnapshotRestorePreservesState(t *testing.T) {
	p := newPlanner(1)
	mustAttachment(t, p, "a", 4, 1)
	mustAttachment(t, p, "b", 8, 2)
	mustFrame(t, p, 1)
	mustChannel(t, p, "c1")
	mustWrite(t, p, "c1", "a")
	mustWrite(t, p, "c1", "b")
	mustEndChannel(t, p, "c1")
	plan := mustEndFrame(t, p)
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPlanner(2)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Config(); got != p.Config() {
		t.Fatalf("restored config = %+v, want %+v", got, p.Config())
	}
	if got := restored.Plan(); !reflect.DeepEqual(got, plan) {
		t.Fatalf("restored plan = %+v, want %+v", got, plan)
	}
	if got := restored.Stats(); got != p.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", got, p.Stats())
	}
	if err := restored.BeginFrame(1); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("restored frame order error = %v, want ErrFrameOrder", err)
	}
	mustFrame(t, restored, 2)
	mustEndFrame(t, restored)
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	p := newPlanner(2)
	mustAttachment(t, p, "color", 4, 1)
	if err := p.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := p.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if got := p.Stats().Attachments; got != 1 {
		t.Fatalf("attachments after bad restore = %d, want 1", got)
	}
	if got := p.Config().ResolveBudget; got != 2 {
		t.Fatalf("budget after bad restore = %d, want 2", got)
	}
}
